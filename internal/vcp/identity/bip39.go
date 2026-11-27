package identity

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/pbkdf2"
)

// GenerateMnemonic12 generates a standard 12-word BIP-39 mnemonic phrase using 128-bit entropy.
func GenerateMnemonic12() (string, error) {
	entropy := make([]byte, 16) // 128 bits = 16 bytes
	if _, err := rand.Read(entropy); err != nil {
		return "", fmt.Errorf("failed to read entropy: %w", err)
	}
	defer Zeroize(entropy)

	return EntropyToMnemonic(entropy)
}

// EntropyToMnemonic converts 128-bit entropy into 12 mnemonic words.
func EntropyToMnemonic(entropy []byte) (string, error) {
	if len(entropy) != 16 {
		return "", errors.New("entropy must be 16 bytes (128 bits) for 12 words")
	}

	// Calculate checksum: first 4 bits of SHA-256(entropy)
	h := sha256.Sum256(entropy)
	checksumByte := h[0]

	// 128 bits entropy + 4 bits checksum = 132 bits
	// 132 bits / 11 bits per word = 12 words
	bits := make([]bool, 132)
	for i := 0; i < 16; i++ {
		b := entropy[i]
		for j := 0; j < 8; j++ {
			bits[i*8+j] = (b>>(7-j))&1 == 1
		}
	}
	for j := 0; j < 4; j++ {
		bits[128+j] = (checksumByte>>(7-j))&1 == 1
	}

	words := make([]string, 12)
	for i := 0; i < 12; i++ {
		var idx int
		for j := 0; j < 11; j++ {
			idx <<= 1
			if bits[i*11+j] {
				idx |= 1
			}
		}
		if idx >= len(bip39EnglishWordList) {
			return "", errors.New("word index out of range")
		}
		words[i] = bip39EnglishWordList[idx]
	}

	return strings.Join(words, " "), nil
}

// normalizeMnemonic cleans up user inputs: strips unicode spaces and lowercases all words.
func normalizeMnemonic(mnemonic string) string {
	cleaned := strings.ReplaceAll(mnemonic, "\u3000", " ")
	cleaned = strings.ReplaceAll(cleaned, "\u00a0", " ")
	words := strings.Fields(cleaned)
	for i := range words {
		words[i] = strings.ToLower(words[i])
	}
	return strings.Join(words, " ")
}

// ValidateMnemonic checks whether the 12-word mnemonic phrase is valid according to BIP-39.
func ValidateMnemonic(mnemonic string) error {
	normalized := normalizeMnemonic(mnemonic)
	words := strings.Fields(normalized)
	if len(words) != 12 {
		return fmt.Errorf("助记词必须为 12 个单词，当前为 %d 个", len(words))
	}

	bits := make([]bool, 132)
	for i, word := range words {
		idx, ok := bip39WordIndexMap[word]
		if !ok {
			return fmt.Errorf("单词 '%s' 不是标准的助记词词汇", word)
		}
		for j := 0; j < 11; j++ {
			bits[i*11+j] = (idx>>(10-j))&1 == 1
		}
	}

	// Reconstruct 16-byte entropy
	entropy := make([]byte, 16)
	for i := 0; i < 16; i++ {
		var b byte
		for j := 0; j < 8; j++ {
			b <<= 1
			if bits[i*8+j] {
				b |= 1
			}
		}
		entropy[i] = b
	}

	// Validate checksum
	h := sha256.Sum256(entropy)
	expectedChecksum := h[0] >> 4
	var actualChecksum byte
	for j := 0; j < 4; j++ {
		actualChecksum <<= 1
		if bits[128+j] {
			actualChecksum |= 1
		}
	}

	if expectedChecksum != actualChecksum {
		return errors.New("助记词校验和不匹配，可能存在拼写错误或词序混乱")
	}

	return nil
}

// MnemonicToSeed converts a valid mnemonic to a 64-byte binary seed via PBKDF2-HMAC-SHA512.
func MnemonicToSeed(mnemonic, passphrase string) ([]byte, error) {
	if err := ValidateMnemonic(mnemonic); err != nil {
		return nil, err
	}
	normalized := normalizeMnemonic(mnemonic)
	salt := "mnemonic" + passphrase
	return pbkdf2.Key([]byte(normalized), []byte(salt), 2048, 64, sha512.New), nil
}

// MnemonicToMasterPrivateKey derives a 32-byte secp256k1 private key from a 12-word mnemonic using BIP-32 root derivation.
func MnemonicToMasterPrivateKey(mnemonic, passphrase string) ([]byte, error) {
	seed, err := MnemonicToSeed(mnemonic, passphrase)
	if err != nil {
		return nil, err
	}
	defer Zeroize(seed)

	mac := hmac.New(sha512.New, []byte("Bitcoin seed"))
	mac.Write(seed)
	i := mac.Sum(nil)
	defer Zeroize(i)

	privKey := make([]byte, 32)
	copy(privKey, i[:32])

	// Ensure private key is valid on secp256k1
	if _, err := PrivateKeyToPublicKey(privKey); err != nil {
		Zeroize(privKey)
		return nil, fmt.Errorf("derived private key invalid on curve: %w", err)
	}

	return privKey, nil
}
