//go:build windows

package app

import (
	"syscall"
	"unsafe"
)

var (
	tbUser32                    = syscall.NewLazyDLL("user32.dll")
	tbProcFindWindowW           = tbUser32.NewProc("FindWindowW")
	tbProcFindWindowExW         = tbUser32.NewProc("FindWindowExW")
	tbProcGetWindowRect         = tbUser32.NewProc("GetWindowRect")
	tbProcSetWindowPos          = tbUser32.NewProc("SetWindowPos")
	tbProcGetDpiForWindow       = tbUser32.NewProc("GetDpiForWindow")
	tbProcGetForegroundWindow   = tbUser32.NewProc("GetForegroundWindow")
	tbProcMonitorFromWindow     = tbUser32.NewProc("MonitorFromWindow")
	tbProcGetMonitorInfoW       = tbUser32.NewProc("GetMonitorInfoW")
)

const (
	tbSwpNoActivate = 0x0010
	tbSwpShowWindow = 0x0040
	tbSwpHideWindow = 0x0080
	tbHwndTopMost   = ^uintptr(0) // (HWND)-1
	tbMonitorDefaultToNearest = 2
)

type tbMonitorInfo struct {
	CbSize    uint32
	RcMonitor dlRect
	RcWork    dlRect
	DwFlags   uint32
}

// computeTaskbarSlotRect calculates the physical pixel rectangle directly to the
// left of the Windows system tray (TrayNotifyWnd) inside Shell_TrayWnd.
func computeTaskbarSlotRect(trayRc, notifyRc dlRect, desiredWidthPx int32) (x, y, w, h int32, ok bool) {
	trayH := trayRc.Bottom - trayRc.Top
	trayW := trayRc.Right - trayRc.Left
	if trayH <= 0 || trayW <= 0 || trayW < trayH {
		// Vertical or invalid taskbar: skip anchoring
		return 0, 0, 0, 0, false
	}
	availLeft := notifyRc.Left - trayRc.Left
	if availLeft < 180 {
		return 0, 0, 0, 0, false
	}
	w = desiredWidthPx
	if w > availLeft-12 {
		w = availLeft - 12
	}
	if w < 220 {
		w = 220
	}
	x = notifyRc.Left - w - 6
	if x < trayRc.Left+4 {
		x = trayRc.Left + 4
	}
	y = trayRc.Top
	h = trayH
	return x, y, w, h, true
}

func isForegroundFullscreenOnSameMonitor(trayHwnd uintptr) bool {
	fg, _, _ := tbProcGetForegroundWindow.Call()
	if fg == 0 || fg == trayHwnd {
		return false
	}
	monTray, _, _ := tbProcMonitorFromWindow.Call(trayHwnd, tbMonitorDefaultToNearest)
	monFg, _, _ := tbProcMonitorFromWindow.Call(fg, tbMonitorDefaultToNearest)
	if monTray == 0 || monTray != monFg {
		return false
	}
	var mi tbMonitorInfo
	mi.CbSize = uint32(unsafe.Sizeof(mi))
	if r, _, _ := tbProcGetMonitorInfoW.Call(monTray, uintptr(unsafe.Pointer(&mi))); r == 0 {
		return false
	}
	var fgRc dlRect
	if r, _, _ := tbProcGetWindowRect.Call(fg, uintptr(unsafe.Pointer(&fgRc))); r == 0 {
		return false
	}
	return fgRc.Left <= mi.RcMonitor.Left &&
		fgRc.Top <= mi.RcMonitor.Top &&
		fgRc.Right >= mi.RcMonitor.Right &&
		fgRc.Bottom >= mi.RcMonitor.Bottom
}

func computeTaskbarSlotDipRect(widthDip int) (x, y, w, h int, ok bool) {
	trayClass, _ := syscall.UTF16PtrFromString("Shell_TrayWnd")
	trayHwnd, _, _ := tbProcFindWindowW.Call(uintptr(unsafe.Pointer(trayClass)), 0)
	if trayHwnd == 0 {
		return 0, 0, 0, 0, false
	}
	notifyClass, _ := syscall.UTF16PtrFromString("TrayNotifyWnd")
	notifyHwnd, _, _ := tbProcFindWindowExW.Call(trayHwnd, 0, uintptr(unsafe.Pointer(notifyClass)), 0)
	if notifyHwnd == 0 {
		return 0, 0, 0, 0, false
	}
	var trayRc, notifyRc dlRect
	if r, _, _ := tbProcGetWindowRect.Call(trayHwnd, uintptr(unsafe.Pointer(&trayRc))); r == 0 {
		return 0, 0, 0, 0, false
	}
	if r, _, _ := tbProcGetWindowRect.Call(notifyHwnd, uintptr(unsafe.Pointer(&notifyRc))); r == 0 {
		return 0, 0, 0, 0, false
	}
	dpi := int32(96)
	if tbProcGetDpiForWindow.Find() == nil {
		if d, _, _ := tbProcGetDpiForWindow.Call(trayHwnd); d >= 96 {
			dpi = int32(d)
		}
	}
	desiredW := int32((int64(widthDip) * int64(dpi)) / 96)
	px, py, pw, ph, ok := computeTaskbarSlotRect(trayRc, notifyRc, desiredW)
	if !ok {
		return 0, 0, 0, 0, false
	}
	return int((int64(px) * 96) / int64(dpi)),
		int((int64(py) * 96) / int64(dpi)),
		int((int64(pw) * 96) / int64(dpi)),
		int((int64(ph) * 96) / int64(dpi)),
		true
}

// syncTaskbarPlayerPosition anchors the frameless taskbar mini-player directly
// to the left of the system tray without stealing input focus.
func syncTaskbarPlayerPosition(title string, widthDip int) {
	titlePtr, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	hwnd, _, _ := tbProcFindWindowW.Call(0, uintptr(unsafe.Pointer(titlePtr)))
	if hwnd == 0 {
		return
	}

	trayClass, _ := syscall.UTF16PtrFromString("Shell_TrayWnd")
	trayHwnd, _, _ := tbProcFindWindowW.Call(uintptr(unsafe.Pointer(trayClass)), 0)
	if trayHwnd == 0 {
		return
	}

	if isForegroundFullscreenOnSameMonitor(trayHwnd) {
		tbProcSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, tbSwpNoActivate|tbSwpHideWindow|0x0001|0x0002|0x0004)
		return
	}

	notifyClass, _ := syscall.UTF16PtrFromString("TrayNotifyWnd")
	notifyHwnd, _, _ := tbProcFindWindowExW.Call(trayHwnd, 0, uintptr(unsafe.Pointer(notifyClass)), 0)
	if notifyHwnd == 0 {
		return
	}

	var trayRc, notifyRc dlRect
	if r, _, _ := tbProcGetWindowRect.Call(trayHwnd, uintptr(unsafe.Pointer(&trayRc))); r == 0 {
		return
	}
	if r, _, _ := tbProcGetWindowRect.Call(notifyHwnd, uintptr(unsafe.Pointer(&notifyRc))); r == 0 {
		return
	}

	dpi := uintptr(96)
	if tbProcGetDpiForWindow.Find() == nil {
		if d, _, _ := tbProcGetDpiForWindow.Call(trayHwnd); d >= 96 {
			dpi = d
		}
	}
	desiredW := int32((int64(widthDip) * int64(dpi)) / 96)
	x, y, w, h, ok := computeTaskbarSlotRect(trayRc, notifyRc, desiredW)
	if !ok {
		return
	}

	tbProcSetWindowPos.Call(
		hwnd,
		tbHwndTopMost,
		uintptr(x),
		uintptr(y),
		uintptr(w),
		uintptr(h),
		tbSwpNoActivate|tbSwpShowWindow,
	)
}
