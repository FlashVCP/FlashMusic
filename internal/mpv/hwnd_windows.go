//go:build windows

package mpv

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wsPopup          = 0x80000000
	wsClipSiblings   = 0x04000000
	wsClipChildren   = 0x02000000
	wsExNoActivate   = 0x08000000
	wsExToolWindow   = 0x00000080
	csDblClks        = 0x0008
	swpNoZOrder      = 0x0004
	swpNoActivate    = 0x0010
	swpShowWindow    = 0x0040
	swpHideWindow    = 0x0080
	wmLButtonDown    = 0x0201
	wmLButtonDblClk  = 0x0203
	wmMouseWheel     = 0x020A
	wmEraseBkgnd     = 0x0014
	wmMouseActivate  = 0x0021
	maNoActivate     = 3
	blackBrush       = 4
	idcArrow         = 32512
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	gdi32                = windows.NewLazySystemDLL("gdi32.dll")
	procRegisterClassExW = user32.NewProc("RegisterClassExW")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")
	procDestroyWindow    = user32.NewProc("DestroyWindow")
	procSetWindowPos     = user32.NewProc("SetWindowPos")
	procDefWindowProcW   = user32.NewProc("DefWindowProcW")
	procLoadCursorW      = user32.NewProc("LoadCursorW")
	procGetDpiForWindow  = user32.NewProc("GetDpiForWindow")
	procClientToScreen   = user32.NewProc("ClientToScreen")
	procIsIconic         = user32.NewProc("IsIconic")
	procIsWindowVisible  = user32.NewProc("IsWindowVisible")
	procGetStockObject   = gdi32.NewProc("GetStockObject")

	classOnce sync.Once
	classErr  error
	className = windows.StringToUTF16Ptr("FlashMusicMPVChild")

	hwndHandlersMu sync.RWMutex
	hwndHandlers   = map[uintptr]VideoInputHandler{}
	wndProcCB      = syscall.NewCallback(videoWndProc)
)

// VideoInputHandler handles mouse clicks, double-clicks, and wheel scrolling on the native video child window.
type VideoInputHandler struct {
	OnClick       func()
	OnDoubleClick func()
	OnWheel       func(delta int)
}

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     windows.Handle
	hIcon         windows.Handle
	hCursor       windows.Handle
	hbrBackground windows.Handle
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       windows.Handle
}

func videoWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmEraseBkgnd:
		return 1
	case wmMouseActivate:
		return maNoActivate
	case wmLButtonDown:
		hwndHandlersMu.RLock()
		h, ok := hwndHandlers[hwnd]
		hwndHandlersMu.RUnlock()
		if ok && h.OnClick != nil {
			go h.OnClick()
		}
		return 0
	case wmLButtonDblClk:
		hwndHandlersMu.RLock()
		h, ok := hwndHandlers[hwnd]
		hwndHandlersMu.RUnlock()
		if ok && h.OnDoubleClick != nil {
			go h.OnDoubleClick()
		}
		return 0
	case wmMouseWheel:
		delta := int(int16(uint16((wParam >> 16) & 0xffff)))
		hwndHandlersMu.RLock()
		h, ok := hwndHandlers[hwnd]
		hwndHandlersMu.RUnlock()
		if ok && h.OnWheel != nil && delta != 0 {
			go h.OnWheel(delta)
		}
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}

func ensureVideoWindowClass() error {
	classOnce.Do(func() {
		var hInst windows.Handle
		_ = windows.GetModuleHandleEx(0, nil, &hInst)
		cur, _, _ := procLoadCursorW.Call(0, idcArrow)
		brush, _, _ := procGetStockObject.Call(blackBrush)
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			style:         csDblClks,
			lpfnWndProc:   wndProcCB,
			hInstance:     hInst,
			hCursor:       windows.Handle(cur),
			hbrBackground: windows.Handle(brush),
			lpszClassName: className,
		}
		atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if atom == 0 {
			classErr = fmt.Errorf("RegisterClassExW failed: %w", err)
		}
	})
	return classErr
}

// CreateVideoChildWindow creates an owned borderless WS_POPUP HWND for flicker-free D3D11 mpv rendering
// isolated from mygo's DirectComposition surface child window.
func CreateVideoChildWindow(parentHWND uintptr, handler VideoInputHandler) (uintptr, error) {
	if parentHWND == 0 {
		return 0, fmt.Errorf("parent HWND is 0")
	}
	if err := ensureVideoWindowClass(); err != nil {
		return 0, err
	}
	var hInst windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &hInst)
	hwnd, _, err := procCreateWindowExW.Call(
		wsExNoActivate|wsExToolWindow,
		uintptr(unsafe.Pointer(className)),
		0,
		wsPopup|wsClipSiblings|wsClipChildren,
		0, 0, 16, 16,
		parentHWND,
		0,
		uintptr(hInst),
		0,
	)
	if hwnd == 0 {
		return 0, fmt.Errorf("CreateWindowExW failed: %w", err)
	}
	hwndHandlersMu.Lock()
	hwndHandlers[hwnd] = handler
	hwndHandlersMu.Unlock()
	return hwnd, nil
}

type winPoint struct {
	X, Y int32
}

// ClientOrigin returns the screen coordinates of parentHWND's client area top-left corner,
// and reports whether parentHWND is currently visible and not minimized.
func ClientOrigin(parentHWND uintptr) (int, int, bool) {
	if parentHWND == 0 {
		return 0, 0, false
	}
	vis, _, _ := procIsWindowVisible.Call(parentHWND)
	iconic, _, _ := procIsIconic.Call(parentHWND)
	if vis == 0 || iconic != 0 {
		return 0, 0, false
	}
	var pt winPoint
	_, _, _ = procClientToScreen.Call(parentHWND, uintptr(unsafe.Pointer(&pt)))
	return int(pt.X), int(pt.Y), true
}

// PlaceVideoChildWindow updates the owned video HWND bounds (in screen pixels) and visibility.
func PlaceVideoChildWindow(hwnd, parentHWND uintptr, x, y, w, h int, visible bool) {
	if hwnd == 0 {
		return
	}
	ox, oy, parentOK := ClientOrigin(parentHWND)
	flags := uintptr(swpNoZOrder | swpNoActivate)
	if visible && parentOK && w > 0 && h > 0 {
		flags |= swpShowWindow
	} else {
		flags |= swpHideWindow
	}
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	_, _, _ = procSetWindowPos.Call(hwnd, 0, uintptr(ox+x), uintptr(oy+y), uintptr(w), uintptr(h), flags)
}

// DestroyVideoChildWindow destroys the child HWND and unregisters its input handler.
func DestroyVideoChildWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	hwndHandlersMu.Lock()
	delete(hwndHandlers, hwnd)
	hwndHandlersMu.Unlock()
	_, _, _ = procDestroyWindow.Call(hwnd)
}

// WindowScale returns the DPI scale factor (e.g. 1.0, 1.25, 1.5, 2.0) for the given HWND.
func WindowScale(hwnd uintptr) float32 {
	if hwnd == 0 {
		return 1
	}
	if err := procGetDpiForWindow.Find(); err == nil {
		dpi, _, _ := procGetDpiForWindow.Call(hwnd)
		if dpi > 0 {
			return float32(dpi) / 96.0
		}
	}
	return 1
}
