"""Authenticated desktop HLS sessions. No upstream credentials or protocol code.

The Rust parent owns the unique work directory and removes it AFTER killing its
backend job. Sessions additionally release their own output on player close/expiry.
"""
from dataclasses import dataclass, field
from pathlib import Path
import re
import math
import shutil
import threading
import time
import uuid

from fastapi import APIRouter, HTTPException, Request, Depends
from fastapi.responses import FileResponse, Response
from desktop_hls import encode_hls, EncodingCancelled
from desktop_hls_budget import EncodingBudgetExceeded
from desktop_media_input import MediaInput, open_media
from desktop_hardware_decode import HardwareDecodeError,hardware_available,disable_hardware
from desktop_input_trace import metadata_failure_details


class InvalidStartPosition(ValueError):
    """A valid numeric request lies outside this source's known timeline."""


@dataclass
class Job:
    id: str
    directory: Path
    cancelled: threading.Event = field(default_factory=threading.Event)
    ready: threading.Event = field(default_factory=threading.Event)
    done: threading.Event = field(default_factory=threading.Event)
    failed: bool = False
    failure_code: str | None = None
    software_decode: bool = False
    decoder_mode: str | None = None
    duration: float | None = None
    touched: float = field(default_factory=time.monotonic)
    start_seconds: float = 0.0
    window_origin: float | None = 0.0
    preparation_stage: str = "resolving"
    downloaded_bytes: int = 0
    total_bytes: int = 0
    preparation_started: float = field(default_factory=time.monotonic)
    stage_started: float = field(init=False)
    progress_updated: float = field(init=False)
    progress_high_water: int = 0
    preparation_finished: float | None = None

    def __post_init__(self):
        self.stage_started = self.progress_updated = self.preparation_started

    def preparation_timing(self):
        end = self.preparation_finished if self.preparation_finished is not None else time.monotonic()
        def milliseconds(start):
            return min(86400000, max(0, int((end - start) * 1000)))
        return {"elapsedMilliseconds": milliseconds(self.preparation_started),
                "stageMilliseconds": milliseconds(self.stage_started),
                "noProgressMilliseconds": milliseconds(self.progress_updated)}


class HlsJobs:
    supports_media_input = True

    def __init__(self, root, source_loader, *, encoder=encode_hls, max_jobs=4, max_workers=2, idle_seconds=300):
        self.root = Path(root).resolve(strict=True)
        if not self.root.is_dir() or self.root.is_symlink():
            raise ValueError("Desktop work directory is unavailable")
        self.source_loader, self.encoder = source_loader, encoder
        self.max_jobs, self.max_workers, self.idle_seconds = max_jobs, max_workers, idle_seconds
        self.jobs = {}
        self.guard = threading.RLock()
        self.capacity_changed = threading.Condition(self.guard)
        # A cancelled CDN read can still be unwinding its eight-second timeout.
        # Stay below the desktop request's ten-second deadline; never add a
        # worker or contact a provider until an existing slot has been released.
        self.handoff_wait_seconds = 8.5

    def _remove_output(self, job):
        # Only our generated UUID child; never a source file or a caller's path.
        target = job.directory
        if target.parent != self.root or target.name != job.id or not re.fullmatch(r"[0-9a-f]{32}", job.id):
            raise ValueError("Unsafe session output")
        if target.is_symlink() or (target.exists() and target.resolve().parent != self.root):
            raise ValueError("Session output escaped work directory")
        if target.exists():
            shutil.rmtree(target)

    def _expire(self):
        for job in list(self.jobs.values()):
            if time.monotonic() - job.touched > self.idle_seconds:
                self.release(job.id)

    def create(self, series_id, episode, *, start_seconds=0, offline=False, quality=None, complete_file=False, software_decode=False):
        if type(software_decode) is not bool:raise HTTPException(400,'Invalid decoder selection')
        if not re.fullmatch(r"[0-9]{8,24}", series_id) or not 1 <= episode <= 100000:
            raise HTTPException(400, "Invalid episode identity")
        if type(complete_file) is not bool or (complete_file and (offline or not hasattr(self, 'source_loader_controlled'))):
            raise HTTPException(400, "Complete-file playback unavailable")
        if (not isinstance(start_seconds, (int, float)) or isinstance(start_seconds, bool)
                or not math.isfinite(start_seconds) or not 0 <= start_seconds <= 86400):
            raise HTTPException(400, "Invalid desktop start position")
        with self.guard:
            self._expire()
            deadline = time.monotonic() + self.handoff_wait_seconds
            while True:
                active = sum(not job.done.is_set() for job in self.jobs.values())
                if len(self.jobs) < self.max_jobs and active < self.max_workers:
                    break
                remaining = deadline - time.monotonic()
                draining = any(job.cancelled.is_set() and not job.done.is_set()
                               for job in self.jobs.values())
                if not draining or remaining <= 0:
                    raise HTTPException(503, "Desktop encoder is busy; retry shortly")
                # Release the lock while the cancelled worker closes its input.
                # Competing creates recheck and reserve capacity under this lock.
                self.capacity_changed.wait(remaining)
            identifier = uuid.uuid4().hex
            job = Job(identifier, self.root / identifier,
                      start_seconds=float(start_seconds), window_origin=None if start_seconds else 0.0,
                      software_decode=software_decode)
            self.jobs[identifier] = job
            threading.Thread(target=self._run, args=(job, series_id, episode, offline, quality, complete_file), daemon=True).start()
            return job

    def _run(self, job, series_id, episode, offline=False, quality=None, complete_file=False):
        source = None
        try:
            def progress(done, total):
                if job.cancelled.is_set():
                    raise EncodingCancelled()
                if (type(done) is not int or type(total) is not int
                        or not 0 <= done <= 1024**3 or not 0 <= total <= 1024**3
                        or (total and done > total)):
                    raise ValueError("Invalid preparation progress")
                with self.guard:
                    now = time.monotonic()
                    if job.preparation_stage != "downloading":
                        job.stage_started = job.progress_updated = now
                    if done > job.progress_high_water:
                        job.progress_high_water = done
                        job.progress_updated = now
                    job.preparation_stage = "downloading"
                    job.downloaded_bytes, job.total_bytes = done, total
            if job.cancelled.is_set():
                raise EncodingCancelled()
            controlled = getattr(self, "quality_loader_controlled" if quality else "source_loader_controlled", None)
            if not offline and controlled:
                args = (series_id, episode, quality) if quality else (series_id, episode)
                extra = {'complete_file':True} if complete_file else {}
                source = controlled(*args, paused=job.cancelled.is_set, progress=progress, **extra)
            else:
                source = self.quality_loader(series_id, episode, quality) if quality and not offline else (self.offline_loader if offline else self.source_loader)(series_id, episode)
            try:
                self._encode_source(job, source)
            except (InvalidStartPosition, EncodingCancelled, EncodingBudgetExceeded):
                raise
            except Exception as error:
                # Only before publishing playable segments, try the established
                # complete-file path once. Never retry cancellation/rejection.
                if (not isinstance(source, MediaInput) or not source.can_fallback
                        or job.ready.is_set() or job.cancelled.is_set()):
                    raise
                source.report('encoder-fallback',error)
                self._remove_output(job)
                source = source.fallback()
                job.duration = None
                job.window_origin = None if job.start_seconds else 0.0
                self._encode_source(job, source)
        except InvalidStartPosition:
            if isinstance(source,MediaInput):source.report('seek-rejected')
            job.failed = True
            job.failure_code = "start-position"
        except EncodingCancelled:
            if isinstance(source,MediaInput):source.report('encode-cancelled')
            job.failed = True
            job.failure_code = "cancelled"
        except EncodingBudgetExceeded:
            if isinstance(source,MediaInput):source.report('output-budget')
            job.failed = True
            job.failure_code = "output-budget"
        except Exception as error:
            # Fixed categories only; never expose provider exception text.
            if isinstance(source,MediaInput):source.report('encode-cancelled' if job.cancelled.is_set() else 'encode-failed',error)
            job.failed = True
            # Published fragments remain bound to their original source. A
            # Typed input failures permit a NEW verified complete-file window;
            # generic decoder errors, cancellation and account rejection do not.
            job.failure_code = "processing"
            if source is None and not offline and not job.cancelled.is_set():
                # Loading includes metadata and media transfer. Retain bounded
                # response categories, without claiming which endpoint failed.
                # Classification never authorizes another request.
                details = metadata_failure_details(error)
                if details.get('upstreamStatus') == 200 and details.get('upstreamBodyBytes') == 0:
                    job.failure_code = 'upstream-empty'
                elif details.get('upstreamCode', 0) != 0:
                    job.failure_code = 'upstream-rejected'
                elif 'upstreamStatus' in details and details['upstreamStatus'] != 200:
                    job.failure_code = 'upstream-http'
            if isinstance(error,HardwareDecodeError) and not job.cancelled.is_set():
                disable_hardware()
                job.failure_code = 'hardware-decoder'
            elif isinstance(source,MediaInput) and job.ready.is_set() and not job.cancelled.is_set():
                if source.source_expired:job.failure_code = "source-expired"
                elif source.recoverable_failure:job.failure_code = "progressive-input"
        finally:
            if isinstance(source, MediaInput):
                try:
                    source.close()
                except Exception:
                    job.failed = True
                    # Keep the original recovery decision when teardown also
                    # fails; otherwise address refresh/software fallback is lost.
                    job.failure_code = job.failure_code or "processing"
            with self.guard:
                if job.preparation_finished is None:
                    job.preparation_finished = time.monotonic()
                job.done.set()
                job.ready.set()
                self.capacity_changed.notify_all()
                if job.cancelled.is_set():
                    try:
                        self._remove_output(job)
                    except OSError:
                        # Keep it registered for a later cleanup attempt/quota.
                        return
                    self.jobs.pop(job.id, None)

    def _encode_source(self, job, source):
        if job.cancelled.is_set():
            raise EncodingCancelled()
        with self.guard:
            job.preparation_stage = "preparing"
            job.stage_started = job.progress_updated = time.monotonic()
        def mark_ready():
            if isinstance(source,MediaInput):source.report('ready')
            with self.guard:
                if job.preparation_finished is None:
                    job.preparation_finished = time.monotonic()
                job.ready.set()
        import av
        with open_media(source) as media:
            hevc = len(media.streams.video)==1 and media.streams.video[0].codec_context.name=='hevc'
            if media.duration and media.duration > 0:
                job.duration = media.duration / av.time_base
        if job.start_seconds and (job.duration is None or job.start_seconds >= job.duration):
            raise InvalidStartPosition()
        supports_hardware = getattr(self.encoder,'supports_hardware_decode',False) is True
        hardware = supports_hardware and hevc and not job.software_decode and hardware_available()
        def decoder(mode):
            if mode not in ('d3d11','software','packet-copy'):raise ValueError('Invalid decoder mode')
            with self.guard:job.decoder_mode=mode
        def encode(*args,**kwargs):
            extra={'hardware_decode':hardware,'on_decoder':decoder} if supports_hardware else {}
            try:return self.encoder(*args,**kwargs,**extra)
            except HardwareDecodeError:
                disable_hardware()
                if not hardware or job.ready.is_set() or job.cancelled.is_set():raise
                # Reuse the same verified input; only the unpublished UUID output
                # can be reset. CPU errors then follow the existing job handling.
                self._remove_output(job)
                job.software_decode=True
                job.decoder_mode=None
                job.window_origin=None if job.start_seconds else 0.0
                return self.encoder(*args,**kwargs,hardware_decode=False,on_decoder=decoder)
        if job.start_seconds:
            def window(origin, duration):
                with self.guard:
                    if job.cancelled.is_set():
                        raise EncodingCancelled()
                    if (job.window_origin is not None
                            or not isinstance(origin, (int, float)) or isinstance(origin, bool)
                            or not isinstance(duration, (int, float)) or isinstance(duration, bool)
                            or not math.isfinite(origin) or not math.isfinite(duration)
                            or not job.start_seconds <= origin < duration <= 86400
                            or job.duration is None or abs(duration - job.duration) > 0.001):
                        raise ValueError("Invalid desktop window metadata")
                    job.window_origin = float(origin)

            def ready():
                if isinstance(source,MediaInput):source.report('ready')
                with self.guard:
                    if job.cancelled.is_set():
                        raise EncodingCancelled()
                    if job.window_origin is None:
                        raise ValueError("Desktop window origin is unavailable")
                    if job.preparation_finished is None:
                        job.preparation_finished = time.monotonic()
                    job.ready.set()
            encode(source, job.directory, ready, cancelled=job.cancelled.is_set,
                         start_seconds=job.start_seconds, on_window=window)
        else:
            # Preserve the original zero-start encoder contract, including
            # callers that inject an older encoder for ordinary playback.
            encode(source, job.directory, mark_ready, cancelled=job.cancelled.is_set)
        if job.start_seconds and job.window_origin is None:
            raise ValueError("Desktop window completion is unavailable")
        if not (job.directory / "complete.marker").is_file():
            raise ValueError("Encoder completion was not verified")
        if isinstance(source,MediaInput):source.report('complete')

    def get(self, identifier):
        with self.guard:
            job = self.jobs.get(identifier)
            if not job or job.cancelled.is_set():
                raise HTTPException(404, "Desktop session is unavailable")
            job.touched = time.monotonic()
            return job

    def release(self, identifier):
        with self.guard:
            job = self.jobs.get(identifier)
            if not job:
                return
            job.cancelled.set()
            job.ready.set()
            if job.done.is_set():
                try:
                    self._remove_output(job)
                except OSError:
                    return
                self.jobs.pop(identifier, None)
                self.capacity_changed.notify_all()

    def wait_for_closed(self, timeout_seconds=1.5):
        """Let an in-flight player DELETE finish before an offline remove.

        This never releases a job on the caller's behalf. An active player
        remains registered and the caller's existing refusal still applies.
        """
        deadline = time.monotonic() + timeout_seconds
        with self.capacity_changed:
            while self.jobs:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    return False
                self.capacity_changed.wait(remaining)
            return True

    def playlist(self, identifier, wait_seconds=90):
        job = self.get(identifier)
        if not job.ready.wait(wait_seconds):
            raise HTTPException(504, "Desktop media preparation timed out")
        if job.failed or job.cancelled.is_set():
            raise HTTPException(503, "Desktop media preparation failed")
        try:
            text = (job.directory / "index.m3u8").read_text(encoding="utf-8")
        except OSError:
            raise HTTPException(503, "Desktop playlist is not ready")
        # Encoder close can emit ENDLIST even during unwinding. Never expose it
        # until the worker has successfully committed its completion marker.
        complete = job.done.is_set() and not job.failed and (job.directory / "complete.marker").is_file()
        if not complete:
            text = text.replace("#EXT-X-ENDLIST", "")
        # Prefix fragments because the route itself has a file path component.
        # Only fixed local basenames are emitted; tokens are attached in headers.
        for line in text.splitlines():
            if line and not line.startswith("#") and not re.fullmatch(r"seg[0-9]{6}\.m4s", line):
                raise HTTPException(500, "Invalid desktop playlist")
            if line.startswith("#EXT-X-MAP:") and line != '#EXT-X-MAP:URI="init.mp4"':
                raise HTTPException(500, "Invalid desktop init fragment")
        return text


DESKTOP_ORIGINS = ["http://tauri.localhost", "tauri://localhost", "http://localhost:1420", "http://127.0.0.1:1420"]


def make_router(jobs, valid_key):
    def authorize(request: Request):
        if not valid_key(request.headers.get("x-api-key", "")):
            raise HTTPException(401, "Desktop session credential required")
        origin = request.headers.get("origin")
        if origin is not None and origin not in DESKTOP_ORIGINS:
            raise HTTPException(403, "Desktop origin required")
    router = APIRouter(prefix="/desktop/hls", dependencies=[Depends(authorize)])
    headers = {"Cache-Control": "no-store", "X-Content-Type-Options": "nosniff"}

    @router.get("/capabilities")
    def capabilities():
        return {"service": "guoban-desktop-hls", "version": 1,
                "seekWindow": True, "windowVersion": 1, "maxStartSeconds": 86400,
                "hardwareDecodeVersion": 1}

    @router.post("")
    def prepare(request: Request, series_id: str, ep: int, start_seconds: float = 0, offline: int = 0, quality: str | None = None, complete_file: int = 0, software_decode: int = 0):
        names = [name for name, _ in request.query_params.multi_items()]
        if (any(name not in {"series_id", "ep", "start_seconds", "offline", "quality", "complete_file", "software_decode"} for name in names)
                or len(set(names)) != len(names)):
            raise HTTPException(400, "Invalid desktop request parameters")
        if quality is not None and (offline or not re.fullmatch(r"[a-z0-9_-]{1,32}", quality)):
            raise HTTPException(400, "Invalid quality selection")
        if offline not in (0, 1) or (offline and not hasattr(jobs, "offline_loader")):
            raise HTTPException(400, "Offline playback is unavailable")
        if complete_file not in (0,1):raise HTTPException(400, "Invalid complete-file selection")
        if software_decode not in (0,1):raise HTTPException(400,'Invalid decoder selection')
        return {"id": jobs.create(series_id, ep, start_seconds=start_seconds, offline=bool(offline), quality=quality, complete_file=bool(complete_file), software_decode=bool(software_decode)).id}

    @router.get("/{identifier}/status")
    def status(identifier: str):
        with jobs.guard:
            job = jobs.get(identifier)
            return {"state": "failed" if job.failed else "complete" if job.done.is_set() else "preparing",
                    "duration": job.duration, "failureCode": job.failure_code,
                    "decoderMode": job.decoder_mode,
                    "playlistReady": job.ready.is_set() and not job.failed and not job.cancelled.is_set(),
                    "startSeconds": job.start_seconds, "windowOrigin": job.window_origin,
                    "preparationTiming": job.preparation_timing(),
                    "preparation": {"stage": job.preparation_stage,
                                    "downloadedBytes": job.downloaded_bytes, "totalBytes": job.total_bytes}}

    @router.delete("/{identifier}")
    def release(identifier: str):
        jobs.release(identifier)
        return Response(status_code=204)

    @router.get("/{identifier}/index.m3u8")
    def playlist(identifier: str):
        return Response(jobs.playlist(identifier), media_type="application/vnd.apple.mpegurl", headers=headers)

    @router.api_route("/{identifier}/{filename}", methods=["GET", "HEAD"])
    def fragment(identifier: str, filename: str):
        if filename != "init.mp4" and not re.fullmatch(r"seg[0-9]{6}\.m4s", filename):
            raise HTTPException(404, "Unknown desktop fragment")
        job = jobs.get(identifier)
        if job.failed:
            raise HTTPException(503, "Desktop encoding failed")
        path = job.directory / filename
        if not path.is_file() or path.is_symlink():
            raise HTTPException(404, "Desktop fragment is not ready")
        return FileResponse(path, media_type="video/mp4", headers=headers)

    return router
