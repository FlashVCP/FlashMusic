package edgemedia

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"vcp/pkg/edgemediacrypto"
)

// Exact Go binding of shared/media-key-wrap.ts; not a registration or grant API.
const MediaKeyWrapInfo = "flashmate.mesh.key-wrap.v1"

var ErrMediaKeyWrapInvalid = errors.New("MESH_KEY_WRAP_INVALID")
var mediaKeyWrapContextFields = []string{"protocol", "suite", "issuerId", "signingKeyId", "authorityDomainId", "environment", "regionEpoch", "sessionId", "leaseDigest", "publicationDigest", "mediaId", "assetVersion", "renditionId", "keyVersion", "contentKeyId", "contentClass", "profile", "deviceId", "deviceKeyHash", "deviceEncryptionKeyHash", "registrationVersion", "sessionRevocationVersion", "deviceRevocationVersion", "issuedAt", "expiresAt"}

func ValidateMediaKeyWrapContext(m map[string]any) string {
	if m == nil {
		return "MESH_KEY_WRAP_INVALID"
	}
	if !exact(m, mediaKeyWrapContextFields) {
		return "MESH_KEY_WRAP_FIELDS"
	}
	if m["protocol"] != "mesh-key-wrap-v1" || m["suite"] != "HPKE-v1-0020-0001-0003" || !meshEnvironment(m["environment"]) || (m["contentClass"] != "B" && m["contentClass"] != "C") || (m["profile"] != "full" && m["profile"] != "preview") || !meshRefs(m, "issuerId", "signingKeyId", "authorityDomainId", "sessionId", "deviceId") {
		return "MESH_KEY_WRAP_INVALID"
	}
	for _, f := range []string{"mediaId", "assetVersion", "renditionId", "contentKeyId"} {
		if !mediaRef.MatchString(text(m[f])) {
			return "MESH_KEY_WRAP_INVALID"
		}
	}
	version, rendition := text(m["assetVersion"]), text(m["renditionId"])
	if !strings.HasPrefix(rendition, version+"/") || len(rendition) == len(version)+1 || !integer(m["keyVersion"]) {
		return "MESH_KEY_WRAP_INVALID"
	}
	for _, f := range []string{"leaseDigest", "publicationDigest", "deviceKeyHash", "deviceEncryptionKeyHash"} {
		if !hex64.MatchString(text(m[f])) {
			return "MESH_KEY_WRAP_INVALID"
		}
	}
	for _, f := range []string{"regionEpoch", "registrationVersion", "sessionRevocationVersion", "deviceRevocationVersion"} {
		if !meshCounterValid(m[f], f == "deviceRevocationVersion") {
			return "MESH_KEY_WRAP_INVALID"
		}
	}
	start, a := publicationTime(m["issuedAt"])
	end, b := publicationTime(m["expiresAt"])
	if !a || !b || end.UnixMilli() <= start.UnixMilli() || end.UnixMilli()-start.UnixMilli() > 900000 {
		return "MESH_KEY_WRAP_TIME"
	}
	return ""
}
func ValidateMediaKeyWrap(m map[string]any) string {
	if m == nil {
		return "MESH_KEY_WRAP_INVALID"
	}
	if !exact(m, []string{"context", "enc", "ciphertext"}) {
		return "MESH_KEY_WRAP_FIELDS"
	}
	context, _ := m["context"].(map[string]any)
	if code := ValidateMediaKeyWrapContext(context); code != "" {
		return code
	}
	for _, f := range []string{"enc", "ciphertext"} {
		if _, ok := meshRawBase64URL(text(m[f]), 32); !ok {
			return "MESH_KEY_WRAP_INVALID"
		}
	}
	return ""
}
func keyWrapContextValues(m map[string]any) []any {
	values := []any{"flashmate.mesh.key-wrap.context.v1"}
	for _, f := range mediaKeyWrapContextFields {
		values = append(values, m[f])
	}
	return values
}
func CanonicalMediaKeyWrapContext(raw []byte) (string, error) {
	return canonicalMeshObject(raw, mediaKeyWrapContextFields, "flashmate.mesh.key-wrap.context.v1", "MESH_KEY_WRAP_INVALID", ValidateMediaKeyWrapContext)
}
func CanonicalMediaKeyWrap(raw []byte) (string, error) {
	m, err := uniqueJSONObject(raw, 16*1024)
	if err != nil {
		return "", ErrMediaKeyWrapInvalid
	}
	if code := ValidateMediaKeyWrap(m); code != "" {
		return "", errors.New(code)
	}
	encoded, err := json.Marshal([]any{"flashmate.mesh.key-wrap.signature.v1", keyWrapContextValues(m["context"].(map[string]any)), m["enc"], m["ciphertext"]})
	return string(encoded), err
}
func keyWrapTimeValid(m map[string]any, now func() time.Time) bool {
	if now == nil {
		return false
	}
	ms := now().UnixMilli()
	start, _ := publicationTime(m["issuedAt"])
	end, _ := publicationTime(m["expiresAt"])
	return ms >= start.UnixMilli() && ms < end.UnixMilli()
}
func keyWrapHash(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }

// SealMediaContentKey is an offline crypto adapter, never an entitlement check.
// Context MUST come from verified publication, original session and current
// registered dual device keys. The service-purpose signing key is trusted local
// configuration, not a request. No production key vault or HTTP is accessed here.
func SealMediaContentKey(contextRaw, recipientPublicKey, contentKey []byte, signingPrivateKey ed25519.PrivateKey, now func() time.Time) (wrap []byte, signature string, err error) {
	aad, e := CanonicalMediaKeyWrapContext(contextRaw)
	if e != nil || len(recipientPublicKey) != 32 || len(contentKey) != 16 || len(signingPrivateKey) != ed25519.PrivateKeySize {
		return nil, "", ErrMediaKeyWrapInvalid
	}
	derived := ed25519.NewKeyFromSeed(signingPrivateKey[:ed25519.SeedSize])
	defer clear(derived)
	if !bytes.Equal(derived, signingPrivateKey) {
		return nil, "", ErrMediaKeyWrapInvalid
	}
	context, e := uniqueJSONObject(contextRaw, 16*1024)
	if e != nil {
		return nil, "", ErrMediaKeyWrapInvalid
	}
	recipient := bytes.Clone(recipientPublicKey)
	ck := bytes.Clone(contentKey)
	defer clear(ck)
	signingKey := bytes.Clone(signingPrivateKey)
	defer clear(signingKey)
	if !keyWrapTimeValid(context, now) || keyWrapHash(recipient) != context["deviceEncryptionKeyHash"] {
		return nil, "", ErrMediaKeyWrapInvalid
	}
	enc, ciphertext, e := edgemediacrypto.SealMeshHPKE(recipient, []byte(MediaKeyWrapInfo), []byte(aad), ck)
	if e != nil {
		return nil, "", ErrMediaKeyWrapInvalid
	}
	encoded, e := json.Marshal(map[string]any{"context": context, "enc": base64.RawURLEncoding.EncodeToString(enc), "ciphertext": base64.RawURLEncoding.EncodeToString(ciphertext)})
	if e != nil {
		return nil, "", ErrMediaKeyWrapInvalid
	}
	canonical, e := CanonicalMediaKeyWrap(encoded)
	if e != nil || !keyWrapTimeValid(context, now) {
		return nil, "", ErrMediaKeyWrapInvalid
	}
	return encoded, base64.RawURLEncoding.EncodeToString(ed25519.Sign(ed25519.PrivateKey(signingKey), []byte(canonical))), nil
}

// OpenMediaContentKey authenticates a signed wrapper and exact original context
// before HPKE. expectedContextRaw is from trusted local authorization; issuer key
// is from a service-purpose trust directory with issuer/key/environment/revocation
// already checked. Neither may be supplied as trust by the wrapper's sender.
// Successful decryption does not prove current registration, rights or revocation.
func OpenMediaContentKey(wrapRaw []byte, signature string, expectedContextRaw, recipientPrivateKey []byte, issuerPublicKey ed25519.PublicKey, now func() time.Time) ([]byte, error) {
	canonical, e := CanonicalMediaKeyWrap(wrapRaw)
	if e != nil || len(recipientPrivateKey) != 32 || len(issuerPublicKey) != ed25519.PublicKeySize {
		return nil, ErrMediaKeyWrapInvalid
	}
	m, e := uniqueJSONObject(wrapRaw, 16*1024)
	if e != nil {
		return nil, ErrMediaKeyWrapInvalid
	}
	context := m["context"].(map[string]any)
	aadBytes, e := json.Marshal(keyWrapContextValues(context))
	if e != nil {
		return nil, ErrMediaKeyWrapInvalid
	}
	expected, e := CanonicalMediaKeyWrapContext(expectedContextRaw)
	if e != nil || string(aadBytes) != expected {
		return nil, ErrMediaKeyWrapInvalid
	}
	rawPrivate := bytes.Clone(recipientPrivateKey)
	defer clear(rawPrivate)
	issuerKey := bytes.Clone(issuerPublicKey)
	sig, ok := meshRawBase64URL(signature, 64)
	if !ok || !keyWrapTimeValid(context, now) || !ed25519.Verify(ed25519.PublicKey(issuerKey), []byte(canonical), sig) {
		return nil, ErrMediaKeyWrapInvalid
	}
	private, e := ecdh.X25519().NewPrivateKey(rawPrivate)
	if e != nil || keyWrapHash(private.PublicKey().Bytes()) != context["deviceEncryptionKeyHash"] {
		return nil, ErrMediaKeyWrapInvalid
	}
	enc, _ := meshRawBase64URL(text(m["enc"]), 32)
	ciphertext, _ := meshRawBase64URL(text(m["ciphertext"]), 32)
	ck, e := edgemediacrypto.OpenMeshHPKE(rawPrivate, enc, []byte(MediaKeyWrapInfo), aadBytes, ciphertext)
	if e != nil || len(ck) != 16 || !keyWrapTimeValid(context, now) {
		clear(ck)
		return nil, ErrMediaKeyWrapInvalid
	}
	return ck, nil
}
