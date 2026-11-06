package edgemedia

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
)

var ErrMeshNodeControlInvalid = errors.New("MESH_NODE_CONTROL_INVALID")

type MeshNodeControlInput struct {
	RequestID, IdempotencyKey, NodeID, CredentialID, BootID   string
	Sequence, ExpectedVersion, AuthorityDomainID, RegionEpoch string
	Environment, Audience                                     string
	AllowProduction                                           bool
}

func BuildMeshNodeControl(operation string, input MeshNodeControlInput, privateKey ed25519.PrivateKey) (map[string]any, error) {
	if operation != "hello" && operation != "heartbeat" || len(privateKey) != ed25519.PrivateKeySize || !meshRefs(map[string]any{"requestId": input.RequestID, "idempotencyKey": input.IdempotencyKey, "nodeId": input.NodeID, "credentialId": input.CredentialID, "bootId": input.BootID, "authorityDomainId": input.AuthorityDomainID, "environment": input.Environment, "audience": input.Audience}, "requestId", "idempotencyKey", "nodeId", "credentialId", "bootId", "authorityDomainId", "environment", "audience") || !meshCounterValid(input.Sequence, true) || !meshCounterValid(input.ExpectedVersion, true) || !meshCounterValid(input.RegionEpoch, true) || input.Audience != "flashmate-edge-control" || (input.Environment == "production" && !input.AllowProduction) {
		return nil, ErrMeshNodeControlInvalid
	}
	request := map[string]any{"protocolVersion": "1.0", "requestId": input.RequestID, "idempotencyKey": input.IdempotencyKey, "nodeId": input.NodeID, "credentialId": input.CredentialID, "bootId": input.BootID, "sequence": input.Sequence, "expectedVersion": input.ExpectedVersion, "authorityDomainId": input.AuthorityDomainID, "regionEpoch": input.RegionEpoch, "environment": input.Environment, "audience": input.Audience, "data": map[string]any{}}
	canonical := canonicalMeshControl(operation, request)
	request["signature"] = base64.RawURLEncoding.EncodeToString(ed25519.Sign(privateKey, []byte(canonical)))
	return request, nil
}

func VerifyMeshNodeControlSignature(operation string, request map[string]any, publicKey ed25519.PublicKey) bool {
	if operation != "hello" && operation != "heartbeat" || len(publicKey) != ed25519.PublicKeySize || request == nil || request["signature"] == nil {
		return false
	}
	signature, ok := request["signature"].(string)
	if !ok || len(signature) != (ed25519.SignatureSize*8+5)/6 {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(signature)
	if err != nil || len(raw) != ed25519.SignatureSize || base64.RawURLEncoding.EncodeToString(raw) != signature {
		return false
	}
	return ed25519.Verify(publicKey, []byte(canonicalMeshControl(operation, request)), raw)
}

func canonicalMeshControl(operation string, request map[string]any) string {
	values := []any{"flashmate-edge-control", operation}
	for _, field := range []string{"protocolVersion", "requestId", "idempotencyKey", "nodeId", "credentialId", "bootId", "sequence", "expectedVersion", "authorityDomainId", "regionEpoch", "environment", "audience"} {
		values = append(values, request[field])
	}
	values = append(values, request["data"])
	raw, _ := json.Marshal(values)
	return string(raw)
}
