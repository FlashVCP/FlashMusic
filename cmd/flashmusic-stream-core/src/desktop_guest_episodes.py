"""Read episode lists with the anonymous native-free protocol.

Installed only for the packaged public profile. Custom providers are untouched.
The returned list is validated against the requested series before caching.
"""
import re
from pathlib import Path


def read(context, identity, prepare=None, send=None):
    from desktop_series_metadata import prepare as prepare_request
    from desktop_latest_releases import read_payload
    if not re.fullmatch(r'[1-9][0-9]{7,23}', str(identity)):
        raise ValueError('invalid-series-id')
    url, body, headers = (prepare or prepare_request)(context, str(identity))
    result = (send or read_payload)(url, body, headers)
    data = result.get('data') if isinstance(result, dict) and str(result.get('code')) == '0' else None
    video = data.get('video_data') if isinstance(data, dict) else None
    if not isinstance(video, dict) or str(video.get('series_id_str') or video.get('series_id')) != str(identity):
        raise ValueError('episode-series-mismatch')
    episodes = video.get('video_list')
    if not isinstance(episodes, list) or not 1 <= len(episodes) <= 100000:
        raise ValueError('episode-list-unavailable')
    seen = set()
    for row in episodes:
        if not isinstance(row, dict) or type(row.get('vid_index')) is not int or not 1 <= row['vid_index'] <= 100000:
            raise ValueError('invalid-episode-index')
        if row['vid_index'] in seen or not re.fullmatch(r'[1-9][0-9]{7,23}', str(row.get('vid', ''))):
            raise ValueError('invalid-episode-identity')
        seen.add(row['vid_index'])
    return video


def install(client, directory):
    original = client.get_episodes
    def episodes(identity):
        from desktop_spare_player import device_path
        from phone_account_device import load_context, COOKIE_NAMES
        from desktop_episode_cache import usable_episode_cache
        identity = str(identity)
        key = client.SG.cache_key('episodes', identity)
        cached = client.SG.cache_get(key)
        if usable_episode_cache(cached, identity):
            return cached
        # Usually search has already established this device. A cold homepage
        # play still gets the original route first. Recover only an identified
        # local signer failure, never an upstream refusal or unknown request.
        path = device_path(Path(directory))
        context = load_context(path)
        if context is None:
            from desktop_legacy_signer import LegacySigningUnavailable
            try:
                return original(identity)
            except LegacySigningUnavailable as original_error:
                from desktop_guest_device import ensure
                try:
                    # The same durable initializer used by search forbids
                    # repeating a rejected/unknown registration or rotating IDs.
                    ensure(path)
                    context = load_context(path)
                    if context is None:raise ValueError('guest-device-unavailable')
                except Exception:
                    raise original_error from None
        cookies = context.get('cookies', {})
        if not isinstance(cookies, dict) or set(cookies) - COOKIE_NAMES or cookies.get('store-region-src') == 'uid':
            raise ValueError('not-anonymous')
        result = client._parse_episode_detail(identity, read(context, identity))
        if not usable_episode_cache(result, identity):
            raise ValueError('episode-list-unavailable')
        client.SG.cache_set(key, result, ttl=21600)
        return result
    client.get_episodes = episodes
