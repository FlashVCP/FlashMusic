//go:build !windows

package vcp

import "os/exec"

func hideConsoleWindow(cmd *exec.Cmd) {
	// No-op on non-Windows platforms
}
