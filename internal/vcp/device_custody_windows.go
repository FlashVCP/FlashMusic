//go:build windows

package vcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"runtime"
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
	// Serialize creation across processes so a missing file cannot generate two
	// identities and overwrite a key already being registered by another caller.
	name, _ := windows.UTF16PtrFromString("Local\\FlashMusic.Device." + deviceHash([]byte(path)))
	mutex, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		return nil, ErrNativeDeviceUnavailable
	}
	defer windows.CloseHandle(mutex)
	// Windows mutex ownership is thread-affine; keep wait/release on one thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		state, err := windows.WaitForSingleObject(mutex, 50)
		if err != nil {
			return nil, ErrNativeDeviceUnavailable
		}
		if state == windows.WAIT_OBJECT_0 || state == windows.WAIT_ABANDONED {
			break
		}
		if state != uint32(windows.WAIT_TIMEOUT) {
			return nil, ErrNativeDeviceUnavailable
		}
	}
	defer windows.ReleaseMutex(mutex)
	return openOriginDevice(ctx, &dpapiDeviceStore{path: path})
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
func (s *dpapiDeviceStore) Save(ctx context.Context, plain []byte) error {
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
	// Set the protected current-user-only DACL AT CREATION, not chmod (which
	// controls only read-only on Windows and does not restrict inherited ACLs).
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
	if err := windows.MoveFileEx(wide, destination, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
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
