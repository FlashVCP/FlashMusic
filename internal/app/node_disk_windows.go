//go:build windows

package app

import (
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	kernel32DLL           = syscall.NewLazyDLL("kernel32.dll")
	procGetDiskFreeSpaceW = kernel32DLL.NewProc("GetDiskFreeSpaceExW")
)

func availableDiskBytes(dir string) uint64 {
	if dir == "" {
		dir = "."
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	ptr, err := syscall.UTF16PtrFromString(abs)
	if err != nil {
		return 0
	}
	var freeBytesAvailable uint64
	r1, _, _ := procGetDiskFreeSpaceW.Call(
		uintptr(unsafe.Pointer(ptr)),
		uintptr(unsafe.Pointer(&freeBytesAvailable)),
		0,
		0,
	)
	if r1 == 0 {
		return 0
	}
	return freeBytesAvailable
}
