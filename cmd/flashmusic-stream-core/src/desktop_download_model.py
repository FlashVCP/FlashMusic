"""Share the verified player metadata route with desktop downloads.

The existing provider and its CLI behavior remain intact. This adapter is
installed only in the desktop backend after the player recovery chain exists.
Each episode uses the player adapter's bounded read and shares its in-process
batch cache; no separate device pool or download retry loop is introduced.
"""
import re
import time

from desktop_fresh_playback import lifetime
from desktop_video_model import get_video_model


def install(provider):
    if getattr(provider, '_desktop_download_model_installed', False):
        return False
    if not all(callable(getattr(provider, name, None)) for name in
               ('api', 'video_model_tracks', 'get_video_urls', 'get_video_tracks')):
        raise ValueError('incomplete-download-provider')
    cache = provider.SG

    def ids(vids):
        if not isinstance(vids, (list, tuple)):
            raise ValueError('invalid-video-list')
        result = []
        for value in vids:
            video = str(value)
            if not re.fullmatch(r'[1-9][0-9]{7,23}', video):
                raise ValueError('invalid-video-id')
            if video not in result:
                result.append(video)
        return result

    def reject_cached(video, tracks):
        reject = getattr(provider, '_desktop_reject_media_model', None)
        if not callable(reject):
            return
        for track in tracks or []:
            if isinstance(track, dict):
                for key in ('main_url', 'backup_url'):
                    address = track.get(key)
                    if isinstance(address, str) and reject(video, address):
                        return

    def tracks(vids, force=False, batch_size=5):
        # Retain the public signature. The player adapter owns network batch
        # size; this layer must not create another parallel media fetch loop.
        if type(batch_size) is not int or batch_size < 1:
            raise ValueError('invalid-batch-size')
        result = {}
        for video in ids(vids):
            key = cache.cache_key('vmtracks', video)
            cached = cache.cache_get(key)
            if force:
                reject_cached(video, cached)
            elif cached is not None:
                result[video] = cached
                continue
            model = get_video_model(provider.api, video)
            selected = provider.video_model_tracks(model)
            if not selected:
                continue
            result[video] = selected
            ttl = int(lifetime(model, time.time()))
            if ttl > 0:
                cache.cache_set(key, selected, ttl=min(ttl, 900))
        return result

    def urls(vids, force=False):
        result = {}
        for video in ids(vids):
            key = cache.cache_key('vmodel', video)
            cached = cache.cache_get(key)
            if cached is not None and not force:
                result[video] = cached
                continue
            selected = tracks([video], force=force).get(video, [])
            best = None
            for item in selected:
                meta = item.get('video_meta') or {}
                size = meta.get('size', 0)
                try:
                    size = max(0, int(size))
                except (ValueError, TypeError):
                    size = 0
                if best is None or size > best['size']:
                    best = {'url': item.get('main_url'), 'backup': item.get('backup_url'),
                            'size': size, 'definition': meta.get('definition', '?'),
                            'shape': {name: type(item[name]).__name__ for name in
                                      ('video_meta', 'encrypt_info', 'main_url', 'size',
                                       'definition', 'codec_type', 'vwidth', 'vheight',
                                       'encrypt', 'spade_a', 'file_hash') if name in item},
                            'url_is_http': str(item.get('main_url', '')).startswith(('https://', 'http://'))}
            if best is not None:
                result[video] = best
                ttl = int(lifetime({'video_list': selected}, time.time()))
                if ttl > 0:
                    cache.cache_set(key, best, ttl=min(ttl, 300))
        return result

    provider.get_video_tracks = tracks
    provider.get_video_urls = urls
    provider._desktop_download_model_installed = True
    return True
