// Package edgemediacrypto binds the fixed shared/edge-media-crypto HPKE suite.
// It supplies no device identity, sender authentication or playback authorization.
package edgemediacrypto

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"

	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/hkdf"
)

var ErrMeshHPKEInvalid = errors.New("MESH_HPKE_INVALID")

// RFC9180 base mode; DHKEM(X25519,HKDF-SHA256),HKDF-SHA256,ChaCha20Poly1305.
// These internal suite identifiers cannot be selected by a network caller.
const hpkeVersion = "HPKE-v1"
const kemSuite = "KEM\x00\x20"
const hpkeSuite = "HPKE\x00\x20\x00\x01\x00\x03"

func concat(parts ...[]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 0, n)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}
func labeledExtract(suite string, salt []byte, label string, ikm []byte) []byte {
	input := concat([]byte(hpkeVersion), []byte(suite), []byte(label), ikm)
	defer clear(input)
	return hkdf.Extract(sha256.New, input, salt)
}
func labeledExpand(suite string, prk []byte, label string, info []byte, size int) ([]byte, error) {
	input := concat([]byte{byte(size >> 8), byte(size)}, []byte(hpkeVersion), []byte(suite), []byte(label), info)
	defer clear(input)
	output := make([]byte, size)
	if _, err := io.ReadFull(hkdf.Expand(sha256.New, prk, input), output); err != nil {
		clear(output)
		return nil, ErrMeshHPKEInvalid
	}
	return output, nil
}
func hpkeSchedule(dh, enc, recipientPublicKey, info []byte) (key, nonce []byte, err error) {
	if len(dh) != 32 || bytes.Equal(dh, make([]byte, 32)) {
		return nil, nil, ErrMeshHPKEInvalid
	}
	eae := labeledExtract(kemSuite, nil, "eae_prk", dh)
	defer clear(eae)
	shared, err := labeledExpand(kemSuite, eae, "shared_secret", concat(enc, recipientPublicKey), 32)
	if err != nil {
		return nil, nil, ErrMeshHPKEInvalid
	}
	defer clear(shared)
	pskHash := labeledExtract(hpkeSuite, nil, "psk_id_hash", nil)
	defer clear(pskHash)
	infoHash := labeledExtract(hpkeSuite, nil, "info_hash", info)
	defer clear(infoHash)
	context := concat([]byte{0}, pskHash, infoHash)
	defer clear(context)
	secret := labeledExtract(hpkeSuite, shared, "secret", nil)
	defer clear(secret)
	key, err = labeledExpand(hpkeSuite, secret, "key", context, 32)
	if err != nil {
		return nil, nil, ErrMeshHPKEInvalid
	}
	nonce, err = labeledExpand(hpkeSuite, secret, "base_nonce", context, 12)
	if err != nil {
		clear(key)
		return nil, nil, ErrMeshHPKEInvalid
	}
	return key, nonce, nil
}

// SealMeshHPKE uses a fresh OS-random ephemeral private key for one seq0 message.
// Plaintext must have 1..32 bytes, info <=4096 and AAD <=8192 bytes. Business CK
// callers must separately require exactly 16 bytes and verified device authority.
// The API exposes no reusable context, caller nonce or ephemeral private key.
func SealMeshHPKE(recipientPublicKey, info, aad, plaintext []byte) (enc, ciphertext []byte, err error) {
	if len(recipientPublicKey) != 32 || len(info) > 4096 || len(aad) > 8192 || len(plaintext) < 1 || len(plaintext) > 32 {
		return nil, nil, ErrMeshHPKEInvalid
	}
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, ErrMeshHPKEInvalid
	}
	return sealMeshHPKE(key, recipientPublicKey, info, aad, plaintext)
}

// The private helper allows the published RFC test to supply its fixed key;
// application callers only have SealMeshHPKE, which always generates a fresh key.
func sealMeshHPKE(ephemeral *ecdh.PrivateKey, recipientPublicKey, info, aad, plaintext []byte) (enc, ciphertext []byte, err error) {
	if ephemeral == nil || ephemeral.Curve() != ecdh.X25519() || len(recipientPublicKey) != 32 || len(info) > 4096 || len(aad) > 8192 || len(plaintext) < 1 || len(plaintext) > 32 {
		return nil, nil, ErrMeshHPKEInvalid
	}
	pkR := bytes.Clone(recipientPublicKey)
	info = bytes.Clone(info)
	aad = bytes.Clone(aad)
	plaintext = bytes.Clone(plaintext)
	defer clear(plaintext)
	recipient, err := ecdh.X25519().NewPublicKey(pkR)
	if err != nil {
		return nil, nil, ErrMeshHPKEInvalid
	}
	dh, err := ephemeral.ECDH(recipient)
	if err != nil {
		return nil, nil, ErrMeshHPKEInvalid
	}
	defer clear(dh)
	enc = ephemeral.PublicKey().Bytes()
	key, nonce, err := hpkeSchedule(dh, enc, pkR, info)
	if err != nil {
		return nil, nil, ErrMeshHPKEInvalid
	}
	defer clear(key)
	defer clear(nonce)
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, nil, ErrMeshHPKEInvalid
	}
	// Sequence is exactly zero; the RFC nonce XOR with I2OSP(0) is base_nonce.
	return enc, aead.Seal(nil, nonce, plaintext, aad), nil
}

// OpenMeshHPKE only decrypts. The caller must authenticate the sender and bind
// the exact authorized business context before invoking it. It never establishes
// registration, expiry, revocation or replay protection. No partial plaintext is
// returned on error. Owned intermediate buffers are cleared best effort; Go and
// crypto backend copies, including ecdh key objects, cannot be guaranteed erased.
func OpenMeshHPKE(recipientPrivateKey, enc, info, aad, ciphertext []byte) ([]byte, error) {
	if len(recipientPrivateKey) != 32 || len(enc) != 32 || len(info) > 4096 || len(aad) > 8192 || len(ciphertext) < 17 || len(ciphertext) > 48 {
		return nil, ErrMeshHPKEInvalid
	}
	skR := bytes.Clone(recipientPrivateKey)
	defer clear(skR)
	enc = bytes.Clone(enc)
	info = bytes.Clone(info)
	aad = bytes.Clone(aad)
	ciphertext = bytes.Clone(ciphertext)
	recipient, err := ecdh.X25519().NewPrivateKey(skR)
	if err != nil {
		return nil, ErrMeshHPKEInvalid
	}
	ephemeral, err := ecdh.X25519().NewPublicKey(enc)
	if err != nil {
		return nil, ErrMeshHPKEInvalid
	}
	dh, err := recipient.ECDH(ephemeral)
	if err != nil {
		return nil, ErrMeshHPKEInvalid
	}
	defer clear(dh)
	key, nonce, err := hpkeSchedule(dh, enc, recipient.PublicKey().Bytes(), info)
	if err != nil {
		return nil, ErrMeshHPKEInvalid
	}
	defer clear(key)
	defer clear(nonce)
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, ErrMeshHPKEInvalid
	}
	plaintext, err := aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		clear(plaintext)
		return nil, ErrMeshHPKEInvalid
	}
	return plaintext, nil
}
