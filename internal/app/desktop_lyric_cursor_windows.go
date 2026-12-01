//go:build windows

package app

import (
	"syscall"
	"unsafe"
)

var (
	dlUser32            = syscall.NewLazyDLL("user32.dll")
	dlProcGetCursorPos  = dlUser32.NewProc("GetCursorPos")
	dlProcGetWindowRect = dlUser32.NewProc("GetWindowRect")
	dlProcFindWindowW   = dlUser32.NewProc("FindWindowW")
)

type dlPoint struct {
	X, Y int32
}

type dlRect struct {
	Left, Top, Right, Bottom int32
}

// cursorOverDesktopLyric reports whether the OS cursor is currently inside
// the desktop lyric window's top control strip (or full bounds) using native
// physical screen coordinates so DPI scaling never causes drift.
func cursorOverDesktopLyric(title string) bool {
	titlePtr, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return false
	}
	hwnd, _, _ := dlProcFindWindowW.Call(0, uintptr(unsafe.Pointer(titlePtr)))
	if hwnd == 0 {
		return false
	}
	var rc dlRect
	if r, _, _ := dlProcGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
		return false
	}
	var pt dlPoint
	if r, _, _ := dlProcGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
		return false
	}
	return pt.X >= rc.Left && pt.X < rc.Right && pt.Y >= rc.Top && pt.Y < rc.Bottom
}
