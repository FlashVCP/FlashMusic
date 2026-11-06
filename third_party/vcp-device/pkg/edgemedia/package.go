package edgemedia

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
)

// Manifest follows integrity-manifest.ts exactly; keyRef and paths are playlist-only.
type Manifest struct {
	Schema          string    `json:"schema"`
	MediaID         string    `json:"mediaId"`
	AssetVersion    string    `json:"assetVersion"`
	RenditionID     string    `json:"renditionId"`
	KeyVersion      int64     `json:"keyVersion"`
	Init            Init      `json:"init"`
	Segments        []Segment `json:"segments"`
	PlaintextDigest string    `json:"plaintextDigest"`
}
type RenditionInput struct {
	MediaID, AssetVersion, Profile string
	KeyVersion                     int64
	Init                           []byte
	Segments                       [][]byte
	DurationsMS                    []int64
}
type EncryptedRendition struct {
	Manifest           Manifest
	InitCiphertext     []byte
	SegmentCiphertexts [][]byte
}

// EncryptRendition packages existing fMP4 outputs; the caller owns CK storage and publication.
// No partial output is returned on failure. The production Worker uses EncryptBlob per object.
func EncryptRendition(input RenditionInput, key []byte) (*EncryptedRendition, error) {
	component := regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	if len(key) != 16 || !mediaRef.MatchString(input.MediaID) || !component.MatchString(input.AssetVersion) || !component.MatchString(input.Profile) || input.KeyVersion < 1 || input.KeyVersion > 9007199254740991 || len(input.Init) == 0 || len(input.Segments) < 1 || len(input.Segments) > 20000 || len(input.DurationsMS) != len(input.Segments) {
		return nil, errors.New("INVALID_RENDITION_INPUT")
	}
	all := append([][]byte{input.Init}, input.Segments...)
	for i, b := range all {
		if len(b) == 0 || (len(b)/16+1)*16 > MeshBlobMaxBytes {
			return nil, errors.New("BLOB_SIZE_INVALID")
		}
		if i > 0 && (input.DurationsMS[i-1] <= 0 || input.DurationsMS[i-1] > 9007199254740991) {
			return nil, errors.New("INVALID_RENDITION_DURATION")
		}
	}
	encrypt := func(plain []byte) ([]byte, Init, error) { return EncryptBlob(plain, key) }
	var e error
	result := &EncryptedRendition{Manifest: Manifest{Schema: IntegritySchema, MediaID: input.MediaID, AssetVersion: input.AssetVersion, RenditionID: input.AssetVersion + "/" + input.Profile, KeyVersion: input.KeyVersion, Segments: []Segment{}}}
	result.InitCiphertext, result.Manifest.Init, e = encrypt(input.Init)
	if e != nil {
		return nil, e
	}
	plainHash := sha256.New()
	_, _ = plainHash.Write(input.Init)
	for i, s := range input.Segments {
		encrypted, metadata, err := encrypt(s)
		if err != nil {
			return nil, err
		}
		result.SegmentCiphertexts = append(result.SegmentCiphertexts, encrypted)
		result.Manifest.Segments = append(result.Manifest.Segments, Segment{i, metadata.Bytes, metadata.CipherSHA256, metadata.IV, input.DurationsMS[i]})
		_, _ = plainHash.Write(s)
	}
	result.Manifest.PlaintextDigest = hex.EncodeToString(plainHash.Sum(nil))
	b, e := json.Marshal(result.Manifest)
	if e != nil {
		return nil, e
	}
	var m map[string]any
	if e = json.Unmarshal(b, &m); e != nil {
		return nil, e
	}
	if code := ValidateMediaIntegrityManifest(m); code != "" {
		return nil, errors.New(code)
	}
	return result, nil
}

// EncryptBlob encrypts a complete init or segment with an independent explicit IV.
func EncryptBlob(plain, key []byte) ([]byte, Init, error) {
	if len(key) != 16 || len(plain) == 0 || (len(plain)/16+1)*16 > MeshBlobMaxBytes {
		return nil, Init{}, errors.New("INVALID_BLOB_INPUT")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, Init{}, err
	}
	iv := make([]byte, 16)
	if _, err = rand.Read(iv); err != nil {
		return nil, Init{}, err
	}
	padding := 16 - len(plain)%16
	encrypted := make([]byte, len(plain)+padding)
	copy(encrypted, plain)
	for i := len(plain); i < len(encrypted); i++ {
		encrypted[i] = byte(padding)
	}
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(encrypted, encrypted)
	sum := sha256.Sum256(encrypted)
	return encrypted, Init{int64(len(encrypted)), hex.EncodeToString(sum[:]), hex.EncodeToString(iv)}, nil
}
