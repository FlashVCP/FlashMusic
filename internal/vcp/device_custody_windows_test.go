//go:build windows

package vcp

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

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
