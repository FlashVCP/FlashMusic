//go:build windows

package app

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
)

var (
	shell32DLL         = syscall.NewLazyDLL("shell32.dll")
	procSHChangeNotify = shell32DLL.NewProc("SHChangeNotify")
)

const (
	shcneUpdateItem   = 0x00002000
	shcneAssocChanged = 0x08000000
	shcnfIdList       = 0x0000
	shcnfPathW        = 0x0005
	shcnfFlushNoWait  = 0x2000
)

func shChangeNotifyPath(eventID uintptr, path string) {
	if path == "" {
		return
	}
	if ptr, err := syscall.UTF16PtrFromString(path); err == nil {
		_, _, _ = procSHChangeNotify.Call(eventID, shcnfPathW|shcnfFlushNoWait, uintptr(unsafe.Pointer(ptr)), 0)
	}
}

func shChangeNotifyAssoc() {
	_, _, _ = procSHChangeNotify.Call(shcneAssocChanged, shcnfIdList|shcnfFlushNoWait, 0, 0)
}

func currentIconMarker() string {
	h := sha256.New()
	_, _ = h.Write(brandIconPNG)
	_, _ = h.Write(trayColor)
	return fmt.Sprintf("%s|%s", strings.TrimSpace(mygo.App.Version()), hex.EncodeToString(h.Sum(nil))[:16])
}

func refreshShortcutIcons(exePath string) {
	var dirs []string
	if appData := os.Getenv("APPDATA"); appData != "" {
		dirs = append(dirs, filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs"))
	}
	if userProfile := os.Getenv("USERPROFILE"); userProfile != "" {
		dirs = append(dirs, filepath.Join(userProfile, "Desktop"))
	}

	for _, dir := range dirs {
		for _, name := range []string{"FlashMusic 闪音.lnk", "闪播影音.lnk", "闪影.lnk"} {
			path := filepath.Join(dir, name)
			if _, err := os.Stat(path); err == nil {
				shChangeNotifyPath(shcneUpdateItem, path)
			}
		}
	}
	if exePath != "" {
		shChangeNotifyPath(shcneUpdateItem, exePath)
	}
}

// refreshAppIconsAfterUpgrade refreshes Windows shell icon caches, Start Menu/Desktop shortcuts,
// window/taskbar icon, and system tray icon whenever a new build/icon signature runs for the first time.
func (a *app) refreshAppIconsAfterUpgrade() {
	if a.win == nil {
		return
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return
	}
	markerPath := filepath.Join(cfgDir, "FlashMusic", ".icon_version")
	want := currentIconMarker()
	prevBytes, _ := os.ReadFile(markerPath)
	prev := strings.TrimSpace(string(prevBytes))

	if prev == want {
		return
	}

	exePath, _ := os.Executable()
	refreshShortcutIcons(exePath)
	shChangeNotifyAssoc()

	a.post(func() {
		if a.win != nil && len(brandIconPNG) > 0 {
			_ = a.win.SetIcon(brandIconPNG)
		}
		if a.tray != nil && len(trayColor) > 0 {
			_ = a.tray.SetIcon(trayColor, false)
			a.tray.SetToolTip("FlashMusic 闪音")
		}
	})

	_ = os.MkdirAll(filepath.Dir(markerPath), 0o755)
	_ = os.WriteFile(markerPath, []byte(want), 0o644)
}
