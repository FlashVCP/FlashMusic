package edgemedia

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
)

// The wire and canonical field order are owned by shared/media-request-proof.ts.
var meshRequestProofFields = []string{"protocol", "authorityDomainId", "environment", "regionEpoch", "sessionId", "grantId", "grantDigest", "leaseDigest", "nodeId", "bootId", "leaseId", "deviceKeyHash", "method", "cipherSha256", "nonce", "issuedAt", "expiresAt"}

func meshRawBase64URL(value string, size int) ([]byte, bool) {
	if len(value) != (size*8+5)/6 {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	return raw, err == nil && len(raw) == size && base64.RawURLEncoding.EncodeToString(raw) == value
}
func ValidateMeshRequestProof(m map[string]any) string {
	if m == nil {
		return "MESH_PROOF_INVALID"
	}
	if !exact(m, meshRequestProofFields) {
		return "MESH_PROOF_FIELDS"
	}
	if m["protocol"] != "mesh-request-proof-v1" || m["method"] != "GET" || !meshEnvironment(m["environment"]) || !meshCounterValid(m["regionEpoch"], false) || !meshRefs(m, "authorityDomainId", "sessionId", "grantId", "nodeId", "bootId", "leaseId") {
		return "MESH_PROOF_INVALID"
	}
	for _, f := range []string{"grantDigest", "leaseDigest", "deviceKeyHash", "cipherSha256"} {
		if !hex64.MatchString(text(m[f])) {
			return "MESH_PROOF_INVALID"
		}
	}
	if _, ok := meshRawBase64URL(text(m["nonce"]), 32); !ok {
		return "MESH_PROOF_INVALID"
	}
	start, a := publicationTime(m["issuedAt"])
	end, b := publicationTime(m["expiresAt"])
	if !a || !b || end.UnixMilli() <= start.UnixMilli() || end.UnixMilli()-start.UnixMilli() > MeshStatusMaxAge.Milliseconds() {
		return "MESH_PROOF_TIME"
	}
	return ""
}
func CanonicalMeshRequestProof(raw []byte) (string, error) {
	return canonicalMeshObject(raw, meshRequestProofFields, "flashmate.mesh.request-proof.v1", "MESH_PROOF_INVALID", ValidateMeshRequestProof)
}

// VerifyMeshRequestProof proves possession and exact challenge binding only.
// expectedProof MUST come from a server-persisted challenge built from verified
// v2/grant/status, never from the request. This is not replay protection or an
// authorization endpoint: consume the challenge and reserve whole-object budget
// atomically before sending bytes. No caller currently enables playback with it.
func VerifyMeshRequestProof(proof []byte, signature, devicePublicKey string, expectedProof []byte, nowMs float64) bool {
	if !meshNowValid(nowMs) {
		return false
	}
	canonical, err := CanonicalMeshRequestProof(proof)
	if err != nil {
		return false
	}
	expected, err := CanonicalMeshRequestProof(expectedProof)
	if err != nil || canonical != expected {
		return false
	}
	m, err := uniqueJSONObject(proof, 16*1024)
	if err != nil {
		return false
	}
	start, _ := publicationTime(m["issuedAt"])
	end, _ := publicationTime(m["expiresAt"])
	if nowMs < float64(start.UnixMilli()) || nowMs >= float64(end.UnixMilli()) {
		return false
	}
	key, ok := meshRawBase64URL(devicePublicKey, 32)
	if !ok {
		return false
	}
	sig, ok := meshRawBase64URL(signature, 64)
	if !ok {
		return false
	}
	hash := sha256.Sum256(key)
	if hex.EncodeToString(hash[:]) != m["deviceKeyHash"] {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(key), []byte(canonical), sig)
}
