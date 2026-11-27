"""Bounded recovery for the existing desktop media path; no new media provider."""
import hashlib
import json
import os
from pathlib import Path
import re
import threading
import time
from contextlib import contextmanager
from urllib.parse import urlsplit


class ResourceError(ValueError):
    pass


class DownloadPaused(ResourceError):
    pass


@contextmanager
def cancellable_lock(lock, paused):
    while not lock.acquire(timeout=0.2):
        if paused():
            raise DownloadPaused("Download paused")
    try:
        if paused():
            raise DownloadPaused("Download paused")
        yield
    finally:
        lock.release()


def digest(path):
    with Path(path).open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def representation(identity, track):
    # Signed addresses may rotate; bytes may be reused only for the same media,
    # definition and encryption material. Persist hashes, never addresses/keys.
    return hashlib.sha256(json.dumps(
        [identity, track.get("size", 0), bool(track.get("encrypt")),
         track.get("spade_a", ""), track.get("definition", "")],
        separators=(",", ":")).encode()).hexdigest()


def atomic_json(path, value):
    path = Path(path)
    tmp = path.with_suffix(path.suffix + ".tmp")
    with tmp.open("w", encoding="utf8") as f:
        json.dump(value, f, ensure_ascii=False, separators=(",", ":"))
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, path)


def read_json(path):
    try:
        if Path(path).stat().st_size > 1024 * 1024:
            return {}
        value = json.loads(Path(path).read_text(encoding="utf8"))
        # All persisted media metadata uses objects; valid JSON alone is insufficient.
        return value if isinstance(value, dict) else {}
    except (OSError, ValueError):
        return {}


def check_path(path):
    if path.is_symlink() or (path.exists() and not path.is_file()):
        raise ResourceError("Invalid local media path")


def validate_media(path):
    """Container plus first/last decodable frames; receipts detect later changes."""
    import av
    with av.open(str(path)) as media:
        if not media.streams.video or not media.duration or media.duration <= 0:
            raise ResourceError("Incomplete media")
        video = media.streams.video[0]
        if next(media.decode(video), None) is None:
            raise ResourceError("Missing video frames")
        duration = media.duration / av.time_base
        if duration > 86400:
            raise ResourceError("Unsupported media duration")
        if duration > 3:
            media.seek(int((duration - 2) / float(video.time_base)), stream=video,
                       backward=True, any_frame=False)
            if next(media.decode(video), None) is None:
                raise ResourceError("Missing final frames")


def alternate_address(track):
    """Only another HTTPS CDN address advertised on the very same track."""
    main, alternate = track.get("url"), track.get("backup_url")
    if not isinstance(main, str) or not isinstance(alternate, str) or main == alternate:
        return None
    try:
        for value in (main, alternate):
            url = urlsplit(value)
            if (len(value) > 8192 or url.scheme != "https" or not url.hostname
                    or not url.hostname.endswith(".qznovelvod.com")
                    or url.username or url.password or url.fragment or url.port not in (None, 443)):
                return None
    except ValueError:
        return None
    return alternate


def try_alternate(request, url, temporary, destination, *, prefix, total, paused, progress, clock,
                  validate=None):
    """Never append across CDNs. A failed attempt leaves the primary partial intact."""
    if validate is None:
        return False
    response = None
    started = clock()
    try:
        response = request("GET", url, headers={"Accept-Encoding": "identity"},
                           stream=True, timeout=(4, 4), allow_redirects=False)
        if response.status_code in (401, 429):
            raise ResourceError("Media request rejected")
        if (response.status_code != 200
                or response.headers.get("Content-Encoding", "identity").lower() != "identity"
                or int(response.headers.get("Content-Length") or total) != total):
            return False
        done = 0
        first = bytearray()
        with temporary.open("wb") as output:
            for chunk in response.iter_content(65536):
                if paused():
                    raise DownloadPaused("Download paused")
                if clock() - started > 20:
                    return False
                if not chunk:
                    continue
                done += len(chunk)
                if done > total:
                    return False
                if len(first) < len(prefix):
                    first.extend(chunk[:len(prefix) - len(first)])
                    if bytes(first) != prefix[:len(first)]:
                        return False
                output.write(chunk)
                progress(done, total)
            output.flush()
            os.fsync(output.fileno())
        if done != total or bytes(first) != prefix:
            return False
        # Matching prefixes and lengths do not prove that the complete media is
        # decodable. Validate before replacing anything or losing the primary.
        try:
            validate(temporary)
        except DownloadPaused:
            raise
        except Exception:
            return False
        if paused():
            raise DownloadPaused("Download paused")
        os.replace(temporary, destination)
        return True
    except (DownloadPaused, ResourceError):
        raise
    except Exception:
        # A broken/unsupported alternate must not replace a working original.
        return False
    finally:
        if response is not None:
            response.close()
        temporary.unlink(missing_ok=True)


def reject_media_track(server,video,quality,track):
    """Carry explicit CDN expiry to both process-only descriptor caches."""
    cache=getattr(server,'_online_track_cache',None)
    if cache is not None:cache.invalidate(video,quality,track)
    reject=getattr(server.H,'_desktop_reject_media_model',None)
    if callable(reject):reject(str(video),track.get('url'))


def download(resolve, request, destination, *, identity, paused=lambda: False,
             progress=lambda done, total: None, sleep=time.sleep, attempts=4,
             clock=time.monotonic, validate_alternate=None, rejected=lambda track:None):
    """Resume only the same representation with a strong validator.

    Signed addresses are memory-only. One stale CDN address may be refreshed;
    account rejection/rate limiting is not a reason to rotate or retry identities.
    """
    if paused():
        raise DownloadPaused("Download paused")
    destination = Path(destination)
    partial = destination.with_suffix(destination.suffix + ".part")
    sidecar = partial.with_suffix(partial.suffix + ".json")
    alternate_file = destination.with_suffix(destination.suffix + ".alternate")
    for path in (destination, partial, sidecar, alternate_file):
        check_path(path)
    alternate_file.unlink(missing_ok=True)  # An interrupted alternate is never a resumable primary.
    refreshed = False
    alternate_attempted = False
    requests_used = 0
    def resolve_active():
        if paused():
            raise DownloadPaused("Download paused")
        value = resolve()
        if paused():
            raise DownloadPaused("Download paused")
        return value
    track = resolve_active()
    for attempt in range(attempts):
        if requests_used >= attempts:
            break
        if paused():
            raise DownloadPaused("Download paused")
        # Key hashes bind encrypted bytes to their representation without saving keys.
        fingerprint = representation(identity, track)
        saved = read_json(sidecar)
        offset = partial.stat().st_size if partial.exists() else 0
        validator = saved.get("etag", "")
        if (saved.get("representation") != fingerprint or not isinstance(validator, str)
                or not validator.startswith('"') or not validator.endswith('"')
                or type(saved.get("total")) is not int
                or not 0 < saved["total"] <= 1024 * 1024 * 1024
                or saved.get("total", 0) < offset):
            offset = 0
        headers = {"Accept-Encoding": "identity"}
        if offset:
            headers.update(Range=f"bytes={offset}-", **{"If-Range": validator})
        response = None
        prefix = bytearray()
        total = 0
        try:
            requests_used += 1
            response = request("GET", track["url"], headers=headers, stream=True, timeout=30)
            status = response.status_code
            if status == 416 and offset:
                # A stale/misaligned partial must not cause an endless 416 loop.
                atomic_json(sidecar, {})
                continue
            if status in (403, 404, 410):
                response.close()
                response = None
                if paused():raise DownloadPaused("Download paused")
                rejected(track)
                if refreshed:
                    raise ResourceError("Media address unavailable")
                refreshed = True
                new_track = resolve_active()
                if new_track.get("url") == track.get("url"):
                    raise ResourceError("Media address was not renewed")
                track = new_track
                continue
            if status not in (200, 206):
                raise ResourceError("Media request rejected")
            if response.headers.get("Content-Encoding", "identity").lower() != "identity":
                raise ResourceError("Unsupported media encoding")
            if status == 206:
                # Some CDNs omit ETag on an If-Range response. The strong
                # validator was sent with this request; 206 confirms that
                # condition. Reject an explicitly conflicting validator and
                # still require the exact range, total, and representation.
                response_validator = response.headers.get("ETag")
                match = re.fullmatch(r"bytes (\d+)-(\d+)/(\d+)",
                                    response.headers.get("Content-Range", ""))
                if (not offset or not match or int(match[1]) != offset
                        or int(match[2]) != int(match[3]) - 1
                        or (response_validator is not None and response_validator != validator)
                        or int(match[3]) != saved.get("total")):
                    raise ResourceError("Invalid resumed media range")
                total = int(match[3])
                length = int(response.headers.get("Content-Length", total - offset))
                if length != total - offset:
                    raise ResourceError("Invalid resumed media length")
            else:
                offset = 0  # Server ignored Range or If-Range: replace, never append.
                total = int(response.headers.get("Content-Length") or track.get("size") or 0)
            if not 0 <= total <= 1024 * 1024 * 1024:
                raise ResourceError("Oversized media")
            expected = int(track.get("size") or 0)
            if expected and total != expected:
                raise ResourceError("Media size differs from metadata")
            # Preserve the strong validator if another pause interrupts this
            # conditional response. A full 200 must use its own validator.
            etag = response.headers.get("ETag", validator if offset else "")
            done = offset
            with partial.open("ab" if offset else "wb") as output:
                # Publish the new representation only after a full-response
                # replacement actually opened and durably truncated the old
                # bytes. A Windows sharing violation must leave the old receipt
                # paired with its old partial, never authorize a mixed resume.
                if not offset:
                    output.flush()
                    os.fsync(output.fileno())
                atomic_json(sidecar, {"representation": fingerprint, "etag": etag,
                                      "total": total})
                progress(done, total)
                for chunk in response.iter_content(262144):
                    if paused():
                        raise DownloadPaused("Download paused")
                    if not chunk:
                        continue
                    done += len(chunk)
                    if done > 1024 * 1024 * 1024 or (total and done > total):
                        raise ResourceError("Media exceeds declared size")
                    output.write(chunk)
                    progress(done, total)
                    if not offset and len(prefix) < 65536:
                        prefix.extend(chunk[:65536 - len(prefix)])
                output.flush()
                os.fsync(output.fileno())
            if not done or (total and done != total):
                raise OSError("Media transfer incomplete")
            os.replace(partial, destination)
            sidecar.unlink(missing_ok=True)
            return track
        except (ResourceError, ValueError, KeyError, TypeError):
            raise
        except Exception as error:
            # Local storage failures cannot be repaired by another HTTP request.
            # Preserve their type for the offline queue's actionable message.
            import errno
            if isinstance(error, OSError) and (error.errno in (errno.ENOSPC, errno.EACCES, errno.EROFS) or getattr(error, 'winerror', None) == 112):
                raise
            # Only transport exceptions are retryable. Other failures retain a
            # partial file for an explicit retry but do not loop indefinitely.
            import requests
            if not isinstance(error, (OSError, requests.RequestException)) or requests_used >= attempts:
                raise ResourceError("Media transfer interrupted") from None
            if paused():
                raise DownloadPaused("Download paused") from None
            # Never abandon an active primary transfer on a throughput guess.
            # Only an actual transport failure may try one independent alternate,
            # within the existing request budget and with a primary retry left.
            alternate = alternate_address(track)
            if (validate_alternate is not None and not alternate_attempted and alternate and not offset and total >= 4 * 1024**2
                    and len(prefix) == 65536 and requests_used + 2 <= attempts):
                alternate_attempted = True
                if response is not None:
                    response.close()
                    response = None
                requests_used += 1
                if try_alternate(request, alternate, alternate_file, destination,
                        prefix=bytes(prefix), total=total, paused=paused, progress=progress, clock=clock,
                        validate=lambda candidate: validate_alternate(candidate, track)):
                    # Keep the original resumable bytes until MediaStore has
                    # prepared, validated and sealed the final playable file.
                    return track
            sleep(min(attempt + 1, 3))
        finally:
            if response is not None:
                response.close()
    raise ResourceError("Media recovery limit reached")


class MediaStore:
    def __init__(self, server, root, validator=validate_media):
        self.server, self.root, self.validator = server, Path(root), validator
        self.root.mkdir(parents=True, exist_ok=True)
        self.guard, self.locks = threading.Lock(), {}

    def lock(self, key):
        with self.guard:
            return self.locks.setdefault(key, threading.RLock())

    def path(self, video, quality):
        if not re.fullmatch(r"\d{8,24}", str(video)) or not re.fullmatch(r"[\w-]{1,64}", quality):
            raise ResourceError("Invalid media identity")
        return self.root / f"{video}_{quality}.mp4"

    def valid(self, path, *, adopt=False, strict_io=False):
        receipt = path.with_suffix(".verified.json")
        for p in (path, receipt):
            check_path(p)
        if strict_io:
            # An explicit library check must distinguish unreadable storage from
            # confirmed missing/corrupt bytes. Legacy cache lookups stay unchanged.
            try:
                size = path.stat().st_size
                if size <= 0 or receipt.stat().st_size > 1024 * 1024:
                    return False
                saved = json.loads(receipt.read_text(encoding='utf8'))
            except FileNotFoundError:
                return False
            except (ValueError, UnicodeError):
                return False
            return (isinstance(saved, dict) and saved.get('bytes') == size
                    and saved.get('sha256') == digest(path))
        if not path.exists() or path.stat().st_size <= 0:
            return False
        saved = read_json(receipt)
        if saved.get("bytes") == path.stat().st_size and saved.get("sha256") == digest(path):
            return True
        if saved or not adopt:
            return False
        try:
            self.validator(path)
        except Exception:
            return False
        self.seal(path)
        return True

    def seal(self, path):
        atomic_json(path.with_suffix(".verified.json"),
                    {"bytes": path.stat().st_size, "sha256": digest(path)})

    def prepare(self, transfer, out, track):
        raw = out.with_suffix(".raw.mp4")
        check_path(out)
        check_path(raw)
        try:
            if track.get("encrypt"):
                result = self.server.OD.offline_decrypt(track["spade_a"], str(transfer), str(out))
                if not result:
                    raise ResourceError("Media preparation failed")
                if Path(result).resolve() != out.resolve():
                    from desktop_remux import remux
                    remux(result, str(out))
            else:
                os.replace(transfer, out)
            self.validator(out)
        finally:
            raw.unlink(missing_ok=True)

    def ensure(self, video, quality="best", *, paused=lambda: False,
               progress=lambda done, total: None, initial_track=None, request=None,
               preserve_completed=False, phase=lambda value: None):
        out = self.path(video, quality)
        with cancellable_lock(self.lock(out.name), paused):
            phase('checking')
            if self.valid(out, adopt=True):
                return str(out)
            # Only files named by this validated media ID in the owned cache.
            # No database, offline library, or unrelated source is touched.
            out.unlink(missing_ok=True)
            out.with_suffix(".verified.json").unlink(missing_ok=True)
            transfer = out.with_suffix(".transfer")
            ready = transfer.with_suffix(transfer.suffix + ".ready.json")
            for path in (transfer, ready, ready.with_suffix(ready.suffix + ".tmp")):
                check_path(path)
            identity = f"{video}:{quality}"
            first_track = initial_track
            def resolve():
                nonlocal first_track
                if paused():
                    raise DownloadPaused("Download paused")
                phase('resolving')
                if paused():
                    raise DownloadPaused("Download paused")
                if first_track is not None:
                    value, first_track = first_track, None
                else:
                    value = self.server._vm_track(str(video), quality)
                if paused():
                    raise DownloadPaused("Download paused")
                if not value or not value.get("url"):
                    raise ResourceError("Episode media unavailable")
                phase('downloading')
                return value
            probe = out.with_name(out.stem + ".alternate-check.mp4")
            probe_raw = probe.with_suffix(".raw.mp4")
            check_path(probe)
            check_path(probe_raw)
            def validate_alternate(candidate, selected):
                if paused():
                    raise DownloadPaused("Download paused")
                try:
                    if selected.get("encrypt"):
                        self.prepare(candidate, probe, selected)
                    else:
                        # Do not consume the transfer before its acceptance.
                        self.validator(candidate)
                finally:
                    probe.unlink(missing_ok=True)
                    probe_raw.unlink(missing_ok=True)
            keep_transfer = False
            try:
                track = None
                if preserve_completed:
                    saved = read_json(ready)
                    keep_transfer = (saved.get('version') == 1 and type(saved.get('bytes')) is int
                        and 0 < saved['bytes'] <= 1024**3 and transfer.is_file()
                        and transfer.stat().st_size == saved['bytes']
                        and saved.get('sha256') == digest(transfer))
                    if keep_transfer:
                        selected = resolve()
                        if saved.get('representation') == representation(identity, selected):
                            track = selected
                            progress(saved['bytes'], saved['bytes'])
                        else:
                            # Keep the newly resolved track for the first actual
                            # transfer; a changed representation must start over.
                            first_track = selected
                            keep_transfer = False
                    if not keep_transfer:
                        ready.unlink(missing_ok=True)
                if track is None:
                    track = download(resolve, request or self.server.H.http_request, transfer,
                                     identity=identity, paused=paused, progress=progress,
                                     validate_alternate=validate_alternate,
                                     rejected=lambda track:reject_media_track(self.server,video,quality,track))
                if paused():
                    if preserve_completed:
                        atomic_json(ready, {'version': 1, 'bytes': transfer.stat().st_size,
                            'sha256': digest(transfer), 'representation': representation(identity, track)})
                        keep_transfer = True
                    raise DownloadPaused("Download paused")
                # Failed decoding must not keep retrying an invalid complete
                # transfer. Network/metadata errors above retain verified bytes.
                keep_transfer = False
                phase('processing')
                self.prepare(transfer, out, track)
                phase('verifying')
                self.seal(out)
                transfer.with_suffix(transfer.suffix + ".part").unlink(missing_ok=True)
                transfer.with_suffix(transfer.suffix + ".part.json").unlink(missing_ok=True)
                return str(out)
            except Exception:
                out.unlink(missing_ok=True)
                raise
            finally:
                if not keep_transfer:
                    transfer.unlink(missing_ok=True)
                    ready.unlink(missing_ok=True)
                probe.unlink(missing_ok=True)
                probe_raw.unlink(missing_ok=True)
