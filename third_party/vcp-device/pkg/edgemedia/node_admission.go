package edgemedia

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
)

var ErrMeshAdmissionUnavailable = errors.New("MESH_ADMISSION_UNAVAILABLE")

// MeshAdmissionBundle is an authenticated, already-fetched admission bundle.
// The bytes must come from a trusted Cloud transport; this verifier does not
// establish transport identity or consume durable challenges.
type MeshAdmissionBundle struct {
	Grant, Status, Proof                            []byte
	GrantSignature, StatusSignature, ProofSignature string
	AuthorityPublicKey, DevicePublicKey             string
	ExpectedProof                                   []byte
	SessionID                                       string
	NowMs                                           float64
}

type MeshAdmissionResult struct {
	GrantID, NodeID, BootID, LeaseID, SessionID     string
	SessionRevocationVersion, NodeRevocationVersion string
	AuthorityDomainID, Environment, RegionEpoch     string
	State                                           string
}

func admissionKey(value string, size int) ([]byte, bool) {
	if len(value) != (size*8+5)/6 {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	return raw, err == nil && len(raw) == size && base64.RawURLEncoding.EncodeToString(raw) == value
}

func admissionSignature(publicKey string, signature string, canonical string) bool {
	key, ok := admissionKey(publicKey, ed25519.PublicKeySize)
	if !ok {
		return false
	}
	sig, ok := admissionKey(signature, ed25519.SignatureSize)
	return ok && ed25519.Verify(ed25519.PublicKey(key), []byte(canonical), sig)
}

func VerifyMeshAdmissionBundle(input MeshAdmissionBundle) (MeshAdmissionResult, error) {
	if len(input.Grant) == 0 || len(input.Status) == 0 || len(input.Proof) == 0 || len(input.ExpectedProof) == 0 || input.SessionID == "" {
		return MeshAdmissionResult{}, ErrMeshAdmissionUnavailable
	}
	grant, err := admissionObject(input.Grant)
	if err != nil || ValidateMeshNodeGrant(grant) != "" {
		return MeshAdmissionResult{}, ErrMeshAdmissionUnavailable
	}
	status, err := admissionObject(input.Status)
	if err != nil || ValidateMeshStatus(status) != "" {
		return MeshAdmissionResult{}, ErrMeshAdmissionUnavailable
	}
	grantCanonical, err := CanonicalMeshNodeGrant(input.Grant)
	if err != nil || !admissionSignature(input.AuthorityPublicKey, input.GrantSignature, grantCanonical) {
		return MeshAdmissionResult{}, ErrMeshAdmissionUnavailable
	}
	statusCanonical, err := CanonicalMeshStatus(input.Status)
	if err != nil || !admissionSignature(input.AuthorityPublicKey, input.StatusSignature, statusCanonical) {
		return MeshAdmissionResult{}, ErrMeshAdmissionUnavailable
	}
	if code := MatchMeshStatusToGrant(status, grant, input.SessionID, input.NowMs); code != "" {
		return MeshAdmissionResult{}, ErrMeshAdmissionUnavailable
	}
	proof, err := admissionObject(input.Proof)
	if err != nil || ValidateMeshRequestProof(proof) != "" {
		return MeshAdmissionResult{}, ErrMeshAdmissionUnavailable
	}
	proofCanonical, err := CanonicalMeshRequestProof(input.Proof)
	if err != nil || !VerifyMeshRequestProof(input.Proof, input.ProofSignature, input.DevicePublicKey, input.ExpectedProof, input.NowMs) {
		return MeshAdmissionResult{}, ErrMeshAdmissionUnavailable
	}
	grantDigest := sha256Hex([]byte(grantCanonical))
	for field, expected := range map[string]string{
		"authorityDomainId": text(grant["authorityDomainId"]), "environment": text(grant["environment"]), "regionEpoch": text(grant["regionEpoch"]),
		"sessionId": input.SessionID, "grantId": text(grant["grantId"]), "grantDigest": grantDigest, "leaseDigest": text(grant["leaseDigest"]),
		"nodeId": text(grant["nodeId"]), "bootId": text(grant["bootId"]), "leaseId": text(grant["leaseId"]),
	} {
		if text(proof[field]) != expected {
			return MeshAdmissionResult{}, ErrMeshAdmissionUnavailable
		}
	}
	_ = proofCanonical
	return MeshAdmissionResult{GrantID: text(grant["grantId"]), NodeID: text(grant["nodeId"]), BootID: text(grant["bootId"]), LeaseID: text(grant["leaseId"]), SessionID: input.SessionID, SessionRevocationVersion: text(status["sessionRevocationVersion"]), NodeRevocationVersion: text(status["nodeRevocationVersion"]), AuthorityDomainID: text(grant["authorityDomainId"]), Environment: text(grant["environment"]), RegionEpoch: text(grant["regionEpoch"]), State: text(status["state"])}, nil
}

func admissionObject(raw []byte) (map[string]any, error) {
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return value, nil
}

func sha256Hex(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}
