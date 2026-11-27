"""Local offline-library relocation. No network, accounts, or recursive deletion.

The caller owns the offline queue lock and keeps readers/downloads stopped.
An interrupted copy never changes the active location. Original files are kept
as one rollback copy; deleting that copy is a separate explicit operation.
"""
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import stat
import uuid

CONFIG = 'offline-location-v1.json'
INTENT = 'offline-migration-v1.json'
OWNER = '.hongguo-offline-location.json'
PART = '.hongguo-copy-'
LIMIT = 4 * 1024 * 1024


class LocationError(ValueError):
    pass


class CopyCancelled(LocationError):
    pass


def info(path, directory=False):
    value = Path(path).lstat()
    if (stat.S_ISLNK(value.st_mode) or getattr(value, 'st_file_attributes', 0) & 0x400
            or not (stat.S_ISDIR(value.st_mode) if directory else stat.S_ISREG(value.st_mode))
            or (not directory and value.st_nlink != 1)):
        raise LocationError('目录包含链接或非普通文件，尚未切换保存位置。')
    return value


def directory(path):
    path = Path(path)
    if not path.is_absolute() or str(path).startswith(('\\\\', '//')):
        raise LocationError('请选择本机磁盘上的绝对目录。')
    for part in [path, *path.parents]:
        info(part, True)
    return path.resolve()


def profile_key(data):
    return hashlib.sha256(os.path.normcase(str(directory(data))).encode()).hexdigest()


def read(path):
    if info(path).st_size > LIMIT:
        raise LocationError('目录记录过大，尚未切换保存位置。')
    value = json.loads(Path(path).read_bytes())
    if not isinstance(value, dict) or value.get('schema') != 1:
        raise LocationError('目录记录无法识别，原文件已保留。')
    return value


def write(path, value):
    path = Path(path)
    if path.exists():
        info(path)
    raw = json.dumps(value, ensure_ascii=False, separators=(',', ':')).encode()
    if len(raw) > LIMIT:
        raise LocationError('目录记录过大。')
    temporary = path.with_name('.hongguo-control-' + uuid.uuid4().hex)
    try:
        with temporary.open('xb') as output:
            output.write(raw); output.flush(); os.fsync(output.fileno())
        if path.exists():
            info(path)
        os.replace(temporary, path)
    finally:
        temporary.unlink(missing_ok=True)


def fingerprint(value):
    return [value.st_size, value.st_mtime_ns, value.st_dev, value.st_ino]


def inventory(root):
    root = directory(root)
    rows = []
    for path in sorted(root.iterdir()):
        if path.name == OWNER:
            continue
        if path.name.startswith(PART) or path.name.startswith('.hongguo-control-'):
            raise LocationError('当前目录仍有未完成的迁移，请先处理。')
        value = info(path)
        rows.append({'name': path.name, 'identity': fingerprint(value)})
        if len(rows) > 10000:
            raise LocationError('目录文件过多，请先整理后迁移。')
    if not any(row['name'] == 'library.json' for row in rows):
        raise LocationError('离线片单索引缺失，尚未迁移。')
    return rows


def digest(path):
    info(path)
    result = hashlib.sha256()
    with Path(path).open('rb') as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b''):
            result.update(block)
    return result.hexdigest()


def resolve(data):
    data = directory(data)
    config = data / CONFIG
    if not config.exists():
        return data / 'offline-library'
    value = read(config)
    if set(value) != {'schema', 'directory', 'previousDirectory', 'profile'} or value['profile'] != profile_key(data):
        raise LocationError('保存位置与当前资料不一致，原文件已保留。')
    root = directory(value['directory'])
    if root == data or root in data.parents or data in root.parents:
        raise LocationError('保存位置不能指向账号资料目录。')
    marker = read(root / OWNER)
    if marker.get('profile') != value['profile'] or marker.get('target') != str(root):
        raise LocationError('新保存位置的归属记录不完整。')
    return root


def prepare(data, source, target):
    data, source = directory(data), directory(source)
    if source != resolve(data).resolve():
        raise LocationError('原目录不是当前离线保存位置，尚未迁移。')
    target = Path(target)
    if not target.is_absolute() or target.name in ('', '.', '..'):
        raise LocationError('请填写本机磁盘上的新目录。')
    parent = directory(target.parent)
    target = parent / target.name
    if (target == source or target in source.parents or source in target.parents
            or target == data or target in data.parents or data in target.parents):
        raise LocationError('新目录须在当前资料与离线目录之外。')
    rows = inventory(source)
    marker = {'schema': 1, 'profile': profile_key(data), 'source': str(source),
              'target': str(target), 'files': rows}
    resumed = target.exists()
    if resumed:
        directory(target)
        previous = read(target / OWNER)
        active = previous.pop('activeTemp', None)
        if previous != marker:
            raise LocationError('目标目录已有其他内容，不会覆盖。请选择新的空目录。')
        expected = {row['name'] for row in rows} | {OWNER}
        if active is not None:
            if (not isinstance(active, dict) or set(active) != {'name', 'sourceName'}
                    or not re.fullmatch(re.escape(PART) + r'[0-9a-f]{32}', str(active['name']))
                    or active['sourceName'] not in {row['name'] for row in rows}):
                raise LocationError('未完成复制记录无法识别，原文件已保留。')
            expected.add(active['name'])
        for path in target.iterdir():
            if path.name not in expected:
                raise LocationError('目标目录出现其他文件，请先核对。')
            info(path)
        if active is not None:
            temporary = target / active['name']
            if temporary.exists():
                maximum = next(row['identity'][0] for row in rows if row['name'] == active['sourceName'])
                if info(temporary).st_size > maximum:
                    raise LocationError('未完成复制文件出现变化，原文件已保留。')
                temporary.unlink()
            write(target / OWNER, marker)
    required = sum(row['identity'][0] for row in rows)
    if shutil.disk_usage(parent).free < required + 64 * 1024 * 1024:
        raise LocationError('目标磁盘剩余空间不足，请更换位置。')
    if not resumed:
        target.mkdir()  # exclusive: a concurrently created target is never reused
        write(target / OWNER, marker)
    return data, source, target, marker, resumed


def relocate(data, source, target, *, cancelled=lambda: False, progress=lambda value: None):
    data, source, target, marker, resumed = prepare(data, source, target)
    write(data / INTENT, {'schema': 1, 'profile': marker['profile'], 'source': str(source), 'target': str(target)})
    total = sum(row['identity'][0] for row in marker['files'])
    copied = 0
    for row in marker['files']:
        if cancelled():
            raise CopyCancelled('迁移已停止，仍使用原目录；已复制文件保留，可继续迁移。')
        original, destination = source / row['name'], target / row['name']
        if fingerprint(info(original)) != row['identity']:
            raise LocationError('原文件在迁移期间发生变化，仍使用原目录。')
        if destination.exists():
            if info(destination).st_size != row['identity'][0] or digest(destination) != digest(original):
                raise LocationError('目标文件与原文件不一致，不会覆盖；仍使用原目录。')
            copied += row['identity'][0]
            progress({'copiedBytes': copied, 'totalBytes': total, 'resumed': resumed})
            continue
        temporary = target / (PART + uuid.uuid4().hex)
        checksum, written = hashlib.sha256(), 0
        write(target / OWNER, {**marker, 'activeTemp': {'name': temporary.name, 'sourceName': row['name']}})
        try:
            with original.open('rb') as stream, temporary.open('xb') as output:
                while True:
                    if cancelled():
                        raise CopyCancelled('迁移已停止，仍使用原目录；已复制文件保留，可继续迁移。')
                    block = stream.read(1024 * 1024)
                    if not block: break
                    output.write(block); checksum.update(block); written += len(block)
                    progress({'copiedBytes': copied + written, 'totalBytes': total, 'resumed': resumed})
                output.flush(); os.fsync(output.fileno())
            if written != row['identity'][0] or fingerprint(info(original)) != row['identity'] or digest(temporary) != checksum.hexdigest():
                raise LocationError('复制校验未通过，仍使用原目录。')
            # Windows rename refuses replacement; explicit existence check also
            # protects other supported platforms against accidental overwrite.
            if destination.exists():
                raise LocationError('目标文件在迁移期间出现，不会覆盖。')
            temporary.rename(destination)
            copied += written
        finally:
            # Only this invocation's exclusive random temporary file is removed.
            if temporary.exists():
                info(temporary); temporary.unlink()
            write(target / OWNER, marker)
    if cancelled():
        raise CopyCancelled('迁移已停止，仍使用原目录；已复制文件保留，可继续迁移。')
    if inventory(source) != marker['files']:
        raise LocationError('原目录在迁移期间发生变化，仍使用原目录。')
    expected = {row['name'] for row in marker['files']} | {OWNER}
    if {p.name for p in target.iterdir()} != expected:
        raise LocationError('新目录含有未确认文件，尚未切换保存位置。')
    for row in marker['files']:
        if fingerprint(info(source / row['name'])) != row['identity'] or digest(source / row['name']) != digest(target / row['name']):
            raise LocationError('最终校验发现文件变化，仍使用原目录。')
    # The pointer is the sole commit point. All previous bytes remain usable
    # by rollback builds, even after successful relocation.
    write(data / CONFIG, {'schema': 1, 'directory': str(target),
                         'previousDirectory': str(source), 'profile': marker['profile']})
    return {'directory': str(target), 'previousDirectory': str(source),
            'copiedBytes': copied, 'totalBytes': total, 'sourceRetained': True, 'resumed': resumed}
