//go:build windows

package mygo

import (
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	mygoShell32DLL         = syscall.NewLazyDLL("shell32.dll")
	mygoProcSHChangeNotify = mygoShell32DLL.NewProc("SHChangeNotify")
)

func notifyWindowsIconsUpdated(targetDir, exeName string) {
	const (
		shcneUpdateItem   = 0x00002000
		shcneAssocChanged = 0x08000000
		shcnfIdList       = 0x0000
		shcnfPathW        = 0x0005
		shcnfFlushNoWait  = 0x2000
	)
	if targetDir != "" && exeName != "" {
		exePath := filepath.Join(targetDir, exeName)
		if ptr, err := syscall.UTF16PtrFromString(exePath); err == nil {
			_, _, _ = mygoProcSHChangeNotify.Call(shcneUpdateItem, shcnfPathW|shcnfFlushNoWait, uintptr(unsafe.Pointer(ptr)), 0)
		}
	}
	_, _, _ = mygoProcSHChangeNotify.Call(shcneAssocChanged, shcnfIdList|shcnfFlushNoWait, 0, 0)
}
