"""Independent, read-only player metadata routes. No account cookies or writes."""
import json
import re
import os
import hashlib
import threading
from urllib.parse import urlsplit
from pathlib import Path
from fastapi import APIRouter, Depends, HTTPException, Request
from desktop_hls_service import DESKTOP_ORIGINS
from desktop_quality_catalog import QualityCatalog, safe_failure
from desktop_quality import desktop_track_compatible
from desktop_track_cache import ModelReads


def number(value, maximum=1000000000):
    if isinstance(value, bool): return 0
    try: return min(maximum, max(0, int(value)))
    except (TypeError, ValueError, OverflowError): return 0


def quality_options(tracks):
    rows = {}
    for track in tracks:
        if not desktop_track_compatible(track): continue
        meta = track.get('video_meta') or {}
        key = str(meta.get('definition', '')).lower()
        if not re.fullmatch(r'[a-z0-9_-]{1,32}', key): continue
        width, height = number(meta.get('vwidth'), 16384), number(meta.get('vheight'), 16384)
        if not width or not height: continue
        row = {'id': key, 'width': width, 'height': height, 'bytes': number(meta.get('size'), 10**10)}
        if key not in rows or row['bytes'] > rows[key]['bytes']: rows[key] = row
    return sorted(rows.values(), key=lambda r: (min(r['width'], r['height']), r['bytes']), reverse=True)


def social_body(kind, series, video, cursor='', duration=0):
    business = {'book_id': series}
    if kind == 'comments': business.update(need_count=True, req_type=0)
    else: business.update(start_offset_time=0, playlet_item_duration=duration, need_danmaku_guide_type=[])
    return {'aid': 8662, 'comment_source': 4 if kind == 'comments' else 601, 'server_channel': 18 if kind == 'comments' else 1000,
            'group_id': video, 'group_type': 30, 'comment_type': 4 if kind == 'comments' else 20,
            'sort': 1, 'count': 20 if kind == 'comments' else 90, 'cursor': cursor,
            'compliance_status': 0, 'business_param': business}


def comment_images(content):
    """Bounded public CDN images from the observed comment response contract."""
    listing = content.get('image_data_list') if isinstance(content, dict) else None
    raw = listing.get('image_data') if isinstance(listing, dict) else None
    if not isinstance(raw, list): return []
    images, seen = [], set()
    for item in raw[:9]:
        if not isinstance(item, dict): continue
        for field in ('web_url', 'dynamic_url', 'expand_web_url'):
            url = item.get(field)
            if not isinstance(url, str) or len(url) > 4096 or any(c.isspace() for c in url): continue
            try:
                parsed = urlsplit(url)
                host = parsed.hostname or ''
                safe = parsed.scheme == 'https' and not parsed.username and not parsed.password and parsed.port in (None, 443)
                safe = safe and any(host == root or host.endswith('.' + root) for root in ('fqnovelpic.com', 'byteimg.com', 'pstatp.com', 'ibytedtos.com'))
            except ValueError: continue
            if not safe: continue
            if url not in seen:
                images.append({'url': url, 'width': number(item.get('width'), 16384), 'height': number(item.get('height'), 16384)})
                seen.add(url)
            break
    return images


def normalize_social(value, kind):
    if not isinstance(value, dict) or value.get('code') != 0: raise ValueError('Social response rejected')
    data = value.get('data')
    if not isinstance(data, dict): raise ValueError('Social response malformed')
    raw = data.get('data_list')
    if not isinstance(raw, list): raise ValueError('Social items unavailable')
    rows = []
    for entry in raw[:200]:
        if not isinstance(entry, dict): continue
        item = entry.get('comment')
        if not isinstance(item, dict): continue
        common, expand, stats = item.get('common') or {}, item.get('expand') or {}, item.get('stat') or {}
        content = common.get('content')
        if not isinstance(content, dict): continue
        text = content.get('text')
        text = text if isinstance(text, str) else ''
        images = comment_images(content) if kind != 'danmaku' else []
        if not text.strip() and not images: continue
        user = (common.get('user_info') or {}).get('base_info') or {}
        row = {'id': str(item.get('comment_id') or item.get('id') or '')[:80], 'text': text[:2000],
               'author': str(user.get('name') or user.get('nickname') or user.get('user_name') or '观众')[:80],
               'replyCount': number(stats.get('reply_count')),
               'userId': str(user.get('user_id') or '')[:30],
               'likes': number(stats.get('digg_count')), 'seconds': number(expand.get('offset_time'), 86400000) / 1000}
        if images: row['images'] = images
        rows.append(row)
    info = data.get('common_list_info') or {}
    cursor = str(info.get('cursor') or '')[:512]
    return {'items': rows, 'cursor': cursor, 'hasMore': info.get('has_more') in (True, 1),
            'total': number(info.get('total'))}


def reply_body(series, video, parent, cursor=''):
    if not re.fullmatch(r'[0-9]{5,30}', parent) or len(cursor) > 512: raise ValueError('Invalid reply request')
    return {'aid': 8662, 'comment_source': 504, 'server_channel': 18, 'comment_id': parent,
            'comment_type': 4, 'group_id': video, 'group_type': 30,
            'business_param': {'need_count': True, 'book_id': series}, 'count': 10,
            'cursor': cursor, 'compliance_status': 0}


def normalize_replies(value, parent):
    if not isinstance(value, dict) or type(value.get('code')) is not int or value['code'] != 0:
        raise ValueError('Replies rejected')
    data = value.get('data')
    if not isinstance(data, dict) or not isinstance(data.get('comment'), dict) or str(data['comment'].get('comment_id')) != parent:
        raise ValueError('Reply parent mismatch')
    raw, info = data.get('reply_list'), data.get('comment_list_info')
    if not isinstance(raw, list) or not isinstance(info, dict): raise ValueError('Replies malformed')
    rows = []
    for item in raw[:200]:
        if not isinstance(item, dict) or str(item.get('reply_to_comment_id')) != parent: continue
        common, stats = item.get('Common'), item.get('stat')
        if not isinstance(common, dict): continue
        content, user = common.get('content'), common.get('user_info')
        text = content.get('text') if isinstance(content, dict) else None
        base = user.get('base_info') if isinstance(user, dict) else None
        cid = str(item.get('reply_id', ''))
        text = text if isinstance(text, str) else ''
        images = comment_images(content)
        if not re.fullmatch(r'[0-9]{5,30}', cid) or (not text.strip() and not images): continue
        author = str(base.get('user_name') or base.get('nickname') or '观众') if isinstance(base, dict) else '观众'
        rows.append({'id': cid, 'text': text[:2000], 'author': author[:80], 'seconds': 0,
                     'userId': str(base.get('user_id') or '')[:30] if isinstance(base, dict) else '',
                     'likes': number(stats.get('digg_count')) if isinstance(stats, dict) else 0,
                     **({'images': images} if images else {})})
    return {'items': rows, 'cursor': str(info.get('cursor') or '')[:512],
            'hasMore': info.get('has_more') in (True, 1), 'total': number(info.get('total'))}


def read_social(client, video, body, parent='', *, review=False, timeout=25):
    # The provider routes comments by episode identity in the path as well as
    # the body. Its two routing headers are part of the public wire contract.
    if parent and not re.fullmatch(r'[0-9]{5,30}', parent): raise ValueError('Invalid parent')
    route = '/novel/commentapi/reply/list/' + parent if parent else '/novel/commentapi/comment/list/' + video
    url = client.build_url(route + '/v1/')
    raw = json.dumps(body, ensure_ascii=False, separators=(',', ':')).encode('utf8')
    headers = {**client.CFG['session_headers'], 'content-type': 'application/json; charset=utf-8',
               'comment-source': '1' if review else '4', 'server-channel': '34' if review else '18', 'x-ss-stub': hashlib.md5(raw).hexdigest().upper()}
    headers.update(client.sign(url, headers))
    headers.pop('accept-encoding', None)
    client.SG.throttle.wait()
    response = client.http_request('POST', url, data=raw, headers=headers, timeout=timeout, allow_redirects=False)
    try:
        if response.status_code != 200 or len(response.content) > 2*1024*1024: raise client.UpstreamResponseError(response)
        value = response.json()
        try: client.SG.check_response(value)
        except Exception as error:
            error.diagnostic = {'http_status': response.status_code, 'code': value.get('code')}
            raise
        return value
    finally: response.close()


def install(server):
    catalog = QualityCatalog(os.environ.get('HONGGUO_BACKEND_DATA_DIR'))
    quality_context = threading.local()
    diagnostic_lock = threading.Lock()
    def quality_diagnostic(value):
        try:
            folder = Path(os.environ['HONGGUO_BACKEND_DATA_DIR'])
            destination = folder / 'player-quality-switch-diagnostic.json'
            temporary = destination.with_suffix('.tmp')
            with diagnostic_lock:
                if destination.is_symlink() or temporary.is_symlink(): return
                temporary.write_text(json.dumps(value), encoding='utf-8')
                os.replace(temporary, destination)
        except (OSError, KeyError): pass
    original_model = server.ODL._video_model
    model_reads = ModelReads()
    def read_observed_model(video):
        model = original_model(video)
        try: catalog.observe(video, quality_options(server.H.video_model_tracks(model)))
        except Exception: pass  # Optional labels cannot change the media path.
        return model
    def observed_model(video):
        return model_reads.resolve(str(video),lambda:read_observed_model(video))
    server.ODL._video_model = observed_model
    def authorize(request: Request):
        if not server._keys.is_valid(request.headers.get('x-api-key', '')): raise HTTPException(401)
        if request.headers.get('origin') not in (None, *DESKTOP_ORIGINS): raise HTTPException(403)
    router = APIRouter(prefix='/desktop/player', dependencies=[Depends(authorize)])

    def episode(series, ep):
        if not re.fullmatch(r'\d{8,24}', series) or not 1 <= ep <= 100000: raise HTTPException(400)
        _, episodes = server.H.get_episodes(series)
        target = next((x for x in episodes if x.get('index') == ep), None)
        if not target or not re.fullmatch(r'\d{8,24}', str(target.get('vid', ''))): raise ValueError('Episode unavailable')
        return target

    def tracks(video, requested=None):
        original_error = None
        try:
            rows = server.H.video_model_tracks(server.ODL._video_model(video))
        except Exception as error:
            # An unavailable public model must not prevent the existing
            # read-only recovery reader from supplying the same definition.
            original_error, rows = error, []
        # Public responses can supply ByteVC2 for lower resolutions while
        # keeping only 1080p decodable. Recover metadata through our saved-account
        # reader only for the quality UI / an unavailable explicit definition.
        # Default playback still uses the untouched original selector.
        reader = getattr(server.H, '_desktop_quality_model', None)
        missing = requested is None or not any(desktop_track_compatible(x)
            and str((x.get('video_meta') or {}).get('definition', '')).lower() == requested for x in rows)
        # The public route may already have tried the account reader. Its typed
        # failure must not trigger another identical account request here.
        already_recovered = original_error is not None and 'MediaReadError' in safe_failure(original_error)['exceptionTypes']
        if callable(reader) and not already_recovered and missing and (not rows or any(not desktop_track_compatible(x) for x in rows)):
            try:
                model = reader(video)
                recovered = server.H.video_model_tracks(model) if model else []
                rows = [x for x in rows if desktop_track_compatible(x)] + [x for x in recovered if desktop_track_compatible(x)]
                catalog.observe(video, quality_options(rows))
            except Exception:
                # Optional quality metadata must not interrupt working playback.
                pass
        if not rows and original_error is not None:
            raise original_error
        return rows

    @router.get('/context')
    def context(series_id: str, ep: int):
        try:
            item = episode(series_id, ep)
            return {'seriesId': series_id, 'episode': ep, 'videoId': str(item['vid']),
                    'durationMs': number(item.get('duration'), 86400) * 1000}
        except HTTPException: raise
        except Exception: raise HTTPException(503, '发送前核对剧集失败，内容尚未发送') from None

    @router.get('/qualities')
    def qualities(series_id: str, ep: int):
        phase = 'episode'
        try:
            item = episode(series_id, ep)
            phase = 'video_model'
            cached = catalog.get(str(item['vid']))
            if cached is not None and (len(cached) > 1 or not callable(getattr(server.H, '_desktop_quality_model', None))):
                return {'qualities':cached,'cached':True}
            options = quality_options(tracks(str(item['vid'])))
            return {'qualities': options,'cached':False}
        except HTTPException: raise
        except Exception as error:
            try:
                folder = Path(os.environ['HONGGUO_BACKEND_DATA_DIR'])
                (folder / 'player-qualities-diagnostic.json').write_text(json.dumps({'phase': phase, 'errorType': type(error).__name__, **safe_failure(error)}), encoding='utf8')
            except (OSError, KeyError): pass
            raise HTTPException(503, '画质列表暂时不可用') from None

    @router.get('/{kind}')
    def social(kind: str, series_id: str, ep: int, cursor: str = '', comment_id: str = ''):
        if kind not in ('comments', 'danmaku', 'replies', 'reviews', 'review-replies') or len(cursor) > 512: raise HTTPException(400)
        if kind in ('replies','review-replies') and not re.fullmatch(r'[0-9]{5,30}', comment_id): raise HTTPException(400)
        if not re.fullmatch(r'[0-9]{8,24}',series_id) or not 1<=ep<=100000:raise HTTPException(400)
        diagnostic = {'kind': kind}
        try:
            if kind in ('reviews','review-replies'):
                from desktop_reviews import review_body
                parent = comment_id if kind=='review-replies' else ''
                value=read_social(server.H,series_id,review_body(series_id,cursor,parent),parent,review=True)
                return normalize_replies(value,parent) if parent else normalize_social(value,'reviews')
            item = episode(series_id, ep)
            body = reply_body(series_id, str(item['vid']), comment_id, cursor) if kind == 'replies' else social_body(kind, series_id, str(item['vid']), cursor, number(item.get('duration'), 86400000))
            value = read_social(server.H, str(item['vid']), body, comment_id if kind == 'replies' else '')
            diagnostic.update(code=value.get('code'), upperCode=value.get('Code'), keys=list(value.keys()), dataKeys=list(value.get('data', {}).keys()) if isinstance(value.get('data'), dict) else [])
            def shape(v, depth=0):
                if depth > 5: return type(v).__name__
                if isinstance(v, dict): return {k: shape(x, depth+1) for k,x in list(v.items())[:50]}
                if isinstance(v, list): return {'length':len(v), 'first':shape(v[0],depth+1) if v else None}
                return type(v).__name__
            diagnostic['shape'] = shape(value.get('data'))
            return normalize_replies(value, comment_id) if kind == 'replies' else normalize_social(value, kind)
        except HTTPException: raise
        except Exception as error:
            diagnostic.update(errorType=type(error).__name__, safeResponse=getattr(error, 'diagnostic', None))
            try:
                folder = Path(os.environ['HONGGUO_BACKEND_DATA_DIR'])
                (folder / ('player-' + kind + '-diagnostic.json')).write_text(json.dumps(diagnostic), encoding='utf8')
            except (OSError, KeyError): pass
            raise HTTPException(503, '互动内容暂时不可用，视频可继续播放') from None

    # An explicit choice never silently becomes another definition. Default
    # calls retain the exact original selector and cache identity.
    original = server._vm_track
    def selected_track(video, quality='best'):
        if not quality.startswith('player-'):
            original_error = None
            try:
                selected = original(video, quality)
            except Exception as error:
                original_error, selected = error, None
            if original_error is not None and quality in ('auto', 'best'):
                # The offline saver uses this selector too. Its public model can
                # fail while the already installed desktop download reader can
                # still resolve the same video. Keep successful original reads.
                reader = getattr(server.H, 'get_video_tracks', None)
                if callable(reader):
                    try:
                        rows = [row for row in reader([str(video)]).get(str(video), [])
                                if desktop_track_compatible(row)]
                        track, definition, _ = server.ODL._pick_track(rows, quality)
                        if track and desktop_track_compatible(track):
                            meta, enc = track.get('video_meta') or {}, track.get('encrypt_info') or {}
                            return {'url': track.get('main_url'), 'backup_url': track.get('backup_url'),
                                    'spade_a': enc.get('spade_a'), 'encrypt': bool(enc.get('encrypt')),
                                    'definition': meta.get('definition') or definition, 'size': meta.get('size', 0)}
                    except Exception:
                        pass
            if original_error is not None:
                raise original_error
            if selected is not None or quality != 'desktop-resolution-v1':
                return selected
            # A successful public model can contain only ByteVC2 tracks. The
            # bundled decoder cannot use them; recover a compatible model via
            # the existing read-only playback adapter, without changing any
            # successful original selection or choosing an unsupported codec.
            reader = getattr(server.H, '_desktop_quality_model', None)
            if not callable(reader): return None
            model = reader(video)
            if not model: return None
            from desktop_quality import choose_desktop_track
            track, definition, _ = choose_desktop_track(server.H.video_model_tracks(model))
            if not track: return None
            meta, enc = track.get('video_meta') or {}, track.get('encrypt_info') or {}
            return {'url':track.get('main_url'),'backup_url':track.get('backup_url'),
                    'spade_a':enc.get('spade_a'),'encrypt':bool(enc.get('encrypt')),
                    'definition':meta.get('definition') or definition,'size':meta.get('size',0)}
        key = quality[7:]
        quality_context.phase = 'video_model'
        rows = tracks(video, requested=key)
        quality_context.phase = 'select_track'
        matches = [x for x in rows if desktop_track_compatible(x)
                   and str((x.get('video_meta') or {}).get('definition', '')).lower() == key]
        if not matches: raise ValueError('Selected definition unavailable or unsupported')
        track = max(matches, key=lambda x: number((x.get('video_meta') or {}).get('size'), 10**10))
        meta, enc = track.get('video_meta') or {}, track.get('encrypt_info') or {}
        quality_context.phase = 'media_prepare'
        return {'url': track.get('main_url'), 'backup_url': track.get('backup_url'), 'spade_a': enc.get('spade_a'), 'encrypt': bool(enc.get('encrypt')),
                'definition': key, 'size': meta.get('size', 0)}
    server._vm_track = selected_track
    def quality_source(series, ep, quality, *, paused=None, progress=None, complete_file=False):
        if not re.fullmatch(r'[a-z0-9_-]{1,32}', quality): raise ValueError('Invalid definition')
        quality_context.phase = 'episode'
        try:
            video = str(episode(series, ep)['vid'])
            quality_context.phase = 'media_prepare'
            controls = {} if paused is None and progress is None else {
                'paused': paused or (lambda: False), 'progress': progress or (lambda done, total: None)}
            loader = getattr(server,'_open_online_media',server._ensure_decrypted)
            if complete_file and hasattr(server,'_open_online_media'):controls['complete_file']=True
            result = loader(video, 'player-' + quality, **controls)
            quality_diagnostic({'status':'prepared', 'quality':quality})
            return result
        except Exception as error:
            quality_diagnostic({'status':'failed', 'quality':quality, 'phase':quality_context.phase, **safe_failure(error)})
            raise
        finally:
            quality_context.phase = None
    server._desktop_jobs.quality_loader = quality_source
    server._desktop_jobs.quality_loader_controlled = quality_source
    server.app.include_router(router)

