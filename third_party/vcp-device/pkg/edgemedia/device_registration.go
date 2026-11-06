package edgemedia

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
	"vcp/pkg/edgemediacrypto"
)

// Wire ownership: shared/edge-media-contracts/media-device-registration.ts.
const MeshDeviceRegistrationInfo = "flashmate.mesh.device-registration.v1"

var ErrMeshDeviceInvalid = errors.New("MESH_DEVICE_INVALID")
var meshDeviceChallengeFields = []string{"protocol", "authorityDomainId", "environment", "regionEpoch", "challengeId", "deviceId", "accountId", "requestNonce", "signingPublicKey", "encryptionPublicKey", "issuedAt", "expiresAt"}

func ValidateMeshDeviceChallenge(m map[string]any) string {
	if m == nil {
		return "MESH_DEVICE_INVALID"
	}
	if !exact(m, meshDeviceChallengeFields) {
		return "MESH_DEVICE_FIELDS"
	}
	if m["protocol"] != "mesh-device-registration-v1" || !meshEnvironment(m["environment"]) || !meshRefs(m, "authorityDomainId", "challengeId", "deviceId", "accountId") || !meshCounterValid(m["regionEpoch"], false) {
		return "MESH_DEVICE_INVALID"
	}
	for _, f := range []string{"requestNonce", "signingPublicKey", "encryptionPublicKey"} {
		if _, ok := meshRawBase64URL(text(m[f]), 32); !ok {
			return "MESH_DEVICE_INVALID"
		}
	}
	if m["signingPublicKey"] == m["encryptionPublicKey"] {
		return "MESH_DEVICE_INVALID"
	}
	start, a := publicationTime(m["issuedAt"])
	end, b := publicationTime(m["expiresAt"])
	if !a || !b || end.UnixMilli() <= start.UnixMilli() || end.UnixMilli()-start.UnixMilli() > 120000 {
		return "MESH_DEVICE_TIME"
	}
	return ""
}
func ValidateMeshDeviceChallengeResponse(m map[string]any) string {
	if m == nil {
		return "MESH_DEVICE_INVALID"
	}
	if !exact(m, []string{"challenge", "enc", "ciphertext"}) {
		return "MESH_DEVICE_FIELDS"
	}
	if _, ok := meshRawBase64URL(text(m["enc"]), 32); !ok {
		return "MESH_DEVICE_INVALID"
	}
	if _, ok := meshRawBase64URL(text(m["ciphertext"]), 48); !ok {
		return "MESH_DEVICE_INVALID"
	}
	challenge, _ := m["challenge"].(map[string]any)
	return ValidateMeshDeviceChallenge(challenge)
}
func deviceChallengeValues(m map[string]any) []any {
	out := []any{"flashmate.mesh.device-registration.challenge.v1"}
	for _, f := range meshDeviceChallengeFields {
		out = append(out, m[f])
	}
	return out
}
func CanonicalMeshDeviceChallenge(raw []byte) (string, error) {
	return canonicalMeshObject(raw, meshDeviceChallengeFields, "flashmate.mesh.device-registration.challenge.v1", "MESH_DEVICE_INVALID", ValidateMeshDeviceChallenge)
}
func CanonicalMeshDeviceProof(raw []byte, secret string) (string, error) {
	m, err := uniqueJSONObject(raw, 16*1024)
	if err != nil {
		return "", ErrMeshDeviceInvalid
	}
	if code := ValidateMeshDeviceChallenge(m); code != "" {
		return "", errors.New(code)
	}
	if _, ok := meshRawBase64URL(secret, 32); !ok {
		return "", ErrMeshDeviceInvalid
	}
	encoded, err := json.Marshal([]any{"flashmate.mesh.device-registration.proof.v1", deviceChallengeValues(m), secret})
	return string(encoded), err
}

// CreateMeshDeviceProof is an offline client adapter. expectedChallengeRaw MUST
// come from the authenticated original TLS service and a locally initiated
// registration, after checking account, nonce, realm and both local public keys.
// A caller cannot treat an untrusted response's own challenge as that expectation.
// Returned secret/proof may only be sent back over the same authenticated service;
// this does not establish a registered device, account rights or a CK session.
func CreateMeshDeviceProof(responseRaw, expectedChallengeRaw, encryptionPrivateKey []byte, signingPrivateKey ed25519.PrivateKey, now func() time.Time) (secret, signature string, err error) {
	r, e := uniqueJSONObject(responseRaw, 16*1024)
	if e != nil || ValidateMeshDeviceChallengeResponse(r) != "" || len(encryptionPrivateKey) != 32 || len(signingPrivateKey) != ed25519.PrivateKeySize {
		return "", "", ErrMeshDeviceInvalid
	}
	challenge := r["challenge"].(map[string]any)
	raw, e := json.Marshal(challenge)
	if e != nil {
		return "", "", ErrMeshDeviceInvalid
	}
	aad, e := CanonicalMeshDeviceChallenge(raw)
	if e != nil {
		return "", "", ErrMeshDeviceInvalid
	}
	expected, e := CanonicalMeshDeviceChallenge(expectedChallengeRaw)
	if e != nil || aad != expected {
		return "", "", ErrMeshDeviceInvalid
	}
	skX := bytes.Clone(encryptionPrivateKey)
	defer clear(skX)
	skEd := bytes.Clone(signingPrivateKey)
	defer clear(skEd)
	derived := ed25519.NewKeyFromSeed(skEd[:ed25519.SeedSize])
	defer clear(derived)
	if !bytes.Equal(derived, skEd) {
		return "", "", ErrMeshDeviceInvalid
	}
	edPublic, _ := meshRawBase64URL(text(challenge["signingPublicKey"]), 32)
	xPublic, _ := meshRawBase64URL(text(challenge["encryptionPublicKey"]), 32)
	xKey, e := ecdh.X25519().NewPrivateKey(skX)
	if e != nil || !bytes.Equal(xKey.PublicKey().Bytes(), xPublic) || !bytes.Equal(skEd[ed25519.SeedSize:], edPublic) || !keyWrapTimeValid(challenge, now) {
		return "", "", ErrMeshDeviceInvalid
	}
	enc, _ := meshRawBase64URL(text(r["enc"]), 32)
	ciphertext, _ := meshRawBase64URL(text(r["ciphertext"]), 48)
	plaintext, e := edgemediacrypto.OpenMeshHPKE(skX, enc, []byte(MeshDeviceRegistrationInfo), []byte(aad), ciphertext)
	defer clear(plaintext)
	if e != nil || len(plaintext) != 32 {
		return "", "", ErrMeshDeviceInvalid
	}
	secret = base64.RawURLEncoding.EncodeToString(plaintext)
	proof, e := CanonicalMeshDeviceProof(raw, secret)
	if e != nil {
		return "", "", ErrMeshDeviceInvalid
	}
	signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(ed25519.PrivateKey(skEd), []byte(proof)))
	if !keyWrapTimeValid(challenge, now) {
		return "", "", ErrMeshDeviceInvalid
	}
	return secret, signature, nil
}

// VerifyMeshDeviceProof checks cryptographic possession only. challengeRaw and
// expectedSecretSHA256 MUST come from the trusted persisted original challenge.
// Caller separately authenticates current account/authority and atomically consumes
// the challenge with device creation and commit fencing; true does none of that.
func VerifyMeshDeviceProof(challengeRaw []byte, secret, signature, expectedSecretSHA256 string, now func() time.Time) bool {
	proof, e := CanonicalMeshDeviceProof(challengeRaw, secret)
	if e != nil || !hex64.MatchString(expectedSecretSHA256) {
		return false
	}
	challenge, e := uniqueJSONObject(challengeRaw, 16*1024)
	if e != nil {
		return false
	}
	secretBytes, ok := meshRawBase64URL(secret, 32)
	if !ok {
		return false
	}
	defer clear(secretBytes)
	expectedHash, e := hex.DecodeString(expectedSecretSHA256)
	if e != nil {
		return false
	}
	actualHash := sha256.Sum256(secretBytes)
	sig, ok := meshRawBase64URL(signature, 64)
	if !ok || subtle.ConstantTimeCompare(actualHash[:], expectedHash) != 1 || !keyWrapTimeValid(challenge, now) {
		return false
	}
	public, _ := meshRawBase64URL(text(challenge["signingPublicKey"]), 32)
	if !ed25519.Verify(ed25519.PublicKey(public), []byte(proof), sig) {
		return false
	}
	return keyWrapTimeValid(challenge, now)
}
