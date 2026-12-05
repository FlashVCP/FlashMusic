//go:build !windows

package app

func computeTaskbarSlotDipRect(widthDip int) (x, y, w, h int, ok bool) {
	return 0, 0, 0, 0, false
}

func syncTaskbarPlayerPosition(title string, widthDip int) {}
