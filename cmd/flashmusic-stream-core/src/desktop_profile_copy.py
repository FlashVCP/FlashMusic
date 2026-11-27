"""Verified local profile copy for a later shutdown-time migration coordinator.

Does not activate a profile, rewrite ownership records, remove originals, decrypt
credentials or touch the network. The caller must hold a quiescence lease across
all app/backend/WebView writers. A verified copy alone is NOT a migrated profile.
"""
import hashlib
import json
import os
from pathlib import Path
import shutil
import stat
import uuid

MARKER = '.hongguo-profile-copy-v1.json'
MAX_FILES = 100000
MAX_DEPTH = 64
MAX_MARKER = 32 * 1024 * 1024
RESERVE_BYTES = 64 * 1024 * 1024


class ProfileCopyError(ValueError):
    pass


def _info(path, is_dir=False):
    value = Path(path).lstat()
    if (stat.S_ISLNK(value.st_mode) or getattr(value, 'st_file_attributes', 0) & 0x400
            or not (stat.S_ISDIR(value.st_mode) if is_dir else stat.S_ISREG(value.st_mode))
            or not is_dir and value.st_nlink != 1):
        raise ProfileCopyError('资料包含链接或非普通文件，未切换数据目录。')
    return value


def _directory(path, allow_root=False):
    path = Path(path)
    if not path.is_absolute() or str(path).startswith(('\\\\', '//')) or not allow_root and path == Path(path.anchor):
        raise ProfileCopyError('请选择本机磁盘中的应用资料目录。')
    for part in [path, *path.parents]:
        _info(part, True)
    return path.resolve()


def _identity(value):
    return [value.st_dev, value.st_ino, value.st_size, value.st_mtime_ns]


def _guard(lease):
    if not callable(lease) or lease() is not True:
        raise ProfileCopyError('资料尚未停止写入，仍使用原目录。')


def inventory(root):
    root = _directory(root)
    rows = []
    def walk(parent, depth):
        if depth > MAX_DEPTH:
            raise ProfileCopyError('资料目录层级过深。')
        for path in sorted(parent.iterdir(), key=lambda p: p.name):
            raw = path.lstat()
            is_dir = stat.S_ISDIR(raw.st_mode)
            value = _info(path, is_dir)
            rows.append({'name': path.relative_to(root).as_posix(), 'directory': is_dir,
                         'identity': _identity(value) if not is_dir else [value.st_dev, value.st_ino]})
            if len(rows) > MAX_FILES:
                raise ProfileCopyError('资料文件数量超出单次迁移上限。')
            if is_dir:
                walk(path, depth + 1)
    walk(root, 0)
    return rows


def layout(roles):
    if not isinstance(roles, dict) or set(roles) - {'data', 'webview', 'offline'} or not {'data', 'webview'} <= set(roles):
        raise ProfileCopyError('资料目录信息不完整。')
    paths = {role: _directory(value) for role, value in roles.items()}
    roots = []
    for path in sorted(set(paths.values()), key=lambda p: (len(p.parts), str(p))):
        if not any(root == path or root in path.parents for root in roots):
            roots.append(path)
    bindings = {}
    for role, path in paths.items():
        root = next(root for root in roots if root == path or root in path.parents)
        bindings[role] = (Path('roots') / str(roots.index(root)) / path.relative_to(root)).as_posix()
    return roots, bindings


def _target(path, roots):
    path = Path(path)
    parent = _directory(path.parent, allow_root=True)
    if not path.is_absolute() or path.name in ('', '.', '..') or path != parent / path.name:
        raise ProfileCopyError('目标目录无效。')
    # Resolve existing junctions before trusting any relationship.
    if path.exists() or path.is_symlink():
        path = _directory(path)
    for source in roots:
        if path == source or path in source.parents or source in path.parents:
            raise ProfileCopyError('目标与现有资料目录不能相互包含。')
    return path


def _write_marker(target, marker):
    _directory(target)
    raw = json.dumps(marker, ensure_ascii=False, separators=(',', ':')).encode()
    if len(raw) > MAX_MARKER:
        raise ProfileCopyError('迁移校验记录过大。')
    path = target / MARKER
    if path.exists():
        _info(path)
    temporary = target / ('.profile-control-' + uuid.uuid4().hex)
    try:
        with temporary.open('xb') as output:
            output.write(raw); output.flush(); os.fsync(output.fileno())
        if path.exists():
            _info(path)
        os.replace(temporary, path)
    finally:
        if temporary.exists():
            _info(temporary); temporary.unlink()


def _digest(path, lease, cancelled):
    before = _identity(_info(path))
    result = hashlib.sha256()
    with Path(path).open('rb') as stream:
        while True:
            _guard(lease)
            if cancelled():
                raise ProfileCopyError('已停止复制，仍使用原目录；已复制文件可继续校验。')
            block = stream.read(1024 * 1024)
            if not block:
                break
            result.update(block)
    if _identity(_info(path)) != before:
        raise ProfileCopyError('文件在校验期间变化，未切换目录。')
    return result.hexdigest()


def copy_profile(roles, target, *, quiescence_lease, cancelled=lambda: False, progress=lambda value: None):
    """Copy stopped writers' exact bytes, resumably. Never commits active roots.

    The required lease is deliberately not a boolean parameter. Startup/lifecycle
    integration must recheck its held process/lock lease each time it is called.
    """
    _guard(quiescence_lease)
    roots, bindings = layout(roles)
    target = _target(target, roots)
    snapshots = [{'source': str(root), 'files': inventory(root)} for root in roots]
    validate_snapshot = getattr(quiescence_lease, 'validate_snapshot', None)
    if callable(validate_snapshot):validate_snapshot(snapshots)
    if sum(len(s['files']) for s in snapshots) > MAX_FILES:
        raise ProfileCopyError('资料文件数量超出单次迁移上限。')
    base = {'schema': 1, 'sources': snapshots, 'bindings': bindings}
    resumed = target.exists()
    if resumed:
        marker_path = target / MARKER
        if _info(marker_path).st_size > MAX_MARKER:
            raise ProfileCopyError('已有目标校验记录过大。')
        marker = json.loads(marker_path.read_bytes())
        if (not isinstance(marker, dict) or set(marker) != {'schema','sources','bindings','state'}
                or marker.get('state') not in ('copying','verified-copy')
                or any(marker.get(k) != v for k,v in base.items())):
            raise ProfileCopyError('已有目标不属于本次资料快照，不会覆盖。')
        _write_marker(target, {**base, 'state':'copying'})
    else:
        total = sum(row['identity'][2] for snapshot in snapshots for row in snapshot['files'] if not row['directory'])
        if shutil.disk_usage(target.parent).free < total + RESERVE_BYTES:
            raise ProfileCopyError('目标剩余空间不足，尚未复制。')
        target.mkdir()  # Exclusive creation; never reuse unrelated contents.
        _write_marker(target, {**base, 'state': 'copying'})
    expected = {MARKER, 'roots'}
    for i, snapshot in enumerate(snapshots):
        expected.add(f'roots/{i}')
        expected.update(f'roots/{i}/'+row['name'] for row in snapshot['files'])
    actual = {row['name'] for row in inventory(target)}
    if actual - expected:
        raise ProfileCopyError('目标含有未确认的文件，未覆盖或切换。')
    missing = sum(row['identity'][2] for i,s in enumerate(snapshots) for row in s['files']
                  if not row['directory'] and not (target/'roots'/str(i)/row['name']).exists())
    if shutil.disk_usage(target).free < missing + RESERVE_BYTES:
        raise ProfileCopyError('目标剩余空间不足，仍使用原目录。')
    copied = 0
    hashes = hashlib.sha256()
    verified_files = []
    for i, snapshot in enumerate(snapshots):
        root = roots[i]; destination_root = target/'roots'/str(i)
        for folder in [target/'roots', destination_root]:
            if folder.exists(): _directory(folder)
            else: folder.mkdir()
        for row in snapshot['files']:
            _guard(quiescence_lease)
            if cancelled(): raise ProfileCopyError('已停止复制，仍使用原目录；已复制文件可继续校验。')
            source, destination = root/row['name'], destination_root/row['name']
            _directory(source.parent);_directory(destination.parent)
            current = _info(source, row['directory'])
            identity = [current.st_dev,current.st_ino] if row['directory'] else _identity(current)
            if identity != row['identity']:
                raise ProfileCopyError('原资料发生变化，未切换目录。')
            if row['directory']:
                if destination.exists(): _directory(destination)
                else: destination.mkdir()
                continue
            original_digest = _digest(source, quiescence_lease, cancelled)
            if destination.exists():
                if _info(destination).st_size != row['identity'][2] or _digest(destination,quiescence_lease,cancelled) != original_digest:
                    raise ProfileCopyError('已复制文件不一致，不会覆盖。')
            else:
                temporary = destination.with_name('.profile-copy-' + uuid.uuid4().hex)
                try:
                    with source.open('rb') as stream, temporary.open('xb') as output:
                        while True:
                            _guard(quiescence_lease)
                            if cancelled():raise ProfileCopyError('已停止复制，仍使用原目录；已复制文件可继续校验。')
                            block = stream.read(1024 * 1024)
                            if not block:break
                            output.write(block)
                        output.flush();os.fsync(output.fileno())
                    if (_identity(_info(source)) != row['identity'] or _info(temporary).st_size != row['identity'][2]
                            or _digest(temporary,quiescence_lease,cancelled) != original_digest):
                        raise ProfileCopyError('复制校验失败，仍使用原目录。')
                    if destination.exists():raise ProfileCopyError('目标文件被其他程序创建，不会覆盖。')
                    temporary.rename(destination)
                finally:
                    if temporary.exists():_info(temporary);temporary.unlink()
            copied += row['identity'][2]
            hashes.update(f'{i}/{row["name"]}\0{original_digest}\n'.encode())
            verified_files.append({'name':f'roots/{i}/'+row['name'],'sha256':original_digest})
            progress({'copiedBytes':copied})
    _guard(quiescence_lease)
    if any(inventory(root) != snapshot['files'] for root,snapshot in zip(roots,snapshots)):
        raise ProfileCopyError('原目录在复制期间发生变化，未切换目录。')
    if {row['name'] for row in inventory(target)} != expected:
        raise ProfileCopyError('目标目录校验不完整，未切换目录。')
    # Re-read both sides after all copies: a late edit of an earlier file must fail.
    for i,snapshot in enumerate(snapshots):
        for row in snapshot['files']:
            if not row['directory'] and _digest(roots[i]/row['name'],quiescence_lease,cancelled) != _digest(target/'roots'/str(i)/row['name'],quiescence_lease,cancelled):
                raise ProfileCopyError('最终内容校验失败，未切换目录。')
    _guard(quiescence_lease)
    if any(inventory(root) != snapshot['files'] for root,snapshot in zip(roots,snapshots)) or {row['name'] for row in inventory(target)} != expected:
        raise ProfileCopyError('最终校验期间目录发生变化，未切换目录。')
    if cancelled():raise ProfileCopyError('已停止复制，仍使用原目录。')
    _write_marker(target, {**base, 'state':'verified-copy'})
    return {'state':'verified-copy','activeProfileChanged':False,'originalsRetained':True,
            'copiedBytes':copied,'files':sum(not row['directory'] for s in snapshots for row in s['files']),
            'roots':{role:str(target/relative) for role,relative in bindings.items()},
            'verifiedFiles':verified_files,
            'snapshotDigest':hashes.hexdigest(),'resumed':resumed}
