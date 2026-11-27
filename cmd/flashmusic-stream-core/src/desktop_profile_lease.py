"""Windows read leases for stopped profile writers. Does not stop any process.

Capture writer handles while the owning coordinator knows their identity, then
close the app/backend/WebView normally. Keeping those handles prevents PID reuse
from turning an unrelated process into proof of shutdown. File handles deny
write/delete sharing for the entire copy/prepare transaction.
"""
import ctypes
from ctypes import wintypes
import os
from pathlib import Path
from desktop_profile_copy import ProfileCopyError, layout, inventory, _info


def _kernel():
    if os.name != 'nt':raise ProfileCopyError('完整资料迁移目前仅支持 Windows。')
    k=ctypes.WinDLL('kernel32',use_last_error=True)
    k.OpenProcess.argtypes=[wintypes.DWORD,wintypes.BOOL,wintypes.DWORD];k.OpenProcess.restype=wintypes.HANDLE
    k.WaitForSingleObject.argtypes=[wintypes.HANDLE,wintypes.DWORD];k.WaitForSingleObject.restype=wintypes.DWORD
    k.CloseHandle.argtypes=[wintypes.HANDLE];k.CloseHandle.restype=wintypes.BOOL
    k.CreateFileW.argtypes=[wintypes.LPCWSTR,wintypes.DWORD,wintypes.DWORD,ctypes.c_void_p,wintypes.DWORD,wintypes.DWORD,wintypes.HANDLE]
    k.CreateFileW.restype=wintypes.HANDLE
    return k


class WriterHandle:
    def __init__(self,pid):
        if type(pid) is not int or pid<=0 or pid==os.getpid():raise ProfileCopyError('迁移进程身份无效。')
        self.kernel=_kernel();self.handle=self.kernel.OpenProcess(0x00100000,False,pid) # SYNCHRONIZE only
        if not self.handle:raise ProfileCopyError('无法绑定写入进程，尚未开始复制。')
    def exited(self):
        return bool(self.handle) and self.kernel.WaitForSingleObject(self.handle,0)==0
    def close(self):
        if self.handle:self.kernel.CloseHandle(self.handle);self.handle=None
    def __enter__(self):return self
    def __exit__(self,*args):self.close()


class ProfileReadLease:
    def __init__(self,roles,writers):
        if not writers or not all(isinstance(w,WriterHandle) for w in writers):
            raise ProfileCopyError('缺少应用写入进程的退出证明。')
        self.roles=roles;self.writers=list(writers);self.handles=[];self.active=False;self.snapshots=[];self.kernel=_kernel()
    def __enter__(self):
        if self.active or self.handles:raise ProfileCopyError('迁移租约不能重复进入。')
        if not all(w.exited() for w in self.writers):raise ProfileCopyError('应用或浏览器仍在运行，请先正常退出。')
        roots,_=layout(self.roles)
        self.snapshots=[{'source':str(root),'files':inventory(root)} for root in roots]
        try:
            for root,snapshot in zip(roots,self.snapshots):
                for row in snapshot['files']:
                    if row['directory']:continue
                    path=root/row['name'];_info(path)
                    handle=self.kernel.CreateFileW(str(path),0x80000000,1,None,3,0x00200000,None)
                    # GENERIC_READ, FILE_SHARE_READ, OPEN_EXISTING, OPEN_REPARSE_POINT.
                    if not handle or handle==ctypes.c_void_p(-1).value:
                        raise ProfileCopyError('资料仍被写入或占用，尚未复制；请完全退出相关窗口。')
                    self.handles.append(handle);_info(path)
            if any(inventory(root)!=snap['files'] for root,snap in zip(roots,self.snapshots)):
                raise ProfileCopyError('获取停写租约期间资料变化，尚未复制。')
            self.active=True
            if not self():raise ProfileCopyError('停写租约无效。')
            return self
        except BaseException:
            self.close();raise
    def validate_snapshot(self,snapshots):
        if not self() or snapshots!=self.snapshots:raise ProfileCopyError('复制范围与停写租约不一致。')
    def __call__(self):return self.active and all(w.exited() for w in self.writers)
    def close(self):
        self.active=False
        for handle in reversed(self.handles):self.kernel.CloseHandle(handle)
        self.handles.clear()
    def __exit__(self,*args):self.close()
