//go:build windows

package vcp

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Opening while an existing native mutex is owned must wait, then return the same identity.
func TestNativeDPAPIOverlappingOpenWaits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "device.blob")
	first, err := OpenNativeOriginDevice(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	want, err := first.PublicKeys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	mutexName, err := deviceMutexName(path)
	if err != nil {
		t.Fatal(err)
	}
	name, _ := windows.UTF16PtrFromString(mutexName)
	h, err := windows.CreateMutex(nil, true, name)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	released := false
	defer func() {
		if !released {
			windows.ReleaseMutex(h)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	type result struct {
		d   *NativeOriginDevice
		err error
	}
	done := make(chan result, 1)
	go func() { d, err := OpenNativeOriginDevice(ctx, path); done <- result{d, err} }()
	select {
	case got := <-done:
		if got.d != nil {
			got.d.Close()
		}
		t.Fatalf("open did not wait for owned mutex: %v", got.err)
	case <-time.After(100 * time.Millisecond):
	}
	if err := windows.ReleaseMutex(h); err != nil {
		t.Fatal(err)
	}
	released = true
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatal(got.err)
		}
		defer got.d.Close()
		actual, err := got.d.PublicKeys(ctx)
		if err != nil || actual != want {
			t.Fatal("overlap changed identity")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

type coordinatedInitialStore struct {
	*dpapiDeviceStore
	ready   chan<- struct{}
	proceed <-chan struct{}
	initial bool
}

func (s *coordinatedInitialStore) Load(ctx context.Context) ([]byte, error) {
	raw, err := s.dpapiDeviceStore.Load(ctx)
	if !s.initial && os.IsNotExist(err) {
		s.initial = true
		s.ready <- struct{}{}
		select {
		case <-s.proceed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return raw, err
}

// Concurrent path aliases that both observed absence must reload the atomic publication winner, never overwrite its keys.
func TestNativeDPAPIAliasCreationAndStaleIdentity(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "DeviceIdentity.blob")
	alias := filepath.Join(dir, "deviceidentity.BLOB")
	ready := make(chan struct{}, 2)
	proceed := make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	type result struct {
		d   *NativeOriginDevice
		err error
	}
	done := make(chan result, 2)
	for _, p := range []string{path, alias} {
		go func(p string) {
			s := &coordinatedInitialStore{dpapiDeviceStore: &dpapiDeviceStore{path: p}, ready: ready, proceed: proceed}
			d, err := openOriginDevice(ctx, s)
			done <- result{d, err}
		}(p)
	}
	for range 2 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	close(proceed)
	var want DevicePublicKeys
	for range 2 {
		select {
		case got := <-done:
			if got.err != nil {
				t.Fatal(got.err)
			}
			pub, err := got.d.PublicKeys(ctx)
			got.d.Close()
			if err != nil {
				t.Fatal(err)
			}
			if want == (DevicePublicKeys{}) {
				want = pub
			} else if want != pub {
				t.Fatal("alias creators returned different identities")
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	store := &dpapiDeviceStore{path: path}
	raw, err := store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	foreign := bytes.Clone(raw)
	defer clear(foreign)
	foreign[len(deviceBlobMagic)] ^= 1
	if err := store.Save(ctx, foreign); err == nil {
		t.Fatal("stale full blob overwrote winning key identity")
	}
	after, err := store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(after)
	if !bytes.Equal(raw, after) {
		t.Fatal("foreign update changed protected winner")
	}
}

// Global coordination must use parent identity and casefolded leaf, not session or path spelling; multi-link blobs fail closed.
func TestNativeDPAPIGlobalAliasCoordination(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Identity.blob")
	alias := filepath.Join(filepath.Dir(path), "identity.BLOB")
	first, err := deviceMutexName(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := deviceMutexName(alias)
	if err != nil {
		t.Fatal(err)
	}
	if first != second || !strings.HasPrefix(first, "Global\\") {
		t.Fatal("aliases or sessions have different coordination identity")
	}
	d, err := OpenNativeOriginDevice(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	link := filepath.Join(filepath.Dir(path), "hardlink.blob")
	if err := os.Link(path, link); err != nil {
		t.Fatal(err)
	}
	if d, err := OpenNativeOriginDevice(context.Background(), link); err == nil {
		d.Close()
		t.Fatal("multi-link identity could diverge on replacement")
	}
}

// DPAPI must round-trip actual native keys, reject tampering and leave only a user-private protected blob.
func TestNativeDPAPICustodyRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "device.blob")
	d, err := OpenNativeOriginDevice(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := d.PublicKeys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	m, err := d.load(context.Background())
	d.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	secret := bytes.Clone(m.raw[len(deviceBlobMagic) : len(deviceBlobMagic)+64])
	m.clear()
	defer clear(secret)
	d.Close()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, secret) || bytes.HasPrefix(raw, []byte(deviceBlobMagic)) {
		t.Fatal("plaintext private material persisted")
	}
	// The file must have a protected (non-inheriting) DACL owned only by the current user.
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sddl := sd.String()
	wantSD, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	if sddl != wantSD.String() {
		t.Fatalf("not user-private DACL: %s", sddl)
	}
	again, err := OpenNativeOriginDevice(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	actual, err := again.PublicKeys(context.Background())
	if err != nil || actual != pub {
		t.Fatal("protected identity changed")
	}
	// Receipt update must preserve DPAPI and private ACLs across atomic replacement.
	store := &dpapiDeviceStore{path: path}
	plain, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	if err := store.Save(context.Background(), plain); err != nil {
		t.Fatal(err)
	}
	after, err := store.Load(context.Background())
	if err != nil || !bytes.Equal(plain, after) {
		t.Fatal("atomic replacement lost identity")
	}
	clear(after)
	sd, err = windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil || !strings.Contains(sd.String(), "D:P") {
		t.Fatal("replacement lost protected ACL")
	}
	raw[len(raw)/2] ^= 1
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if opened, err := OpenNativeOriginDevice(context.Background(), path); err == nil || opened != nil {
		t.Fatal("tampered DPAPI accepted")
	}
}
