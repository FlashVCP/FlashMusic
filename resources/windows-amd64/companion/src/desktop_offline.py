"""An explicitly saved local library, separate from evictable playback cache."""
from pathlib import Path
import json
import re
import shutil
import threading
import time
import errno

from desktop_resource import MediaStore, ResourceError, DownloadPaused, atomic_json, read_json, digest, check_path
import desktop_offline_location as location
import desktop_offline_cleanup as cleanup
from desktop_offline_quality import quality_key, validate_quality


def save_failure(error):
    # Fixed messages only: transport exceptions can contain signed media URLs.
    if isinstance(error, ValueError) and str(error) == 'Selected definition unavailable or unsupported':
        return '本集暂不支持所选保存画质。已有文件已保留；可移除此任务后选择自动画质重新保存。'
    if isinstance(error, OSError) and (error.errno == errno.ENOSPC or getattr(error, 'winerror', None) == 112):
        return '磁盘空间不足，请释放空间后继续保存。已有离线文件已保留。'
    if isinstance(error, PermissionError):
        return '无法写入下载目录，请检查目录权限或文件占用后重试。'
    if isinstance(error, OSError) and error.errno == errno.EROFS:
        return '下载目录为只读，请更换可写入的目录后继续保存。'
    if isinstance(error, ResourceError):
        return {'Insufficient space':'下载目录剩余空间不足 1 GB，请释放空间后继续保存。',
                'Episode media unavailable':'暂时未取得本集资源，请稍后重试；已保存文件不受影响。',
                'Media preparation failed':'本集媒体处理未完成，请重试此集；其他离线文件已保留。'}.get(str(error), '保存未完成，请检查网络后重试。已下载的可续传数据会保留。')
    return '保存未完成，请检查网络或下载目录后重试。其他离线文件已保留。'


class OfflineLibrary:
    def __init__(self, server, data, *, playback_cache=None):
        self.server = server
        self.data = Path(data)
        self.root = location.resolve(self.data)
        self.root.mkdir(parents=True, exist_ok=True)
        if self.root.is_symlink():
            raise ResourceError("Invalid offline directory")
        self.media = MediaStore(server, self.root)
        self.playback_cache = playback_cache
        self.index = self.root / "library.json"
        self.guard = threading.RLock()
        self.cancel = {}
        self.phases = {}
        self.file_checks = {}
        self.active = False
        self.workers = 0
        self.active_videos = set()
        self.queue_config = self.data / 'offline-queue.json'
        check_path(self.queue_config)
        limit = read_json(self.queue_config).get('concurrency', 1)
        self.concurrency = limit if type(limit) is int and 1 <= limit <= 4 else 1
        self.migration = {'phase': 'idle', 'message': '', 'copiedBytes': 0, 'totalBytes': 0}
        self.migration_cancel = threading.Event()
        saved = read_json(self.index)
        self.items = saved.get("items", {})
        if (self.index.is_symlink() or not isinstance(self.items, dict)
                or (self.index.exists() and (saved.get("version") != 1 or "items" not in saved))):
            raise ResourceError("Invalid offline index")
        needs_save = not self.index.exists()
        for sid, row in self.items.items():
            if (not re.fullmatch(r"\d{8,24}", sid) or not isinstance(row, dict)
                    or row.get("seriesId") != sid or not isinstance(row.get("episodes"), list)):
                raise ResourceError("Invalid offline index")
            for entry in row["episodes"]:
                if (not isinstance(entry, dict) or type(entry.get("episode")) is not int
                        or not re.fullmatch(r"\d{8,24}", str(entry.get("videoId", "")))
                        or entry.get("state") not in ("queued", "downloading", "paused", "complete", "failed")):
                    raise ResourceError("Invalid offline index")
                quality_key(entry)
                if entry["state"] in ("queued", "downloading"):
                    entry["state"] = "paused"
                    needs_save = True
                if isinstance(entry.get('social'),dict) and entry['social'].get('state')=='saving':
                    entry['social']={'state':'failed','message':'附加保存已中断，可手动补充；视频文件保留。'}
                    needs_save=True
        if needs_save:
            self.save()

    def save(self):
        atomic_json(self.index, {"version": 1, "items": self.items})

    def listing(self):
        with self.guard:
            # Plain JSON snapshot, never signed addresses, paths, or keys.
            rows = json.loads(json.dumps(list(self.items.values())))
            for row in rows:
                for entry in row['episodes']:
                    stage = self.phases.get((row['seriesId'], entry['episode']))
                    if entry['state'] == 'downloading' and stage:
                        entry['phase'] = stage
                    checked = self.file_checks.get((row['seriesId'], entry['episode']))
                    if checked:
                        entry['fileCheck'] = dict(checked)
            return {"items": rows, "downloadConcurrency": self.concurrency}

    def check_file(self, sid, episode):
        # Full hashing is explicit and asynchronous, never part of list polling.
        if type(episode) is not int or not 1 <= episode <= 100000:
            raise ResourceError('Invalid episode')
        with self.guard:
            self.writable()
            entry = next((e for e in self.items.get(sid, {}).get('episodes', [])
                          if e['episode'] == episode), None)
            key = (sid, episode)
            if not entry or entry['state'] != 'complete' or self.active or self.cancel:
                raise ResourceError('Wait for the current offline operation')
            path = self.media.path(entry['videoId'], quality_key(entry))
            event = threading.Event()
            self.cancel[key] = event  # Reserves this file against removal/migration.
            self.file_checks[key] = {'state': 'checking', 'message': '正在检查完整文件…'}

            def run():
                try:
                    try:
                        valid = self.media.valid(path, strict_io=True)
                    except (OSError, ValueError, ResourceError):
                        with self.guard:
                            self.file_checks[key] = {'state': 'unavailable', 'message': '暂时无法读取文件，请检查保存目录或权限后重新检查。原记录已保留。'}
                        return
                    with self.guard:
                        if event.is_set():
                            self.file_checks.pop(key, None)
                            return
                        if valid:
                            self.file_checks[key] = {'state': 'passed', 'message': '本次检查完整，可离线观看。'}
                        else:
                            previous = dict(entry)
                            entry.update(state='failed', error='离线文件缺失或校验失败，请联网后重试保存。原文件未删除。')
                            try:
                                self.save()
                            except OSError:
                                entry.clear()
                                entry.update(previous)
                                self.file_checks[key] = {'state': 'unavailable', 'message': '文件校验未通过，但状态未能保存。请检查目录权限；原文件已保留。'}
                                return
                            self.file_checks[key] = {'state': 'failed', 'message': '文件校验未通过。'}
                finally:
                    with self.guard:
                        self.cancel.pop(key, None)

            try:
                threading.Thread(target=run, daemon=True).start()
            except RuntimeError:
                self.cancel.pop(key, None)
                self.file_checks.pop(key, None)
                raise ResourceError('File check could not start') from None
            return self.listing()

    def configure_queue(self, payload):
        limit = payload.get('concurrency')
        if type(limit) is not int or not 1 <= limit <= 4:
            raise ResourceError('同时保存集数应为 1 至 4 集')
        with self.guard:
            self.writable()
            check_path(self.queue_config)
            # A failed disk write must leave the live limit unchanged.
            atomic_json(self.queue_config, {'version': 1, 'concurrency': limit})
            self.concurrency = limit
            if self.active:
                self.kick()
            return self.listing()

    def writable(self):
        if self.migration['phase'] in ('copying', 'checking', 'cleaning'):
            raise ResourceError('离线文件正在迁移，请等待完成或停止迁移。')

    def storage_status(self):
        with self.guard:
            result = dict(self.migration, directory=str(self.root), previousDirectory='', interruptedTarget='')
            try:
                if (self.data/location.CONFIG).exists():
                    result['previousDirectory'] = location.read(self.data/location.CONFIG).get('previousDirectory', '')
                if (self.data/location.INTENT).exists():
                    intent = location.read(self.data/location.INTENT)
                    if intent.get('profile') == location.profile_key(self.data) and intent.get('source') == str(self.root):
                        result['interruptedTarget'] = intent.get('target', '')
            except (OSError, ValueError, TypeError):
                result['message'] = '保存位置记录暂时无法读取；当前离线文件保持原样。'
            return result

    def storage_command(self, action, payload):
        with self.guard:
            if action == 'storage_status':
                return self.storage_status()
            if action == 'storage_cancel':
                if self.migration['phase'] == 'copying':
                    self.migration_cancel.set()
                return self.storage_status()
            if action not in ('storage_move', 'storage_cleanup_check', 'storage_cleanup_confirm'):
                raise ResourceError('Unknown storage action')
            if self.migration['phase'] in ('copying', 'checking', 'cleaning'):
                return self.storage_status()
            if self.active or self.cancel or any(e['state'] in ('queued','downloading') for row in self.items.values() for e in row['episodes']):
                self.migration.update(phase='rejected', message='请先暂停下载，等待保存任务停止后再迁移。')
                return self.storage_status()
            if self.server._desktop_jobs.jobs:
                self.migration.update(phase='rejected', message='请先关闭播放器，再迁移离线文件。')
                return self.storage_status()
            if action in ('storage_cleanup_check', 'storage_cleanup_confirm'):
                token = payload.get('token')
                confirmed = action == 'storage_cleanup_confirm'
                review = self.migration.get('cleanupReview')
                if confirmed and (not review or not isinstance(token, str) or token != review['token']):
                    self.migration.update(phase='rejected', message='请先检查旧副本，再确认清理。', cleanupReview=None)
                    return self.storage_status()
                self.migration = {'phase': 'cleaning' if confirmed else 'checking', 'message': '正在核对旧副本和当前文件…', 'copiedBytes': 0, 'totalBytes': 0}
                def clean_worker():
                    try:
                        if confirmed:
                            result = cleanup.cleanup(self.data, token)
                            text = ('已清理核验副本，未确认文件与原片单继续保留，请手动核对后再处理。' if result['sourceRetained']
                                    else '迁移前副本已清理，可再次更换保存位置；当前离线文件保持原样。')
                            with self.guard: self.migration.update(phase='complete', message=text, cleanupResult=result)
                        else:
                            result = cleanup.summary(cleanup.plan(self.data))
                            with self.guard: self.migration.update(phase='idle', message='检查完成。清理前请确认下方目录与文件数量。', cleanupReview=result)
                    except (OSError, ValueError, TypeError, KeyError):
                        with self.guard: self.migration.update(phase='failed', message='旧副本未能完整核验或清理已停止；当前目录保持原样，请刷新后重新检查。')
                threading.Thread(target=clean_worker, daemon=True).start()
                return self.storage_status()
            target = payload.get('directory')
            if not isinstance(target,str) or not target.strip() or len(target)>4096 or '\x00' in target:
                self.migration.update(phase='rejected',message='请填写有效的新保存目录。')
                return self.storage_status()
            # Keep at most one original rollback copy. A second move needs the
            # previous copy dealt with explicitly, never accumulates silently.
            previous = self.storage_status()['previousDirectory']
            if previous and Path(previous).exists():
                self.migration.update(phase='rejected',message='上次迁移的原副本仍保留，请先处理该副本再更换位置。')
                return self.storage_status()
            self.migration_cancel.clear()
            self.migration = {'phase':'copying','message':'正在复制并校验，完成前仍使用原目录。','copiedBytes':0,'totalBytes':0}
            source = self.root
            def progress(value):
                with self.guard:
                    self.migration.update(value)
            def run():
                try:
                    result=location.relocate(self.data,source,target.strip(),cancelled=self.migration_cancel.is_set,progress=progress)
                    with self.guard:
                        self.root=Path(result['directory']);self.index=self.root/'library.json';self.media.root=self.root
                        self.migration.update(result,phase='complete',message='保存位置已切换，原目录保留一份迁移前副本，供旧版本回退读取。')
                except location.CopyCancelled as error:
                    with self.guard:self.migration.update(phase='cancelled',message=str(error))
                except location.LocationError as error:
                    with self.guard:self.migration.update(phase='failed',message=str(error))
                except (OSError,ValueError,TypeError):
                    with self.guard:self.migration.update(phase='failed',message='迁移未完成，原目录仍可使用。请核对目录、剩余空间与文件占用后继续。')
            threading.Thread(target=run,daemon=True).start()
            return self.storage_status()

    def enqueue(self, payload):
        quality = validate_quality(payload.get('quality', 'auto'))
        if 'saveSocial' in payload and type(payload['saveSocial']) is not bool:
            raise ResourceError('Invalid social selection')
        sid = str(payload.get("seriesId", ""))
        episodes = payload.get("episodes", [])
        if (not re.fullmatch(r"\d{8,24}", sid) or not isinstance(episodes, list)
                or not 1 <= len(episodes) <= 50
                or any(type(n) is not int or not 1 <= n <= 100000 for n in episodes)):
            raise ResourceError("Select between 1 and 50 episodes")
        with self.guard:
            self.writable()
            existing = self.items.get(sid)
        if existing:
            mapping = {e["episode"]: e["videoId"] for e in existing["episodes"]}
        else:
            mapping = {}
        if any(n not in mapping for n in episodes):
            meta, available = self.server.H.get_episodes(sid)
            mapping.update({e["index"]: str(e["vid"]) for e in available
                            if isinstance(e, dict) and type(e.get("index")) is int
                            and re.fullmatch(r"\d{8,24}", str(e.get("vid", "")))})
        if any(n not in mapping for n in episodes):
            raise ResourceError("Episode is not available")
        title = payload.get("title", "")
        if not isinstance(title, str) or not 1 <= len(title.strip()) <= 200:
            raise ResourceError("Invalid series title")
        with self.guard:
            self.writable()
            if len(self.items) >= 200 and sid not in self.items:
                raise ResourceError("Offline library is full")
            count = sum(len(r["episodes"]) for r in self.items.values())
            already = {e["episode"] for e in self.items.get(sid, {}).get("episodes", [])}
            if count + len(set(episodes) - already) > 1000:
                raise ResourceError("Offline library episode limit reached")
            row = self.items.setdefault(sid, {
                "seriesId": sid, "title": title.strip(),
                "episodeCount": max(mapping), "episodes": []})
            by_number = {e["episode"]: e for e in row["episodes"]}
            if len(by_number.keys() | set(episodes)) > 500:
                raise ResourceError("Offline series limit reached")
            for number in sorted(set(episodes)):
                entry = by_number.get(number)
                if entry and entry["state"] in ("complete", "downloading", "queued"):
                    continue
                if not entry:
                    entry = {"episode": number, "videoId": mapping[number]}
                    if quality != 'auto':
                        entry['quality'] = quality
                    row["episodes"].append(entry)
                entry.update(state="queued", bytes=0, totalBytes=0, error="")
                self.file_checks.pop((sid, number), None)
                entry['saveSocial']=payload.get('saveSocial',entry.get('saveSocial',False))
            row["episodes"].sort(key=lambda e: e["episode"])
            self.save()
            self.kick()
        return self.listing()

    def kick(self):
        with self.guard:
            pending = sum(e['state'] == 'queued' for row in self.items.values() for e in row['episodes'])
            for _ in range(max(0, min(self.concurrency - self.workers, pending))):
                self.workers += 1
                self.active = True
                try:
                    threading.Thread(target=self.worker, args=(True,), daemon=True).start()
                except RuntimeError:
                    self.workers -= 1
                    self.active = self.workers > 0
                    raise ResourceError('无法启动保存任务，请稍后继续。') from None

    def worker(self, registered=False):
        # Direct invocation remains useful for deterministic persistence checks.
        if not registered:
            with self.guard:
                self.workers += 1
                self.active = True
        while True:
            with self.guard:
                pending = next(((row, e) for row in self.items.values() for e in row["episodes"]
                                if e["state"] == "queued" and e['videoId'] not in self.active_videos), None)
                # Reducing the limit lets active transfers finish. Do not
                # interrupt resumable data merely because this preference changed.
                if not pending or self.workers > self.concurrency:
                    self.workers -= 1
                    self.active = self.workers > 0
                    return
                row, entry = pending
                self.active_videos.add(entry['videoId'])
                key = (row["seriesId"], entry["episode"])
                event = self.cancel[key] = threading.Event()
                self.phases[key] = 'checking'
                entry["state"] = "downloading"
            persistence_error = None
            def persist():
                nonlocal persistence_error
                try:
                    self.save()
                except OSError as error:
                    # Stop through the same path that retains resumable media.
                    # Do not let a failed index write strand the active flag or
                    # silently start the rest of a batch on an unwritable disk.
                    persistence_error = error
                    event.set()
                    raise DownloadPaused() from None
            last_update = [0.0]
            def progress(done, total):
                with self.guard:
                    entry.update(bytes=done, totalBytes=total)
                    if time.monotonic() - last_update[0] > 2:
                        persist()
                        last_update[0] = time.monotonic()
            def phase(value):
                if value in ('checking','copying','resolving','downloading','processing','verifying'):
                    with self.guard:
                        self.phases[key] = value
            def cache_progress(done, total):
                phase('copying')
                progress(done, total)
            try:
                with self.guard:
                    persist()
                # Do not auto-delete offline media to satisfy the temporary cache budget.
                if shutil.disk_usage(self.root).free < 1024 * 1024 * 1024:
                    raise ResourceError("Insufficient space")
                from desktop_offline_cache import reuse_completed
                reused = reuse_completed(self.playback_cache, self.media, entry["videoId"],
                                         quality_key(entry), paused=event.is_set, progress=cache_progress)
                if not reused:
                    self.media.ensure(entry["videoId"], quality_key(entry),
                                      paused=event.is_set, progress=progress, preserve_completed=True, phase=phase)
                with self.guard:
                    path = self.media.path(entry["videoId"], quality_key(entry))
                    entry.update(state="complete", bytes=path.stat().st_size,
                                 totalBytes=path.stat().st_size, error="")
                if entry.get('saveSocial') is True:
                    self.save_social(row['seriesId'],entry['episode'],event)
            except DownloadPaused:
                with self.guard:
                    entry.update(state="paused", error="")
            except Exception as error:
                with self.guard:
                    # A late resolver failure must not undo the user's pause.
                    # Preserve the partial file and require explicit resume.
                    cancelled = event.is_set()
                    entry.update(state="paused" if cancelled else "failed", error="" if cancelled else save_failure(error))
                    try:
                        from desktop_quality_catalog import safe_failure
                        atomic_json(self.data/'offline-download-diagnostic.json', {
                            'state': entry['state'], 'phase': self.phases.get(key, 'unknown'),
                            'quality': entry.get('quality', 'auto'), **safe_failure(error)})
                    except (OSError, ResourceError, ValueError):
                        pass
            finally:
                with self.guard:
                    self.cancel.pop(key, None)
                    self.phases.pop(key, None)
                    self.active_videos.discard(entry['videoId'])
                    if persistence_error is None:
                        try:
                            persist()
                        except DownloadPaused:
                            pass
                    if persistence_error is not None:
                        message = '下载记录未能保存，队列已暂停。' + save_failure(persistence_error)
                        # A completed file remains on disk and is revalidated
                        # on explicit continue; it must not be downloaded again.
                        entry.update(state='paused', error=message)
                        for pending_row in self.items.values():
                            for pending_entry in pending_row['episodes']:
                                if pending_entry['state'] == 'queued':
                                    pending_entry.update(state='paused', error=message)
                        for running in self.cancel.values():
                            running.set()
            # All workers retire through the same accounting path above; a
            # failed index must not report idle while another transfer is alive.

    def control(self, action, sid, episode):
        if action == "remove":
            # Player close releases its HLS job asynchronously. Wait briefly
            # for that exact handoff; never cancel an active job for deletion.
            wait_closed = getattr(self.server._desktop_jobs, 'wait_for_closed', None)
            if callable(wait_closed):
                wait_closed()
        with self.guard:
            self.writable()
            row = self.items.get(sid)
            entry = next((e for e in row["episodes"] if e["episode"] == episode), None) if row else None
            if not entry:
                raise ResourceError("Offline episode unavailable")
            event = self.cancel.get((sid, episode))
            if action == "pause":
                if event:
                    event.set()
                elif entry["state"] == "queued":
                    entry["state"] = "paused"
            elif action == "retry":
                if not event and entry["state"] != "complete":
                    self.file_checks.pop((sid, episode), None)
                    entry.update(state="queued", error="")
                    self.kick()
            elif action == "remove":
                if event:
                    raise ResourceError("Pause and wait before removing")
                # Refuse deletion while any HLS job may hold a library source.
                if self.server._desktop_jobs.jobs:
                    raise ResourceError("Close the player before removing downloads")
                from desktop_offline_social import path_for
                social_path=path_for(self.root,sid,episode)
                retained = any(e is not entry and e["videoId"] == entry["videoId"] and quality_key(e) == quality_key(entry)
                               for r in self.items.values() for e in r["episodes"])
                if not retained:
                    path = self.media.path(entry["videoId"], quality_key(entry))
                    targets = [social_path]
                    for suffix in (".mp4", ".verified.json", ".transfer", ".transfer.part", ".transfer.part.json", ".transfer.ready.json", ".transfer.ready.json.tmp",
                                   ".transfer.alternate", ".alternate-check.mp4", ".alternate-check.raw.mp4", ".raw.mp4", ".cache-copy"):
                        target = path.with_suffix(suffix)
                        if (target.parent != self.root or target.is_symlink()
                                or (target.exists() and not target.is_file())):
                            raise ResourceError("Invalid local media path")
                        targets.append(target)
                    # Validate every path before deleting any bytes. Keep the
                    # episode visible if a Windows reader prevents removal.
                    try:
                        for target in targets:
                            target.unlink(missing_ok=True)
                    except OSError:
                        entry.update(state="failed", error="删除未完成，请关闭占用文件的程序后重试。")
                        self.save()
                        raise ResourceError("Offline files could not be removed") from None
                else:
                    try:social_path.unlink(missing_ok=True)
                    except OSError:
                        entry['error']='附加内容未能移除，请关闭占用文件的程序后重试。'
                        self.save()
                        raise ResourceError('Offline snapshot could not be removed') from None
                row["episodes"].remove(entry)
                self.file_checks.pop((sid, episode), None)
                if not row["episodes"]:
                    del self.items[sid]
            else:
                raise ResourceError("Unknown offline action")
            self.save()
        return self.listing()

    def start_social(self,sid,episode):
        with self.guard:
            self.writable()
            entry=next((e for e in self.items.get(sid,{}).get('episodes',[]) if e['episode']==episode),None)
            key=(sid,episode)
            if not entry or entry['state']!='complete' or self.active or self.cancel:
                raise ResourceError('Wait for the current download or snapshot')
            event=threading.Event();self.cancel[key]=event
            previous=entry.get('social')
            entry['social']={'state':'saving'}
            try:self.save()
            except Exception:
                self.cancel.pop(key,None)
                if previous is None:entry.pop('social',None)
                else:entry['social']=previous
                raise
            def run():
                try:self.save_social(sid,episode,event)
                finally:
                    with self.guard:self.cancel.pop(key,None)
            threading.Thread(target=run,daemon=True).start()
            return self.listing()

    def save_social(self,sid,episode,event=None):
        from desktop_offline_social import capture,duration_seconds
        owned=event is None
        with self.guard:
            self.writable()
            row=self.items.get(sid,{})
            entry=next((e for e in row.get('episodes',[]) if e['episode']==episode),None)
            if not entry or entry['state']!='complete':raise ResourceError('Save video before social snapshot')
            key=(sid,episode)
            if owned:
                if key in self.cancel:raise ResourceError('Snapshot already saving')
                event=threading.Event();self.cancel[key]=event
            entry['social']={'state':'saving'}
        try:
            try:
                with self.guard:self.save()
                duration=duration_seconds(self.media.path(entry['videoId'],quality_key(entry)))
                result=capture(self.server.H,self.root,sid,episode,entry['videoId'],paused=event.is_set,duration=duration)
            except Exception:
                result={'state':'failed','message':'附加内容未完整保存；视频仍可离线观看，可联网后手动补充。'}
            with self.guard:
                entry['social']=result
                try:self.save()
                except OSError:entry['social']={'state':'failed','message':'附加保存状态未能写入；视频文件已保留。'}
        finally:
            if owned:
                with self.guard:self.cancel.pop(key,None)
        return self.listing()

    def social(self,sid,episode,kind,cursor=''):
        from desktop_offline_social import read
        with self.guard:
            self.writable()
            entry=next((e for e in self.items.get(sid,{}).get('episodes',[]) if e['episode']==episode),None)
            if not entry or entry['state']!='complete':raise ResourceError('Offline episode unavailable')
            return read(self.root,sid,episode,entry['videoId'],kind,cursor)

    def source(self, sid, episode):
        # Strict local-only: never invokes episodes, video model, CDN, or refresh.
        with self.guard:
            self.writable()
            row = self.items.get(sid, {})
            entry = next((e for e in row.get("episodes", []) if e["episode"] == episode), None)
            if not entry or entry["state"] != "complete":
                raise ResourceError("Episode has not been saved offline")
            path = self.media.path(entry["videoId"], quality_key(entry))
            if not self.media.valid(path):
                self.file_checks.pop((sid, episode), None)
                entry.update(state="failed", error="离线文件缺失或校验失败，请联网后重新保存。")
                self.save()
                raise ResourceError("Offline media is incomplete")
            return str(path)


def install(server, data):
    from fastapi import APIRouter, HTTPException, Request
    # Preserve the existing player/model/decryption/encoding choices.
    online = MediaStore(server, server.STREAM_CACHE)
    server._ensure_decrypted = online.ensure
    # Both halves must advertise the same input support. Older paired runtimes
    # keep the existing full-file path; offline never uses this loader.
    progressive = (getattr(server._desktop_jobs,'supports_media_input',False)
                   and getattr(server._desktop_jobs.encoder,'supports_media_input',False))
    if progressive:
        from desktop_progressive import open_online
        from desktop_input_trace import InputTrace
        from desktop_track_cache import TrackCache
        server._input_trace = InputTrace(Path(data)/'playback-input-diagnostic.json')
        server._online_track_cache = TrackCache()
        def online_source(video,quality="best",**controls):
            return open_online(online,video,quality,**controls)
        server._open_online_media = online_source
    else:
        online_source = online.ensure
    def source_controlled(series_id, episode, *, paused, progress, complete_file=False):
        if paused():
            raise DownloadPaused("Download paused")
        _, episodes = server.H.get_episodes(series_id)
        target = next((item for item in episodes if item.get("index") == episode), None)
        if not target or not re.fullmatch(r"[0-9]{8,24}", str(target.get("vid", ""))):
            raise ResourceError("Episode media identity unavailable")
        extra = {'complete_file':True} if complete_file and progressive else {}
        return online_source(str(target["vid"]), "desktop-resolution-v1", paused=paused, progress=progress, **extra)
    server._desktop_jobs.source_loader_controlled = source_controlled
    # Damaged offline metadata must not prevent the original online player
    # from starting, and must never be silently overwritten with an empty index.
    try:
        library = OfflineLibrary(server, data, playback_cache=online)
    except (ResourceError, OSError, ValueError, KeyError, TypeError):
        library = None
    if library is not None:
        server._desktop_jobs.offline_loader = library.source
    router = APIRouter(prefix="/desktop/offline")

    @router.get('/social/{kind}')
    def social_read(request: Request,kind: str,series_id: str,ep: int,cursor: str=''):
        from desktop_hls_service import DESKTOP_ORIGINS
        if not server._keys.is_valid(request.headers.get('x-api-key','')):raise HTTPException(401)
        if request.headers.get('origin') not in (None,*DESKTOP_ORIGINS):raise HTTPException(403)
        if library is None:raise HTTPException(409,'离线片库暂不可读')
        try:return library.social(series_id,ep,kind,cursor)
        except (OSError,ValueError,ResourceError):raise HTTPException(409,'本集未保存可读取的互动快照；视频可继续离线播放。') from None

    @router.post("")
    async def command(request: Request):
        try:
            if library is None:
                raise ResourceError("Offline index unavailable; existing files preserved")
            raw = await request.body()
            if len(raw) > 65536:
                raise ResourceError("Offline request too large")
            payload = json.loads(raw)
            if not isinstance(payload, dict):
                raise ResourceError("Invalid offline request")
            action = payload.get("action")
            if action == "list":
                return library.listing()
            # Provider lookup/disk checks do not block the local API event loop.
            from starlette.concurrency import run_in_threadpool
            if action == 'queue_config':
                return await run_in_threadpool(library.configure_queue, payload)
            if action in ('storage_status','storage_move','storage_cancel','storage_cleanup_check','storage_cleanup_confirm'):
                return await run_in_threadpool(library.storage_command, action, payload)
            if action == "enqueue":
                return await run_in_threadpool(library.enqueue, payload)
            if action == 'social_save':
                return await run_in_threadpool(library.start_social,str(payload.get('seriesId','')),payload.get('episode'))
            if action == 'check_file':
                return await run_in_threadpool(library.check_file,str(payload.get('seriesId','')),payload.get('episode'))
            if action in ("pause", "retry", "remove"):
                return await run_in_threadpool(library.control, action,
                                               str(payload.get("seriesId", "")),
                                               payload.get("episode"))
            if action == "play":
                sid, ep = str(payload.get("seriesId", "")), payload.get("episode")
                await run_in_threadpool(library.source, sid, ep)
                row = library.items[sid]
                return {"seriesId": sid, "episode": ep, "title": row["title"],
                        "total": row["episodeCount"]}
            raise ResourceError("Unknown offline action")
        except (ResourceError, ValueError, KeyError, TypeError):
            raise HTTPException(409, "离线操作未完成，请检查分集状态；删除前请关闭播放器。") from None
        except Exception:
            raise HTTPException(503, "离线保存暂时无法连接资源，请稍后重试。") from None

    server.app.include_router(router)
    return library
