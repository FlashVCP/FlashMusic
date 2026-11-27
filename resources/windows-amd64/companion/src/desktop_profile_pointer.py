"""Stage a verified stopped-profile copy for Rust's next-start selector.

The caller supplies writer handles captured before requesting app shutdown.
This module does not stop processes, restart the app, or remove the old profile.
"""
import hashlib
import json
import os
from pathlib import Path
import re
import uuid

import desktop_profile_copy as copier
import desktop_profile_prepare as prepare
from desktop_profile_lease import ProfileReadLease

CONTROL = 'location-v1.json'


def control_path(local_data, app_id):
    if not isinstance(app_id, str) or not re.fullmatch(r'[A-Za-z0-9.-]{1,160}', app_id):
        raise copier.ProfileCopyError('应用标识无效，尚未切换资料。')
    local_data = copier._directory(local_data)
    return local_data / 'HongguoProfileLocations' / app_id / CONTROL


def _stage_pending(roles, target, local_data, app_id, lease):
    copier._guard(lease)
    roots, _ = copier.layout(roles)
    target = copier._directory(target)
    path = control_path(local_data, app_id)
    if any(path == root or path in root.parents or root in path.parents for root in [*roots, target]):
        raise copier.ProfileCopyError('迁移记录与资料目录重叠，尚未切换。')
    if path.exists() or path.is_symlink():
        raise copier.ProfileCopyError('已有资料位置记录，不能覆盖或重复切换。')
    ready_path = target / prepare.READY
    if copier._info(ready_path).st_size > 1024 * 1024:
        raise copier.ProfileCopyError('迁移准备记录过大，尚未切换。')
    ready_bytes = ready_path.read_bytes()
    ready = json.loads(ready_bytes)
    if (not isinstance(ready, dict) or ready.get('schema') != 1
            or ready.get('state') != 'prepared-profile'
            or ready.get('activeProfileChanged') is not False
            or ready.get('activationPending') is not True
            or set(ready.get('roots', {})) != {'data', 'webview', 'offline'}):
        raise copier.ProfileCopyError('迁移副本尚未准备完成，未切换。')
    marker_path = target / copier.MARKER
    if copier._info(marker_path).st_size > copier.MAX_MARKER:
        raise copier.ProfileCopyError('迁移复制记录过大，尚未切换。')
    marker = json.loads(marker_path.read_bytes())
    if marker.get('schema') != 1 or marker.get('state') != 'runtime-ready':
        raise copier.ProfileCopyError('迁移副本尚未校验完成，未切换。')
    # A source file appearing after preparation invalidates the handoff.
    snapshots = [{'source': str(root), 'files': copier.inventory(root)} for root in roots]
    lease.validate_snapshot(snapshots)
    if marker.get('sources') != snapshots:
        raise copier.ProfileCopyError('原资料在准备副本后发生变化，不能使用旧副本。')
    pointer = {'schema': 1, 'appId': app_id, 'phase': 'pending',
               'payloadRoot': str(target), 'readySha256': hashlib.sha256(ready_bytes).hexdigest()}
    raw = json.dumps(pointer, ensure_ascii=False, separators=(',', ':')).encode()
    parent = path.parent
    parent.parent.mkdir(exist_ok=True)
    copier._directory(parent.parent)
    parent.mkdir(exist_ok=True)
    copier._directory(parent)
    temporary = parent / ('.profile-location-' + uuid.uuid4().hex)
    try:
        copier._guard(lease)
        with temporary.open('xb') as output:
            output.write(raw)
            output.flush()
            os.fsync(output.fileno())
        if path.exists() or path.is_symlink():
            raise copier.ProfileCopyError('资料位置记录被其他进程创建，未覆盖。')
        # Windows rename fails if the destination appears concurrently; never replace.
        os.rename(temporary, path)
    finally:
        if temporary.exists():
            copier._info(temporary)
            temporary.unlink()
    return {'state': 'pending-next-start', 'control': str(path),
            'payloadRoot': str(target), 'readySha256': pointer['readySha256']}


def stage_stopped_profile(roles, target, local_data, app_id, *, writers,
                          cancelled=lambda: False, progress=lambda value: None):
    """Copy, prepare and stage while the same stopped-writer lease stays held."""
    control = control_path(local_data, app_id)
    if control.exists() or control.is_symlink():
        raise copier.ProfileCopyError('已有资料位置记录，不能覆盖或重复切换。')
    with ProfileReadLease(roles, writers) as lease:
        roots, _ = copier.layout(roles)
        target_path = copier._target(target, roots)
        marker = target_path/copier.MARKER
        ready_copy = False
        if target_path.exists() and marker.exists():
            if copier._info(marker).st_size > copier.MAX_MARKER:
                raise copier.ProfileCopyError('迁移复制记录过大，未切换。')
            ready_copy = json.loads(marker.read_bytes()).get('state') == 'runtime-ready'
        if ready_copy:
            prepared = {'state': 'prepared-profile', 'resumedReadyCopy': True}
        else:
            prepared = prepare._prepare(roles, target, lease=lease,
                                        cancelled=cancelled, progress=progress)
        if cancelled():
            raise copier.ProfileCopyError('已停止迁移，原资料仍在使用。')
        pending = _stage_pending(roles, target, local_data, app_id, lease)
        return {'prepared': prepared, **pending}
