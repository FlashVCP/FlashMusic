package identity

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"unicode"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/pbkdf2"
)

const (
	// KeystoreVersion1 represents the legacy 77-byte Argon2id compact binary keystore.
	KeystoreVersion1 byte = 0x01
	// KeystoreVersion2 represents the cross-platform 77-byte PBKDF2 compact binary keystore (aligned with iOS/Android).
	KeystoreVersion2 byte = 0x02

	// Argon2id parameters (legacy v1 decryption)
	argon2Time    = 3
	argon2Memory  = 64 * 1024 // 64 MB
	argon2Threads = 1
	argon2KeyLen  = 32

	// PBKDF2 parameters (v2 cross-platform encryption/decryption)
	pbkdf2Iterations = 10000
	pbkdf2KeyLen     = 32

	saltLen  = 16
	nonceLen = 12
	tagLen   = 16
	privLen  = 32

	// CompactBinarySize = 1 (ver) + 16 (salt) + 12 (nonce) + 32 (ciphertext) + 16 (tag) = 77 bytes
	CompactBinarySize = 1 + saltLen + nonceLen + privLen + tagLen
)

// ValidatePasswordStrength requires at least 8 characters and must contain both letters and digits.
func ValidatePasswordStrength(password string) error {
	if len(password) < 8 {
		return errors.New("密码长度至少需为 8 位字符")
	}
	var hasLetter, hasDigit bool
	for _, r := range password {
		if unicode.IsLetter(r) {
			hasLetter = true
		} else if unicode.IsDigit(r) {
			hasDigit = true
		}
	}
	if !hasLetter || !hasDigit {
		return errors.New("密码必须同时包含字母与数字")
	}
	return nil
}

// EncryptPrivateKeyCompact encrypts a 32-byte private key into the 77-byte compact binary format.
func EncryptPrivateKeyCompact(privKey []byte, password string) ([]byte, error) {
	if len(privKey) != privLen {
		return nil, errors.New("private key must be exactly 32 bytes")
	}
	if err := ValidatePasswordStrength(password); err != nil {
		return nil, err
	}

	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("failed to generate random salt: %w", err)
	}

	nonce := make([]byte, nonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("failed to generate random nonce: %w", err)
	}

	// Derive AES-256 key via PBKDF2-HMAC-SHA256 (v2, aligned with iOS/Android)
	derivedKey := pbkdf2.Key([]byte(password), salt, pbkdf2Iterations, pbkdf2KeyLen, sha256.New)
	defer Zeroize(derivedKey)

	block, err := aes.NewCipher(derivedKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	// Encrypt: gcm.Seal appends the 16-byte tag to the ciphertext
	sealed := gcm.Seal(nil, nonce, privKey, nil)
	if len(sealed) != privLen+tagLen {
		return nil, errors.New("unexpected sealed ciphertext length")
	}

	out := make([]byte, 0, CompactBinarySize)
	out = append(out, KeystoreVersion2)
	out = append(out, salt...)
	out = append(out, nonce...)
	out = append(out, sealed...)

	return out, nil
}

// DecryptPrivateKeyCompact decrypts the 77-byte compact binary keystore (v1 Argon2id or v2 PBKDF2) and recovers the 32-byte private key.
func DecryptPrivateKeyCompact(payload []byte, password string) ([]byte, error) {
	if len(payload) != CompactBinarySize {
		return nil, fmt.Errorf("invalid compact payload length: got %d, expected %d", len(payload), CompactBinarySize)
	}
	version := payload[0]
	if version != KeystoreVersion1 && version != KeystoreVersion2 {
		return nil, fmt.Errorf("unsupported keystore version: 0x%02x", version)
	}

	offset := 1
	salt := payload[offset : offset+saltLen]
	offset += saltLen
	nonce := payload[offset : offset+nonceLen]
	offset += nonceLen
	sealed := payload[offset:]

	var derivedKey []byte
	if version == KeystoreVersion2 {
		derivedKey = pbkdf2.Key([]byte(password), salt, pbkdf2Iterations, pbkdf2KeyLen, sha256.New)
	} else {
		derivedKey = argon2.IDKey([]byte(password), salt, argon2Time, argon2Memory, argon2Threads, argon2KeyLen)
	}
	defer Zeroize(derivedKey)

	block, err := aes.NewCipher(derivedKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	privKey, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		return nil, errors.New("解密失败：密码错误或身份卡数据损坏")
	}
	if len(privKey) != privLen {
		Zeroize(privKey)
		return nil, errors.New("decrypted private key invalid size")
	}
	return privKey, nil
}

// EncodeCompactToBase64 encodes 77-byte binary payload to standard Base64 (aligned with iOS/Android).
func EncodeCompactToBase64(payload []byte) string {
	return base64.StdEncoding.EncodeToString(payload)
}

// DecodeBase64ToCompact decodes a Base64 string (standard or URL-safe) back to 77-byte binary payload.
func DecodeBase64ToCompact(s string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.RawURLEncoding, base64.URLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			if len(b) != CompactBinarySize {
				return nil, fmt.Errorf("invalid compact payload size: %d", len(b))
			}
			return b, nil
		}
	}
	return nil, errors.New("invalid base64 payload")
}

// ConstantTimeCompare compares two byte slices in constant time to prevent side-channel attacks.
func ConstantTimeCompare(x, y []byte) bool {
	return subtle.ConstantTimeCompare(x, y) == 1
}
