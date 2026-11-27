"""Explicit, nonrecursive cleanup of verified, indexed migration duplicates."""
import hashlib
import json
from pathlib import Path
import re
import desktop_offline_location as loc
from desktop_offline_quality import quality_key


def json_file(path):
    if loc.info(path).st_size > loc.LIMIT:
        raise loc.LocationError('片单记录过大，旧副本已保留。')
    value = json.loads(Path(path).read_bytes())
    if not isinstance(value, dict):
        raise loc.LocationError('片单无法识别，旧副本已保留。')
    return value


def completed(index):
    if index.get('version') != 1 or not isinstance(index.get('items'), dict):
        raise loc.LocationError('片单无法识别，旧副本已保留。')
    result = set()
    for row in index['items'].values():
        if not isinstance(row, dict) or not isinstance(row.get('episodes'), list):
            raise loc.LocationError('片单无法识别，旧副本已保留。')
        for item in row['episodes']:
            if not isinstance(item, dict):
                raise loc.LocationError('片单无法识别，旧副本已保留。')
            if item.get('state') == 'complete' and re.fullmatch(r'[0-9]{8,24}', str(item.get('videoId', ''))):
                result.add((str(item['videoId']), quality_key(item)))
    return result


def plan(data):
    data = loc.directory(data)
    active = loc.resolve(data)
    config = loc.read(data / loc.CONFIG)
    previous = config.get('previousDirectory')
    if not previous:
        raise loc.LocationError('没有待清理的迁移前副本。')
    source = loc.directory(previous)
    if (source == active or source in active.parents or active in source.parents
            or source == data or source in data.parents
            or (data in source.parents and source != data / 'offline-library')):
        raise loc.LocationError('旧副本目录不符合迁移记录，尚未清理。')
    marker = loc.read(active / loc.OWNER)
    if marker.get('profile') != loc.profile_key(data) or marker.get('source') != str(source) or marker.get('target') != str(active):
        raise loc.LocationError('迁移记录不匹配，尚未清理。')
    rows = marker.get('files')
    if (not isinstance(rows, list) or len(rows) > 10000 or any(not isinstance(row, dict)
            or not isinstance(row.get('name'), str) or Path(row['name']).name != row['name']
            or row['name'] in ('', '.', '..') or '/' in row['name'] or '\\' in row['name']
            or not isinstance(row.get('identity'), list) or len(row['identity']) != 4 for row in rows)):
        raise loc.LocationError('迁移文件记录无效，尚未清理。')
    recorded = {row['name']: row['identity'] for row in rows}
    if len(recorded) != len(rows):
        raise loc.LocationError('迁移文件记录重复，尚未清理。')
    present = {p.name for p in source.iterdir()}
    eligible = set()
    if 'library.json' in present:
        if loc.fingerprint(loc.info(source / 'library.json')) != recorded.get('library.json'):
            raise loc.LocationError('旧片单迁移后已变化，尚未清理。')
        old_index=json_file(source / 'library.json');current_index=json_file(active / 'library.json')
        old = completed(old_index)
        current = completed(current_index)
        for video, quality in old & current:
            media = video + '_' + quality + '.mp4'
            receipt = video + '_' + quality + '.verified.json'
            if media not in recorded or receipt not in recorded:
                continue
            # A file already removed by an interrupted cleanup needs no replay.
            for name in (media, receipt):
                if name not in present:
                    continue
                if loc.fingerprint(loc.info(source / name)) != recorded[name]:
                    raise loc.LocationError('旧副本迁移后已变化，尚未清理。')
                if not (active / name).exists() or loc.digest(source / name) != loc.digest(active / name):
                    raise loc.LocationError('当前副本校验不一致，旧副本已保留。')
                eligible.add(name)
            saved = json_file(active / receipt)
            if (saved.get('bytes') != loc.info(active / media).st_size or saved.get('sha256') != loc.digest(active / media)):
                raise loc.LocationError('当前离线视频校验未通过，旧副本已保留。')
        # Only snapshots still indexed to the same completed episode/video can be reclaimed.
        from desktop_offline_social import snapshot
        for sid,row in old_index['items'].items():
            current_rows=current_index['items'].get(sid,{}).get('episodes',[])
            for entry in row['episodes']:
                ep=entry.get('episode');vid=entry.get('videoId')
                if type(ep) is not int or entry.get('state')!='complete':continue
                if not any(e.get('episode')==ep and e.get('videoId')==vid and e.get('state')=='complete' for e in current_rows):continue
                name=f'{sid}_{ep}.social.json'
                if name not in recorded or name not in present:continue
                try:
                    snapshot(active,sid,ep,vid)
                    unchanged=(loc.fingerprint(loc.info(source/name))==recorded[name]
                               and loc.digest(source/name)==loc.digest(active/name))
                except (OSError,ValueError,RuntimeError):continue
                if unchanged:eligible.add(name)
    retained = present - eligible - {'library.json', loc.OWNER}
    # Unknown/unindexed files remain together with their original library index.
    if not retained:
        if 'library.json' in present:
            eligible.add('library.json')
        if loc.OWNER in present:
            owner = loc.read(source / loc.OWNER)
            if owner.get('profile') != config['profile'] or owner.get('target') != str(source):
                raise loc.LocationError('旧目录归属记录不匹配，尚未清理。')
            eligible.add(loc.OWNER)
    entries = []
    for name in sorted(eligible, key=lambda n: (n in ('library.json', loc.OWNER), n)):
        path = source / name
        entries.append({'name': name, 'identity': loc.fingerprint(loc.info(path)), 'sha256': loc.digest(path)})
    value = {'source': str(source), 'directory': str(active), 'config': config, 'marker': loc.digest(active / loc.OWNER),
             'sourceIdentity': [source.stat().st_dev, source.stat().st_ino], 'files': entries, 'retained': sorted(retained)}
    value['token'] = hashlib.sha256(json.dumps(value, sort_keys=True).encode()).hexdigest()
    return value


def summary(value):
    return {'token': value['token'], 'source': value['source'], 'directory': value['directory'],
            'fileCount': len(value['files']), 'bytes': sum(row['identity'][0] for row in value['files']),
            'retainedCount': len(value['retained']), 'retainedNames': value['retained'][:20]}


def cleanup(data, expected):
    current = plan(data)
    if current['token'] != expected:
        raise loc.LocationError('目录在检查后发生变化，请重新检查再确认。')
    source, active = Path(current['source']), Path(current['directory'])
    released = 0
    for row in current['files']:
        # Resolve/check every parent again before each exact-file unlink.
        loc.directory(source); loc.directory(active)
        if [source.stat().st_dev, source.stat().st_ino] != current['sourceIdentity'] or loc.resolve(data) != active:
            raise loc.LocationError('保存目录发生变化，清理已停止。')
        path = source / row['name']
        if loc.fingerprint(loc.info(path)) != row['identity'] or loc.digest(path) != row['sha256']:
            raise loc.LocationError('旧文件发生变化，清理已停止。')
        if row['name'] not in ('library.json', loc.OWNER) and loc.digest(active / row['name']) != row['sha256']:
            raise loc.LocationError('当前副本发生变化，清理已停止。')
        path.unlink(); released += row['identity'][0]
    remaining = list(source.iterdir())
    if not remaining:
        # Keep the empty directory. No recursive deletion and no path supplied
        # by the frontend. Clearing this pointer permits another relocation.
        if loc.read(Path(data) / loc.CONFIG) != current['config']:
            raise loc.LocationError('保存位置记录变化，请刷新状态。')
        loc.write(Path(data) / loc.CONFIG, {**current['config'], 'previousDirectory': ''})
    return {'releasedBytes': released, 'retainedCount': len(current['retained']), 'sourceRetained': bool(remaining)}
