//go:build windows

package vcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type dpapiDeviceStore struct{ path string }

// OpenNativeOriginDevice uses DPAPI CURRENT_USER (no LOCAL_MACHINE flag).
// The native caller supplies its private application data path, never a renderer
// path. The keys are not hardware-backed/non-exportable. No plaintext is written.
func OpenNativeOriginDevice(ctx context.Context, path string) (*NativeOriginDevice, error) {
	if err := deviceContext(ctx); err != nil {
		return nil, err
	}
	if path == "" || !filepath.IsAbs(path) {
		return nil, ErrNativeDeviceUnavailable
	}
	path = filepath.Clean(path)
	var device *NativeOriginDevice
	err := withDevicePathMutex(ctx, path, func() error {
		var err error
		device, err = openOriginDevice(ctx, &dpapiDeviceStore{path: path})
		return err
	})
	return device, err
}

// Global across sessions; existing parent directories use volume/file identity
// plus case-folded leaf name, stable across blob replacement and directory aliases.
// Missing parents may use distinct locks: no-replace publication still converges
// on the winner. Multi-link/reparse blobs are rejected rather than split identities.
func withDevicePathMutex(ctx context.Context, path string, operation func() error) error {
	name, err := deviceMutexName(path)
	if err != nil {
		return ErrNativeDeviceUnavailable
	}
	mutexName, _ := windows.UTF16PtrFromString(name)
	mutex, createErr := windows.CreateMutex(nil, false, mutexName)
	if mutex == 0 {
		return ErrNativeDeviceUnavailable
	}
	defer windows.CloseHandle(mutex)
	if createErr != nil && !errors.Is(createErr, windows.ERROR_ALREADY_EXISTS) {
		return ErrNativeDeviceUnavailable
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		state, waitErr := windows.WaitForSingleObject(mutex, 50)
		if waitErr != nil {
			return ErrNativeDeviceUnavailable
		}
		if state == windows.WAIT_OBJECT_0 || state == windows.WAIT_ABANDONED {
			break
		}
		if state != uint32(windows.WAIT_TIMEOUT) {
			return ErrNativeDeviceUnavailable
		}
	}
	defer windows.ReleaseMutex(mutex)
	return operation()
}

func deviceMutexName(path string) (string, error) {
	canonical := filepath.Clean(path)
	// Resolve the parent directory, not the replaceable blob's file ID. This
	// remains stable across atomic replacement and resolves directory aliases.
	if dir, err := os.Open(filepath.Dir(canonical)); err == nil {
		defer dir.Close()
		var info windows.ByHandleFileInformation
		if err := windows.GetFileInformationByHandle(windows.Handle(dir.Fd()), &info); err != nil {
			return "", err
		}
		canonical = fmt.Sprintf("%08x.%08x%08x/%s", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow, filepath.Base(canonical))
	} else if !os.IsNotExist(err) {
		return "", err
	}
	canonical = strings.ToLower(filepath.Clean(canonical))
	return "Global\\FlashMusic.Device." + deviceHash([]byte(canonical)), nil
}

func (s *dpapiDeviceStore) Load(ctx context.Context) ([]byte, error) {
	if err := deviceContext(ctx); err != nil {
		return nil, err
	}
	f, err := os.Open(s.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); err != nil || info.NumberOfLinks != 1 || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return nil, ErrNativeDeviceRejected
	}
	entry, err := os.Lstat(s.path)
	if err != nil || entry.Mode()&os.ModeSymlink != 0 {
		return nil, ErrNativeDeviceRejected
	}
	raw, err := io.ReadAll(io.LimitReader(f, 64*1024+1))
	defer clear(raw)
	if err != nil || len(raw) == 0 || len(raw) > 64*1024 {
		return nil, ErrNativeDeviceRejected
	}
	plain, err := cryptDeviceDPAPI(raw, false)
	if err != nil {
		return nil, ErrNativeDeviceRejected
	}
	if err := ctx.Err(); err != nil {
		clear(plain)
		return nil, err
	}
	return plain, nil
}

func (s *dpapiDeviceStore) SaveIfAbsent(ctx context.Context, plain []byte) error {
	return s.publish(ctx, plain, false)
}

func (s *dpapiDeviceStore) Save(ctx context.Context, plain []byte) error {
	if err := deviceContext(ctx); err != nil {
		return err
	}
	return withDevicePathMutex(ctx, s.path, func() error {
		winner, err := s.Load(ctx)
		if err != nil {
			return ErrNativeDeviceUnavailable
		}
		defer clear(winner)
		prefix := len(deviceBlobMagic) + 64
		if len(winner) < prefix || len(plain) < prefix || !bytes.Equal(winner[:prefix], plain[:prefix]) {
			return ErrNativeDeviceRejected
		}
		return s.publish(ctx, plain, true)
	})
}

func (s *dpapiDeviceStore) publish(ctx context.Context, plain []byte, replace bool) error {
	if err := deviceContext(ctx); err != nil {
		return err
	}
	if len(plain) == 0 || len(plain) > 16*1024 {
		return ErrNativeDeviceRejected
	}
	protected, err := cryptDeviceDPAPI(plain, true)
	if err != nil {
		return ErrNativeDeviceUnavailable
	}
	defer clear(protected)
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return ErrNativeDeviceUnavailable
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return ErrNativeDeviceUnavailable
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return ErrNativeDeviceUnavailable
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return ErrNativeDeviceUnavailable
	}
	name := filepath.Join(dir, ".flashmusic-device-"+hex.EncodeToString(random))
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return ErrNativeDeviceUnavailable
	}
	h, err := windows.CreateFile(wide, windows.GENERIC_WRITE, 0, &sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	runtime.KeepAlive(sd)
	if err != nil {
		return ErrNativeDeviceUnavailable
	}
	file := os.NewFile(uintptr(h), name)
	defer os.Remove(name)
	if _, err := file.Write(protected); err != nil {
		file.Close()
		return ErrNativeDeviceUnavailable
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return ErrNativeDeviceUnavailable
	}
	if err := file.Close(); err != nil {
		return ErrNativeDeviceUnavailable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	destination, err := windows.UTF16PtrFromString(s.path)
	if err != nil {
		return ErrNativeDeviceUnavailable
	}
	flags := uint32(windows.MOVEFILE_WRITE_THROUGH)
	if replace {
		flags |= windows.MOVEFILE_REPLACE_EXISTING
	}
	if err := windows.MoveFileEx(wide, destination, flags); err != nil {
		if !replace && (errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_FILE_EXISTS)) {
			return os.ErrExist
		}
		return ErrNativeDeviceUnavailable
	}
	return nil
}

func cryptDeviceDPAPI(input []byte, protect bool) ([]byte, error) {
	if len(input) == 0 || len(input) > 64*1024 {
		return nil, ErrNativeDeviceRejected
	}
	in := windows.DataBlob{Size: uint32(len(input)), Data: &input[0]}
	var out windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	runtime.KeepAlive(input)
	if out.Data != nil {
		defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
		defer clear(unsafe.Slice(out.Data, out.Size))
	}
	if err != nil || out.Data == nil || out.Size == 0 || out.Size > 64*1024 {
		return nil, ErrNativeDeviceRejected
	}
	return bytes.Clone(unsafe.Slice(out.Data, out.Size)), nil
}
