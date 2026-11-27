package identity

import (
	"crypto/ecdsa"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// AuthChallenge represents a server-issued challenge for node authentication.
type AuthChallenge struct {
	ChallengeID string `json:"challenge_id"`
	NodeAddress string `json:"node_address"`
	Workload    string `json:"workload"`
	Timestamp   int64  `json:"timestamp"`
	Nonce       string `json:"nonce"`
	Domain      string `json:"domain"`
}

// AuthResponse represents the client node's signed challenge response.
type AuthResponse struct {
	ChallengeID string `json:"challenge_id"`
	NodeAddress string `json:"node_address"`
	Signature   string `json:"signature"`  // 0x... 65-byte hex
	PublicKey   string `json:"public_key"` // 0x... 65-byte uncompressed hex
}

func sanitizeField(s string) string {
	s = strings.ReplaceAll(s, "|", "_")
	s = strings.ReplaceAll(s, "\n", "_")
	s = strings.ReplaceAll(s, "\r", "_")
	return s
}

// Digest computes the canonical EIP-191 personal message hash of the challenge.
func (c *AuthChallenge) Digest() []byte {
	domain := c.Domain
	if domain == "" {
		domain = "flashvcp:node:auth:v1"
	}
	raw := fmt.Sprintf("%s|challenge:%s|node:%s|workload:%s|ts:%d|nonce:%s",
		sanitizeField(domain),
		sanitizeField(c.ChallengeID),
		strings.ToLower(strings.TrimSpace(c.NodeAddress)),
		sanitizeField(c.Workload),
		c.Timestamp,
		sanitizeField(c.Nonce))

	innerHash := Keccak256([]byte(raw))
	prefix := fmt.Sprintf("\x19Ethereum Signed Message:\n%d", len(innerHash))
	return Keccak256(append([]byte(prefix), innerHash...))
}

// CreateChallenge generates a cryptographically secure authentication challenge for a given node.
func CreateChallenge(nodeAddress, workload string) (*AuthChallenge, error) {
	if !strings.HasPrefix(nodeAddress, "0x") || len(nodeAddress) != 42 {
		return nil, errors.New("invalid ethereum node address format")
	}

	var nonceBuf [16]byte
	if _, err := rand.Read(nonceBuf[:]); err != nil {
		return nil, fmt.Errorf("failed to generate random nonce: %w", err)
	}

	var challengeIDBuf [16]byte
	if _, err := rand.Read(challengeIDBuf[:]); err != nil {
		return nil, fmt.Errorf("failed to generate random challenge id: %w", err)
	}

	return &AuthChallenge{
		ChallengeID: "auth-" + hex.EncodeToString(challengeIDBuf[:]),
		NodeAddress: nodeAddress,
		Workload:    workload,
		Timestamp:   time.Now().Unix(),
		Nonce:       hex.EncodeToString(nonceBuf[:]),
		Domain:      "flashvcp:node:auth:v1",
	}, nil
}

// SignChallenge signs an authentication challenge using the node's private key.
func SignChallenge(id *Identity, challenge *AuthChallenge) (*AuthResponse, error) {
	if id == nil || len(id.PrivateKey) != 32 {
		return nil, errors.New("cannot sign challenge with nil or invalid identity")
	}
	if challenge == nil {
		return nil, errors.New("challenge is nil")
	}
	if !strings.EqualFold(id.Address, challenge.NodeAddress) {
		return nil, fmt.Errorf("identity address %s does not match challenge address %s", id.Address, challenge.NodeAddress)
	}

	digest := challenge.Digest()
	sigBytes, err := id.SignHash(digest)
	if err != nil {
		return nil, fmt.Errorf("sign challenge failed: %w", err)
	}

	return &AuthResponse{
		ChallengeID: challenge.ChallengeID,
		NodeAddress: id.Address,
		Signature:   "0x" + hex.EncodeToString(sigBytes),
		PublicKey:   "0x" + hex.EncodeToString(id.PublicKey),
	}, nil
}

// VerifyChallenge verifies whether an authentication response is valid and signed by the node address owner.
func VerifyChallenge(resp *AuthResponse, challenge *AuthChallenge) (bool, error) {
	if resp == nil || challenge == nil {
		return false, errors.New("response or challenge is nil")
	}
	if strings.TrimSpace(challenge.ChallengeID) == "" || strings.TrimSpace(challenge.Nonce) == "" {
		return false, errors.New("challenge contains empty id or nonce")
	}
	if challenge.Timestamp <= 0 {
		return false, errors.New("invalid non-positive challenge timestamp")
	}
	if resp.ChallengeID != challenge.ChallengeID {
		return false, errors.New("challenge id mismatch")
	}
	if !strings.EqualFold(resp.NodeAddress, challenge.NodeAddress) {
		return false, errors.New("node address mismatch")
	}

	// 1. Time drift check (allowed +/- 5 minutes)
	now := time.Now().Unix()
	if challenge.Timestamp < now-300 || challenge.Timestamp > now+300 {
		return false, errors.New("challenge expired or timestamp in the future")
	}

	// 2. Decode public key
	pubHex := strings.TrimPrefix(resp.PublicKey, "0x")
	pubBytes, err := hex.DecodeString(pubHex)
	if err != nil || len(pubBytes) != 65 || pubBytes[0] != 0x04 {
		return false, errors.New("invalid uncompressed 65-byte public key")
	}

	// 3. Derive address from public key and match
	derivedAddr, err := PublicKeyToAddress(pubBytes)
	if err != nil {
		return false, fmt.Errorf("failed to derive address: %w", err)
	}
	if !strings.EqualFold(derivedAddr, challenge.NodeAddress) {
		return false, errors.New("public key does not derive into challenge node address")
	}

	// 4. Decode signature
	sigHex := strings.TrimPrefix(resp.Signature, "0x")
	sigBytes, err := hex.DecodeString(sigHex)
	if err != nil || len(sigBytes) != 65 {
		return false, errors.New("invalid 65-byte signature")
	}

	r := new(big.Int).SetBytes(sigBytes[:32])
	s := new(big.Int).SetBytes(sigBytes[32:64])

	// EIP-2 / Low-S check: s must be in [1, N/2]
	halfN := new(big.Int).Rsh(theCurve.params.N, 1)
	if r.Sign() <= 0 || r.Cmp(theCurve.params.N) >= 0 || s.Sign() <= 0 || s.Cmp(halfN) > 0 {
		return false, errors.New("signature (r, s) out of canonical EIP-2 range")
	}

	pubX := new(big.Int).SetBytes(pubBytes[1:33])
	pubY := new(big.Int).SetBytes(pubBytes[33:65])

	if !theCurve.IsOnCurve(pubX, pubY) {
		return false, errors.New("public key point is not on secp256k1 curve")
	}

	ecdsaPub := &ecdsa.PublicKey{
		Curve: theCurve,
		X:     pubX,
		Y:     pubY,
	}

	digest := challenge.Digest()
	return ecdsa.Verify(ecdsaPub, digest, r, s), nil
}
