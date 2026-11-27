//go:build !windows

package identity

import (
	"errors"
)

// ProtectData returns error on non-Windows platforms.
func ProtectData(data []byte) ([]byte, error) {
	return nil, errors.New("DPAPI is only supported on Windows")
}

// UnprotectData returns error on non-Windows platforms.
func UnprotectData(data []byte) ([]byte, error) {
	return nil, errors.New("DPAPI is only supported on Windows")
}
