package identity

import (
	"os"
	"testing"
)

func TestLocalStoreRoundtrip(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "flashmusic-identity-test-*")
	if err != nil {
		t.Fatalf("MkdirTemp failed: %v", err)
	}
	defer os.RemoveAll(tempDir)

	if HasLocalStore(tempDir) {
		t.Errorf("Should not have local store yet")
	}

	id, err := CreateNewIdentity()
	if err != nil {
		t.Fatalf("CreateNewIdentity failed: %v", err)
	}
	defer id.Destroy()

	if err := SaveToLocalStore(tempDir, id); err != nil {
		t.Fatalf("SaveToLocalStore failed: %v", err)
	}

	if !HasLocalStore(tempDir) {
		t.Errorf("HasLocalStore should return true")
	}

	loaded, err := LoadFromLocalStore(tempDir)
	if err != nil {
		t.Fatalf("LoadFromLocalStore failed: %v", err)
	}
	defer loaded.Destroy()

	if loaded.Address != id.Address {
		t.Errorf("Loaded address mismatch: %s vs %s", loaded.Address, id.Address)
	}
	if loaded.Mnemonic != id.Mnemonic {
		t.Errorf("Loaded mnemonic mismatch")
	}

	if err := ClearLocalStore(tempDir); err != nil {
		t.Fatalf("ClearLocalStore failed: %v", err)
	}
	if HasLocalStore(tempDir) {
		t.Errorf("HasLocalStore should be false after clear")
	}
}
