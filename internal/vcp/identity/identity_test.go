package identity

import (
	"bytes"
	"strings"
	"testing"
)

func TestEthereumKnownVector(t *testing.T) {
	// Standard Ethereum test vector
	privHex := "4f3edf983ac636a65a842ce7c78d3270f733777d45070e7c0433e321cac4732c"
	expectedAddr := "0x046aDFE9e5A631F3C0655c7C9a35D23fF6c2dbf4"

	id, err := ImportFromPrivateKeyHex(privHex)
	if err != nil {
		t.Fatalf("ImportFromPrivateKeyHex failed: %v", err)
	}
	defer id.Destroy()

	if !strings.EqualFold(id.Address, expectedAddr) {
		t.Errorf("Address mismatch: got %s, expected %s", id.Address, expectedAddr)
	}
	// Check checksum casing
	if id.Address != expectedAddr {
		t.Errorf("EIP-55 checksum case mismatch: got %s, expected %s", id.Address, expectedAddr)
	}
}

func TestMnemonicGenerationAndValidation(t *testing.T) {
	mnemonic, err := GenerateMnemonic12()
	if err != nil {
		t.Fatalf("GenerateMnemonic12 failed: %v", err)
	}
	words := strings.Fields(mnemonic)
	if len(words) != 12 {
		t.Fatalf("Expected 12 words, got %d", len(words))
	}

	// Validation must pass
	if err := ValidateMnemonic(mnemonic); err != nil {
		t.Fatalf("ValidateMnemonic failed on generated words: %v", err)
	}

	// Tampered mnemonic must fail checksum
	tampered := words
	tampered[11] = "abandon" // Likely invalid checksum
	if ValidateMnemonic(strings.Join(tampered, " ")) == nil {
		// Try another if abandon coincidentally matched checksum
		tampered[11] = "zoo"
		if err := ValidateMnemonic(strings.Join(tampered, " ")); err == nil {
			t.Errorf("ValidateMnemonic should reject tampered word")
		}
	}
}

func TestMnemonicDeterminism(t *testing.T) {
	mnemonic := "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
	if err := ValidateMnemonic(mnemonic); err != nil {
		t.Fatalf("Valid known mnemonic rejected: %v", err)
	}

	id1, err := ImportFromMnemonic(mnemonic, "")
	if err != nil {
		t.Fatalf("ImportFromMnemonic failed: %v", err)
	}
	defer id1.Destroy()

	id2, err := ImportFromMnemonic(mnemonic, "")
	if err != nil {
		t.Fatalf("Second ImportFromMnemonic failed: %v", err)
	}
	defer id2.Destroy()

	if id1.Address != id2.Address {
		t.Errorf("Deterministic addresses differ: %s vs %s", id1.Address, id2.Address)
	}
	if !bytes.Equal(id1.PrivateKey, id2.PrivateKey) {
		t.Errorf("Deterministic private keys differ")
	}
}

func TestCompactKeystore77BytesRoundtrip(t *testing.T) {
	id, err := CreateNewIdentity()
	if err != nil {
		t.Fatalf("CreateNewIdentity failed: %v", err)
	}
	defer id.Destroy()

	// 1. Password strength enforcement
	if _, err := id.ExportCompactKeystore("123456"); err == nil {
		t.Errorf("Expected weak password to be rejected")
	}
	if _, err := id.ExportCompactKeystore("abcdefgh"); err == nil {
		t.Errorf("Expected password without digits to be rejected")
	}

	// 2. Valid encryption
	strongPass := "FlashMusic2026!"
	compact, err := id.ExportCompactKeystore(strongPass)
	if err != nil {
		t.Fatalf("ExportCompactKeystore failed: %v", err)
	}
	if len(compact) != CompactBinarySize {
		t.Fatalf("Expected exactly %d bytes, got %d", CompactBinarySize, len(compact))
	}
	if compact[0] != KeystoreVersion1 {
		t.Errorf("Expected version 0x01, got 0x%02x", compact[0])
	}

	// 3. Successful decryption
	recovered, err := ImportFromCompactKeystore(compact, strongPass)
	if err != nil {
		t.Fatalf("ImportFromCompactKeystore failed: %v", err)
	}
	defer recovered.Destroy()

	if recovered.Address != id.Address {
		t.Errorf("Recovered address mismatch: got %s, expected %s", recovered.Address, id.Address)
	}
	if !bytes.Equal(recovered.PrivateKey, id.PrivateKey) {
		t.Errorf("Recovered private key mismatch")
	}

	// 4. Incorrect password rejection
	_, err = ImportFromCompactKeystore(compact, "WrongPassword888")
	if err == nil {
		t.Errorf("Expected wrong password to fail")
	}

	// 5. Tampered ciphertext rejection
	tamperedCompact := make([]byte, len(compact))
	copy(tamperedCompact, compact)
	tamperedCompact[40] ^= 0x55 // Flip bits in ciphertext
	_, err = ImportFromCompactKeystore(tamperedCompact, strongPass)
	if err == nil {
		t.Errorf("Expected corrupted ciphertext to fail GCM auth")
	}

	// 6. Base64 encoding roundtrip
	b64, err := id.ExportCompactBase64(strongPass)
	if err != nil {
		t.Fatalf("ExportCompactBase64 failed: %v", err)
	}
	recoveredFromB64, err := ImportFromCompactBase64(b64, strongPass)
	if err != nil {
		t.Fatalf("ImportFromCompactBase64 failed: %v", err)
	}
	defer recoveredFromB64.Destroy()

	if recoveredFromB64.Address != id.Address {
		t.Errorf("Base64 recovered address mismatch")
	}
}

func TestSignHash(t *testing.T) {
	id, err := CreateNewIdentity()
	if err != nil {
		t.Fatalf("CreateNewIdentity failed: %v", err)
	}
	defer id.Destroy()

	digest := Keccak256([]byte("hello flashmusic node"))
	sig, err := id.SignHash(digest)
	if err != nil {
		t.Fatalf("SignHash failed: %v", err)
	}
	if len(sig) != 65 {
		t.Fatalf("Expected 65-byte signature, got %d", len(sig))
	}
}

func TestDestroy(t *testing.T) {
	id, err := CreateNewIdentity()
	if err != nil {
		t.Fatalf("CreateNewIdentity failed: %v", err)
	}
	id.Destroy()
	if id.PrivateKey != nil {
		t.Errorf("PrivateKey should be nil after Destroy")
	}
}


func TestMnemonicNormalization(t *testing.T) {
	// Upper-cased words and full-width spaces
	raw := "ABANDON\u3000abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon About"
	if err := ValidateMnemonic(raw); err != nil {
		t.Fatalf("Normalized uppercase/fullwidth mnemonic should be valid, got: %v", err)
	}

	id, err := ImportFromMnemonic(raw, "")
	if err != nil {
		t.Fatalf("ImportFromMnemonic with uppercase failed: %v", err)
	}
	defer id.Destroy()

	if !strings.HasPrefix(id.Address, "0x") {
		t.Errorf("Invalid address from normalized mnemonic: %s", id.Address)
	}
}
