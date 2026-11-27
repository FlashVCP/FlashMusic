"""Prepare a stopped profile copy for startup; never changes active user roots."""
import json
import hashlib
from pathlib import Path
import desktop_profile_copy as copier
import desktop_offline_location as offline
from desktop_profile_lease import ProfileReadLease

READY = '.hongguo-profile-ready-v1.json'


def prepare_stopped_profile(roles,target,*,writers,cancelled=lambda:False,progress=lambda value:None):
    """Production entry: real stopped-process handles and read-sharing leases.

    All writer handles must be captured by the lifecycle coordinator before it
    requests shutdown. This function neither terminates writers nor launches a
    replacement. The coordinator must still atomically select the ready roots.
    """
    with ProfileReadLease(roles,writers) as lease:
        return _prepare(roles,target,lease=lease,cancelled=cancelled,progress=progress)


def _prepare(roles,target,*,lease,cancelled=lambda:False,progress=lambda value:None):
    copier._guard(lease)
    data=copier._directory(roles['data'])
    actual_offline=offline.resolve(data)
    if 'offline' not in roles or copier._directory(roles['offline'])!=actual_offline.resolve():
        raise copier.ProfileCopyError('离线片库与当前资料不匹配，尚未迁移。')
    # The offline mover retains its intent even after its pointer committed.
    # Distinguish that completed receipt from an actually interrupted copy.
    completed_intent=False
    if (data/offline.INTENT).exists():
        intent=offline.read(data/offline.INTENT)
        completed_intent=(set(intent)=={'schema','profile','source','target'}
            and intent.get('profile')==offline.profile_key(data)
            and intent.get('target')==str(actual_offline.resolve())
            and intent.get('source')!=intent.get('target')
            and (data/offline.CONFIG).exists())
        if not completed_intent:
            raise copier.ProfileCopyError('离线片库仍有未完成迁移，请先处理。')
    result=copier.copy_profile(roles,target,quiescence_lease=lease,cancelled=cancelled,progress=progress)
    target=copier._directory(target);marker=json.loads((target/copier.MARKER).read_bytes())
    new_data=Path(result['roots']['data']);new_offline=Path(result['roots']['offline'])
    changes={}
    if completed_intent:changes[new_data/offline.INTENT]=None
    if new_offline!=new_data/'offline-library':
        profile=offline.profile_key(new_data)
        changes[new_offline/offline.OWNER]={'schema':1,'profile':profile,'target':str(new_offline)}
        changes[new_data/offline.CONFIG]={'schema':1,'profile':profile,'directory':str(new_offline),'previousDirectory':''}
    originals={}
    for path in changes:
        if target not in path.parents:raise copier.ProfileCopyError('副本路径超出目标范围。')
        copier._directory(path.parent)
        if path.exists():
            if copier._info(path).st_size>offline.LIMIT:raise copier.ProfileCopyError('片库位置记录过大。')
            originals[path]=path.read_bytes()
        else:originals[path]=None
    copier._guard(lease)
    if cancelled():raise copier.ProfileCopyError('已停止迁移，仍使用原资料。')
    copier._write_marker(target,{**marker,'state':'preparing-runtime'})
    try:
        for path,value in changes.items():
            copier._guard(lease)
            if cancelled():raise copier.ProfileCopyError('已停止迁移，仍使用原资料。')
            if value is None:
                copier._info(path);path.unlink()
            else:offline.write(path,value)
        if offline.resolve(new_data).resolve()!=new_offline:
            raise copier.ProfileCopyError('迁移副本未能重新识别离线片库。')
        # The original profile and offline ownership must still resolve unchanged.
        if offline.resolve(data).resolve()!=actual_offline.resolve():
            raise copier.ProfileCopyError('原离线片库在准备期间发生变化。')
        copier._guard(lease)
        if cancelled():raise copier.ProfileCopyError('已停止迁移，仍使用原资料。')
        expected={row['name']:row['sha256'] for row in result['verifiedFiles']}
        for path,value in changes.items():
            name=path.relative_to(target).as_posix()
            if value is None:expected.pop(name,None)
            else:expected[name]=hashlib.sha256(json.dumps(value,ensure_ascii=False,separators=(',',':')).encode()).hexdigest()
        current=[row for row in copier.inventory(target) if not row['directory'] and row['name']!=copier.MARKER]
        if {row['name'] for row in current}!=set(expected):
            raise copier.ProfileCopyError('准备期间副本文件列表变化，未切换目录。')
        content_digest=hashlib.sha256()
        for name,expected_hash in sorted(expected.items()):
            if copier._digest(target/name,lease,cancelled)!=expected_hash:
                raise copier.ProfileCopyError('准备期间副本内容变化，未切换目录。')
            content_digest.update(f'{name}\0{expected_hash}\n'.encode())
        roots,_=copier.layout(roles)
        lease.validate_snapshot([{'source':str(root),'files':copier.inventory(root)} for root in roots])
        summary={key:value for key,value in result.items() if key!='verifiedFiles'}
        ready={**summary,'state':'prepared-profile','activeProfileChanged':False,'contentDigest':content_digest.hexdigest(),
               'offlineRebound':bool(changes),'activationPending':True}
        offline.write(target/READY,{'schema':1,**ready})
        copier._write_marker(target,{**marker,'state':'runtime-ready'})
        return ready
    except BaseException:
        restored=True
        # Exact small configuration preimages only; never walk/delete user data.
        for path,raw in originals.items():
            try:
                if raw is None:
                    if path.exists():copier._info(path);path.unlink()
                else:
                    import os,uuid
                    temporary=path.with_name('.profile-restore-'+uuid.uuid4().hex)
                    with temporary.open('xb') as output:output.write(raw);output.flush();os.fsync(output.fileno())
                    copier._info(path);os.replace(temporary,path)
            except Exception:restored=False
        ready_path=target/READY
        if ready_path.exists():
            try:copier._info(ready_path);ready_path.unlink()
            except Exception:restored=False
        copier._write_marker(target,{**marker,'state':'copying' if restored else 'runtime-prepare-failed'})
        raise
