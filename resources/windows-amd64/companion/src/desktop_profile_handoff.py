"""Detached Windows handoff for a complete desktop profile migration.

The Tauri process starts this worker and waits for READY before it exits. READY
means the worker owns the named startup mutex and real handles for the app and
its descendants. The worker never terminates a writer, copies only after all
captured writers exit, and retains the original profile on every outcome.
"""
import ctypes
from ctypes import wintypes
import json
import os
from pathlib import Path
import stat
import subprocess
import sys
import time

# The packaged interpreter is intentionally invoked with -I; add only this
# verified bundled script directory for its sibling migration modules.
sys.path.insert(0, str(Path(__file__).resolve().parent))

import desktop_offline_location as offline
import desktop_profile_copy as copier
import desktop_profile_pointer as pointer
from desktop_profile_lease import WriterHandle

MAX_SPEC = 32 * 1024
MAX_WAIT_SECONDS = 45
TH32CS_SNAPPROCESS = 2
WAIT_OBJECT_0 = 0
WAIT_ABANDONED = 128
INVALID_HANDLE = ctypes.c_void_p(-1).value


class ProcessEntry(ctypes.Structure):
    _fields_ = [('dwSize', wintypes.DWORD), ('cntUsage', wintypes.DWORD),
                ('th32ProcessID', wintypes.DWORD), ('th32DefaultHeapID', ctypes.c_size_t),
                ('th32ModuleID', wintypes.DWORD), ('cntThreads', wintypes.DWORD),
                ('th32ParentProcessID', wintypes.DWORD), ('pcPriClassBase', wintypes.LONG),
                ('dwFlags', wintypes.DWORD), ('szExeFile', wintypes.WCHAR * 260)]


def kernel():
    if os.name != 'nt': raise copier.ProfileCopyError('完整资料迁移目前仅支持 Windows。')
    k = ctypes.WinDLL('kernel32', use_last_error=True)
    k.CreateMutexW.argtypes = [ctypes.c_void_p, wintypes.BOOL, wintypes.LPCWSTR]
    k.CreateMutexW.restype = wintypes.HANDLE
    k.WaitForSingleObject.argtypes = [wintypes.HANDLE, wintypes.DWORD]
    k.WaitForSingleObject.restype = wintypes.DWORD
    k.ReleaseMutex.argtypes = [wintypes.HANDLE]
    k.ReleaseMutex.restype = wintypes.BOOL
    k.CloseHandle.argtypes = [wintypes.HANDLE]
    k.CloseHandle.restype = wintypes.BOOL
    k.CreateToolhelp32Snapshot.argtypes = [wintypes.DWORD, wintypes.DWORD]
    k.CreateToolhelp32Snapshot.restype = wintypes.HANDLE
    k.Process32FirstW.argtypes = [wintypes.HANDLE, ctypes.POINTER(ProcessEntry)]
    k.Process32FirstW.restype = wintypes.BOOL
    k.Process32NextW.argtypes = [wintypes.HANDLE, ctypes.POINTER(ProcessEntry)]
    k.Process32NextW.restype = wintypes.BOOL
    return k


class MigrationMutex:
    def __init__(self, app_id):
        pointer.control_path(Path(os.environ['LOCALAPPDATA']), app_id)
        self.kernel = kernel()
        self.handle = self.kernel.CreateMutexW(None, False, 'Local\\HongguoProfileMigration-' + app_id)
        if not self.handle: raise copier.ProfileCopyError('无法检查资料迁移锁，尚未迁移。')
        self.owned = False
    def __enter__(self):
        result = self.kernel.WaitForSingleObject(self.handle, 0)
        if result not in (WAIT_OBJECT_0, WAIT_ABANDONED):
            self.close()
            raise copier.ProfileCopyError('另一项资料迁移或启动检查正在进行。')
        self.owned = True
        return self
    def close(self):
        if self.handle:
            if self.owned: self.kernel.ReleaseMutex(self.handle)
            self.kernel.CloseHandle(self.handle)
            self.handle = None
            self.owned = False
    def __exit__(self, *_): self.close()


def process_tree(root_pid):
    k = kernel()
    snapshot = k.CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0)
    if not snapshot or snapshot == INVALID_HANDLE:
        raise copier.ProfileCopyError('无法核对应用进程树，尚未迁移。')
    parents = {}
    try:
        row = ProcessEntry(); row.dwSize = ctypes.sizeof(row)
        found = k.Process32FirstW(snapshot, ctypes.byref(row))
        while found:
            parents[int(row.th32ProcessID)] = int(row.th32ParentProcessID)
            row.dwSize = ctypes.sizeof(row)
            found = k.Process32NextW(snapshot, ctypes.byref(row))
    finally:
        k.CloseHandle(snapshot)
    if root_pid not in parents: raise copier.ProfileCopyError('应用进程已退出，未取得停写证明。')
    result = {root_pid}
    while True:
        added = {pid for pid, parent in parents.items() if parent in result}
        if added <= result: break
        result.update(added)
    return result


def capture_writers(app_pid, backend_pid=None):
    if type(app_pid) is not int or app_pid <= 0 or app_pid == os.getpid():
        raise copier.ProfileCopyError('应用进程身份无效。')
    handles = []
    try:
        handles.append(WriterHandle(app_pid))
        if handles[0].exited(): raise copier.ProfileCopyError('应用已退出，未取得停写证明。')
        pids = process_tree(app_pid)
        # Take a second snapshot while the app is still alive to catch newly
        # spawned WebView/backend children before acknowledging shutdown.
        pids.update(process_tree(app_pid))
        # The detached handoff worker is itself a child of the app. It must
        # outlive the app to perform the copy, so it is never a writer to wait
        # for. Exclude its own descendants as well.
        pids.difference_update(process_tree(os.getpid()))
        if backend_pid is not None and backend_pid not in pids:
            raise copier.ProfileCopyError('内置播放服务不属于当前应用，尚未迁移。')
        for pid in sorted(pids - {app_pid}):
            try: handles.append(WriterHandle(pid))
            except copier.ProfileCopyError:
                if pid in process_tree(app_pid): raise
                # Child naturally exited between snapshot and OpenProcess.
        return handles
    except BaseException:
        for handle in reversed(handles): handle.close()
        raise


def wait_for_exit(handles, timeout=MAX_WAIT_SECONDS):
    deadline = time.monotonic() + timeout
    while True:
        if all(handle.exited() for handle in handles): return
        if time.monotonic() >= deadline:
            raise copier.ProfileCopyError('应用或网页进程未正常退出，迁移尚未开始。')
        time.sleep(0.1)


def validate_spec(spec):
    required = {'schema', 'appId', 'appPid', 'backendPid', 'data', 'webview',
                'target', 'localData', 'exe'}
    if not isinstance(spec, dict) or set(spec) != required or spec['schema'] != 1:
        raise copier.ProfileCopyError('迁移请求格式无效。')
    if type(spec['appPid']) is not int or spec['backendPid'] is not None and type(spec['backendPid']) is not int:
        raise copier.ProfileCopyError('迁移进程身份无效。')
    data = copier._directory(spec['data'])
    webview = copier._directory(spec['webview'])
    local = copier._directory(spec['localData'])
    exe = Path(spec['exe'])
    copier._directory(exe.parent)
    executable = exe.lstat()
    if (not stat.S_ISREG(executable.st_mode) or stat.S_ISLNK(executable.st_mode)
            or getattr(executable, 'st_file_attributes', 0) & 0x400):
        raise copier.ProfileCopyError('应用程序位置不可用，尚未迁移。')
    active_offline = offline.resolve(data)
    target = copier._target(spec['target'], [data, webview, active_offline])
    if target.exists():
        marker = target/copier.MARKER
        if not marker.exists() or copier._info(marker).st_size > copier.MAX_MARKER:
            raise copier.ProfileCopyError('目标目录已存在且不是本次可继续的副本。')
        value = json.loads(marker.read_bytes())
        if not isinstance(value, dict) or value.get('state') not in ('copying','verified-copy','runtime-ready'):
            raise copier.ProfileCopyError('目标目录已有其他内容，不能覆盖。')
    control = pointer.control_path(local, spec['appId'])
    if any(control == root or control in root.parents or root in control.parents
           for root in (data,webview,active_offline,target)):
        raise copier.ProfileCopyError('迁移记录与资料目录重叠，尚未迁移。')
    if control.exists() or control.is_symlink():
        raise copier.ProfileCopyError('已有资料位置记录，不能重复迁移。')
    return {'data': data, 'webview': webview, 'local': local, 'target': target,
            'control': control, 'exe': exe}


class StatusWriter:
    def __init__(self, control):
        self.path = control.parent/'migration-status-v1.json'
        self.copied = 0
        self.last_progress = 0.0
        control.parent.parent.mkdir(exist_ok=True)
        copier._directory(control.parent.parent)
        control.parent.mkdir(exist_ok=True)
        copier._directory(control.parent)
    def write(self, state, message, copied=0):
        if state not in ('waiting','copying','pending-next-start','failed'):
            raise copier.ProfileCopyError('迁移状态无效。')
        self.copied = max(self.copied, copied)
        offline.write(self.path, {'schema':1,'state':state,'message':message,'copiedBytes':self.copied})
    def progress(self, value):
        copied = value.get('copiedBytes',0)
        now = time.monotonic()
        if type(copied) is int and copied >= 0 and now-self.last_progress >= 0.5:
            self.write('copying','正在复制并核对完整资料。',copied)
            self.last_progress = now


def migrate(spec, ready, progress=lambda value: None):
    paths = validate_spec(spec)
    with MigrationMutex(spec['appId']):
        writers = capture_writers(spec['appPid'], spec['backendPid'])
        try:
            ready()
            wait_for_exit(writers)
            data = paths['data']
            roles = {'data': data, 'webview': paths['webview'], 'offline': offline.resolve(data)}
            # WebView2 can release an owned file handle just after its process
            # signals exit. Retry only this local lease acquisition condition;
            # never repeat a partial copy, an uncertain pointer commit, or an
            # unrelated failure.
            settle_deadline = time.monotonic() + 8
            while True:
                try:
                    return pointer.stage_stopped_profile(roles, paths['target'], paths['local'],
                        spec['appId'], writers=writers, progress=progress)
                except copier.ProfileCopyError as error:
                    if '资料仍被写入或占用' not in str(error) or time.monotonic() >= settle_deadline:
                        raise
                    time.sleep(0.25)
        finally:
            for writer in reversed(writers): writer.close()


def failure_code(error):
    # Only protocol codes cross the pipe. Never echo paths or raw exceptions.
    messages = {
        '目标目录已存在且不是本次可继续的副本。': 'target-exists',
        '目标目录已有其他内容，不能覆盖。': 'target-exists',
        '已有资料位置记录，不能重复迁移。': 'location-exists',
        '资料包含链接或非普通文件，未切换数据目录。': 'unsupported-links',
        '目录包含链接或非普通文件，尚未切换保存位置。': 'unsupported-links',
    }
    if isinstance(error, (copier.ProfileCopyError, offline.LocationError)):
        if str(error) in messages: return messages[str(error)]
        if '相互包含' in str(error): return 'target-overlap'
    if isinstance(error, FileNotFoundError): return 'path-missing'
    if isinstance(error, PermissionError): return 'permission-denied'
    return 'preflight-failed'


def reject_handoff(error):
    sys.stdout.write('ERROR ' + failure_code(error) + '\n')
    sys.stdout.flush()


def main():
    raw = sys.stdin.buffer.readline(MAX_SPEC + 1)
    if len(raw) > MAX_SPEC or not raw.endswith(b'\n'):
        sys.stdout.write('ERROR\n'); sys.stdout.flush(); return 2
    try:
        spec = json.loads(raw)
        paths = validate_spec(spec)
        status = StatusWriter(paths['control'])
    except Exception as error:
        reject_handoff(error); return 2
    acknowledged = False
    def ready():
        nonlocal acknowledged
        status.write('waiting','正在等待应用和网页进程正常退出。')
        sys.stdout.write('READY\n'); sys.stdout.flush()
        acknowledged = True
    try:
        migrate(spec, ready, progress=status.progress)
        result = 'pending-next-start'
        status.write(result,'资料已复制，等待新版本启动校验。')
    except Exception as error:
        result = 'not-migrated'
        reason = ('资料文件仍被占用' if '占用' in str(error) else
                  '目标目录或副本校验未通过' if '目标' in str(error) or '副本' in str(error) else
                  '应用进程未正常退出' if '进程' in str(error) or '运行' in str(error) else
                  '本地资料校验未通过')
        try: status.write('failed',f'迁移未完成（{reason}），原资料已保留。')
        except Exception: pass
        if not acknowledged:
            reject_handoff(error)
    if acknowledged:
        # Never relaunch until the named mutex has been released. If the app
        # failed to exit, a second launch only focuses the still-running app.
        try:
            subprocess.Popen([str(paths['exe'])], cwd=str(paths['exe'].parent),
                             creationflags=subprocess.CREATE_NO_WINDOW,
                             stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        except OSError:
            return 3
    return 0 if result == 'pending-next-start' else 1


if __name__ == '__main__': sys.exit(main())
