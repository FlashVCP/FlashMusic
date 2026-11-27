//go:build windows

package identity

import (
	"bytes"
	"errors"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ProtectData encrypts byte slice using Windows DPAPI (CURRENT_USER scope).
func ProtectData(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("cannot protect empty data")
	}

	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob

	err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	runtime.KeepAlive(data)
	if out.Data != nil {
		defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	}
	if err != nil || out.Data == nil || out.Size == 0 {
		return nil, err
	}
	return bytes.Clone(unsafe.Slice(out.Data, out.Size)), nil
}

// UnprotectData decrypts byte slice using Windows DPAPI.
func UnprotectData(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("cannot unprotect empty data")
	}

	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob

	err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	runtime.KeepAlive(data)
	if out.Data != nil {
		defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	}
	if err != nil || out.Data == nil || out.Size == 0 {
		return nil, err
	}
	return bytes.Clone(unsafe.Slice(out.Data, out.Size)), nil
}
