"""Save verified complete playback bytes independently in the offline library.

No metadata/CDN requests, quality substitution, source deletion or hard links.
The caller keeps the existing download path when no exact verified cache exists.
"""
import hashlib
import os
import re

from desktop_resource import DownloadPaused, cancellable_lock, check_path, read_json


def reuse_completed(source, destination, video, quality, *, paused=lambda: False,
                   progress=lambda done, total: None):
    if source is None or source.root.resolve() == destination.root.resolve():
        return False
    cached = source.path(video, quality)
    target = destination.path(video, quality)
    temporary = target.with_suffix('.cache-copy')
    with cancellable_lock(destination.lock(target.name), paused):
        if destination.valid(target, adopt=True):
            return True
        with cancellable_lock(source.lock(cached.name), paused):
            # Only a receipt issued after complete media validation qualifies.
            # Never adopt a raw/partial/unsealed cache or infer another quality.
            try:
                check_path(cached)
                check_path(cached.with_suffix('.verified.json'))
                receipt = read_json(cached.with_suffix('.verified.json'))
                size, expected = receipt.get('bytes'), receipt.get('sha256')
                if (type(size) is not int or not 0 < size <= 1024**3
                        or not isinstance(expected, str) or not re.fullmatch('[0-9a-f]{64}', expected)
                        or not cached.is_file() or cached.stat().st_size != size):
                    return False
            except (OSError, ValueError):
                return False
            for path in (target, target.with_suffix('.verified.json'),
                         target.with_suffix('.verified.json.tmp'), temporary):
                check_path(path)
            temporary.unlink(missing_ok=True)
            try:
                if paused():
                    raise DownloadPaused('Download paused')
                try:
                    reader = cached.open('rb')
                except OSError:
                    return False
                with reader, temporary.open('xb') as writer:
                    hashed, copied = hashlib.sha256(), 0
                    while copied < size:
                        if paused():
                            raise DownloadPaused('Download paused')
                        chunk = reader.read(min(1024 * 1024, size - copied))
                        if not chunk:
                            return False
                        writer.write(chunk)
                        hashed.update(chunk)
                        copied += len(chunk)
                        progress(copied, size)
                    if reader.read(1) or hashed.hexdigest() != expected:
                        return False
                    writer.flush()
                    os.fsync(writer.fileno())
                if paused():
                    raise DownloadPaused('Download paused')
                # Copied bytes match the already validated complete file.
                # Seal the new independent file through the existing store.
                os.replace(temporary, target)
                destination.seal(target)
                return True
            finally:
                temporary.unlink(missing_ok=True)
