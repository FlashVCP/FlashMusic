package identity

import (
	"crypto/ecdsa"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// Identity represents a self-sovereign cryptographic account for FlashMusic.
type Identity struct {
	Address    string // EIP-55 checksum address, e.g. 0x...
	PrivateKey []byte // 32-byte raw private key
	PublicKey  []byte // 65-byte uncompressed public key (0x04 || X || Y)
	Mnemonic   string // 12-word mnemonic phrase (empty if imported via raw private key)
}

// CreateNewIdentity generates a fresh Identity with 128-bit entropy, 12-word mnemonic, and EIP-55 address.
func CreateNewIdentity() (*Identity, error) {
	mnemonic, err := GenerateMnemonic12()
	if err != nil {
		return nil, fmt.Errorf("generate mnemonic failed: %w", err)
	}

	privKey, err := MnemonicToMasterPrivateKey(mnemonic, "")
	if err != nil {
		return nil, fmt.Errorf("derive master private key failed: %w", err)
	}

	pubKey, err := PrivateKeyToPublicKey(privKey)
	if err != nil {
		Zeroize(privKey)
		return nil, err
	}

	addr, err := PublicKeyToAddress(pubKey)
	if err != nil {
		Zeroize(privKey)
		return nil, err
	}

	return &Identity{
		Address:    addr,
		PrivateKey: privKey,
		PublicKey:  pubKey,
		Mnemonic:   mnemonic,
	}, nil
}

// ImportFromMnemonic recovers an Identity from a 12-word mnemonic phrase.
func ImportFromMnemonic(mnemonic, passphrase string) (*Identity, error) {
	if err := ValidateMnemonic(mnemonic); err != nil {
		return nil, err
	}

	privKey, err := MnemonicToMasterPrivateKey(mnemonic, passphrase)
	if err != nil {
		return nil, err
	}

	pubKey, err := PrivateKeyToPublicKey(privKey)
	if err != nil {
		Zeroize(privKey)
		return nil, err
	}

	addr, err := PublicKeyToAddress(pubKey)
	if err != nil {
		Zeroize(privKey)
		return nil, err
	}

	return &Identity{
		Address:    addr,
		PrivateKey: privKey,
		PublicKey:  pubKey,
		Mnemonic:   strings.Join(strings.Fields(strings.TrimSpace(mnemonic)), " "),
	}, nil
}

// ImportFromPrivateKey recovers an Identity from 32-byte private key bytes.
func ImportFromPrivateKey(privKey []byte) (*Identity, error) {
	if len(privKey) != 32 {
		return nil, errors.New("private key must be 32 bytes")
	}

	// Make an owned copy
	ownedPriv := make([]byte, 32)
	copy(ownedPriv, privKey)

	pubKey, err := PrivateKeyToPublicKey(ownedPriv)
	if err != nil {
		Zeroize(ownedPriv)
		return nil, err
	}

	addr, err := PublicKeyToAddress(pubKey)
	if err != nil {
		Zeroize(ownedPriv)
		return nil, err
	}

	return &Identity{
		Address:    addr,
		PrivateKey: ownedPriv,
		PublicKey:  pubKey,
	}, nil
}

// ImportFromPrivateKeyHex recovers an Identity from a hex string (with or without 0x prefix).
func ImportFromPrivateKeyHex(hexKey string) (*Identity, error) {
	clean := strings.TrimPrefix(strings.TrimSpace(hexKey), "0x")
	raw, err := hex.DecodeString(clean)
	if err != nil {
		return nil, fmt.Errorf("invalid hex string: %w", err)
	}
	defer Zeroize(raw)
	return ImportFromPrivateKey(raw)
}

// ImportFromCompactKeystore decrypts a 77-byte compact binary keystore and recovers the Identity.
func ImportFromCompactKeystore(payload []byte, password string) (*Identity, error) {
	privKey, err := DecryptPrivateKeyCompact(payload, password)
	if err != nil {
		return nil, err
	}
	defer Zeroize(privKey)

	return ImportFromPrivateKey(privKey)
}

// ImportFromCompactBase64 decodes a Base64 string and recovers the Identity using the password.
func ImportFromCompactBase64(base64Payload, password string) (*Identity, error) {
	compact, err := DecodeBase64ToCompact(base64Payload)
	if err != nil {
		return nil, err
	}
	return ImportFromCompactKeystore(compact, password)
}

// ExportCompactKeystore encrypts the identity's private key into 77-byte compact format.
func (id *Identity) ExportCompactKeystore(password string) ([]byte, error) {
	if id == nil || len(id.PrivateKey) != 32 {
		return nil, errors.New("identity is nil or invalid")
	}
	return EncryptPrivateKeyCompact(id.PrivateKey, password)
}

// ExportCompactBase64 encrypts the private key and returns a URL-safe Base64 string suitable for QR codes.
func (id *Identity) ExportCompactBase64(password string) (string, error) {
	compact, err := id.ExportCompactKeystore(password)
	if err != nil {
		return "", err
	}
	return EncodeCompactToBase64(compact), nil
}

// SignHash signs a 32-byte digest using the identity's secp256k1 private key, returning 65-byte (R || S || V).
func (id *Identity) SignHash(digest []byte) ([]byte, error) {
	if id == nil || len(id.PrivateKey) != 32 {
		return nil, errors.New("identity is nil or invalid")
	}
	if len(digest) != 32 {
		return nil, errors.New("digest to sign must be 32 bytes")
	}

	priv := new(ecdsa.PrivateKey)
	priv.PublicKey.Curve = theCurve
	priv.D = new(big.Int).SetBytes(id.PrivateKey)
	priv.PublicKey.X, priv.PublicKey.Y = theCurve.ScalarBaseMult(id.PrivateKey)

	r, s, err := ecdsa.Sign(rand.Reader, priv, digest)
	if err != nil {
		return nil, fmt.Errorf("ecdsa sign failed: %w", err)
	}

	// Canonicalize s (EIP-2): ensure s <= N/2
	halfN := new(big.Int).Rsh(theCurve.params.N, 1)
	if s.Cmp(halfN) > 0 {
		s.Sub(theCurve.params.N, s)
	}

	sig := make([]byte, 65)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:64])
	sig[64] = 0 // default recovery id v

	return sig, nil
}

// Destroy zeroes out the private key from memory.
func (id *Identity) Destroy() {
	if id != nil {
		Zeroize(id.PrivateKey)
		id.PrivateKey = nil
	}
}

// PrivateKeyHex returns the 0x-prefixed 64-character hexadecimal representation of the private key.
func (id *Identity) PrivateKeyHex() string {
	if id == nil || len(id.PrivateKey) != 32 {
		return ""
	}
	return "0x" + hex.EncodeToString(id.PrivateKey)
}

