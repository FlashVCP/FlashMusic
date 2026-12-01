//go:build !windows

package app

func cursorOverDesktopLyric(title string) bool {
	return false
}
