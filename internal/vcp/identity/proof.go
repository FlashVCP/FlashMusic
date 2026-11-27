package identity

import (
	"crypto/ecdsa"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// ContributionProof represents a signed proof of work/contribution for FlashMusic DePIN node.
// This receipt is verified by Cloud Hub and ingested into GoodPay Ledger for XFB distribution.
type ContributionProof struct {
	NodeAddress    string `json:"node_address"`    // Beneficiary 0x...
	Workload       string `json:"workload"`        // MEDIA_SEGMENT_CACHE or MEDIA_LIVEKIT
	SessionID      string `json:"session_id"`      // Unique active session identifier
	BytesServed    int64  `json:"bytes_served"`    // Outbound cache or media bytes
	PacketsRelayed int64  `json:"packets_relayed"` // Number of packets relayed/transcoded
	Timestamp      int64  `json:"timestamp"`      // Unix epoch timestamp (seconds)
	Nonce          string `json:"nonce"`          // Random anti-replay nonce
	Signature      string `json:"signature"`      // 65-byte hex signature (0x...)
}

// Digest computes the deterministic EIP-191 personal message hash of the contribution payload.
func (p *ContributionProof) Digest() []byte {
	// Canonical payload representation with delimiter sanitization
	raw := fmt.Sprintf("flashvcp:contribution:v1|node:%s|workload:%s|session:%s|bytes:%d|packets:%d|ts:%d|nonce:%s",
		strings.ToLower(strings.TrimSpace(p.NodeAddress)),
		sanitizeField(p.Workload),
		sanitizeField(p.SessionID),
		p.BytesServed,
		p.PacketsRelayed,
		p.Timestamp,
		sanitizeField(p.Nonce))

	innerHash := Keccak256([]byte(raw))

	// EIP-191 prefix: "\x19Ethereum Signed Message:\n32" + 32-byte hash
	prefix := fmt.Sprintf("\x19Ethereum Signed Message:\n%d", len(innerHash))
	return Keccak256(append([]byte(prefix), innerHash...))
}

// SignContribution calculates the cryptographic proof digest and signs it with the identity's private key.
func SignContribution(id *Identity, p *ContributionProof) error {
	if id == nil || len(id.PrivateKey) != 32 {
		return errors.New("cannot sign with nil or invalid identity")
	}
	if p == nil {
		return errors.New("proof is nil")
	}
	if p.BytesServed < 0 || p.PacketsRelayed < 0 {
		return errors.New("contribution metrics cannot be negative")
	}

	p.NodeAddress = id.Address
	if p.Timestamp <= 0 {
		p.Timestamp = time.Now().Unix()
	}
	if p.Nonce == "" {
		p.Nonce = hex.EncodeToString(Keccak256([]byte(fmt.Sprintf("%d-%s", p.Timestamp, p.SessionID))))[:16]
	}

	digest := p.Digest()
	sigBytes, err := id.SignHash(digest)
	if err != nil {
		return fmt.Errorf("sign contribution digest failed: %w", err)
	}

	p.Signature = "0x" + hex.EncodeToString(sigBytes)
	return nil
}

// VerifyContribution verifies whether the contribution proof's signature matches the public key and node address.
func VerifyContribution(pubKeyBytes []byte, p *ContributionProof) (bool, error) {
	if p == nil || p.Signature == "" {
		return false, errors.New("invalid or empty proof signature")
	}
	if p.BytesServed < 0 || p.PacketsRelayed < 0 {
		return false, errors.New("negative contribution metrics rejected")
	}
	if p.Timestamp <= 0 {
		return false, errors.New("invalid non-positive contribution timestamp")
	}
	if strings.TrimSpace(p.SessionID) == "" {
		return false, errors.New("empty session id in contribution proof")
	}

	expectedAddr, err := PublicKeyToAddress(pubKeyBytes)
	if err != nil {
		return false, fmt.Errorf("derive address from pubkey failed: %w", err)
	}
	if !strings.EqualFold(expectedAddr, p.NodeAddress) {
		return false, errors.New("proof node address does not match public key")
	}

	sigHex := strings.TrimPrefix(p.Signature, "0x")
	sigBytes, err := hex.DecodeString(sigHex)
	if err != nil || len(sigBytes) != 65 {
		return false, errors.New("invalid 65-byte hex signature")
	}

	r := new(big.Int).SetBytes(sigBytes[:32])
	s := new(big.Int).SetBytes(sigBytes[32:64])

	// EIP-2 / Low-S check
	halfN := new(big.Int).Rsh(theCurve.params.N, 1)
	if r.Sign() <= 0 || r.Cmp(theCurve.params.N) >= 0 || s.Sign() <= 0 || s.Cmp(halfN) > 0 {
		return false, errors.New("signature (r, s) out of canonical EIP-2 range")
	}

	// Public key coordinates
	var pubX, pubY *big.Int
	if len(pubKeyBytes) == 65 && pubKeyBytes[0] == 0x04 {
		pubX = new(big.Int).SetBytes(pubKeyBytes[1:33])
		pubY = new(big.Int).SetBytes(pubKeyBytes[33:65])
	} else if len(pubKeyBytes) == 64 {
		pubX = new(big.Int).SetBytes(pubKeyBytes[:32])
		pubY = new(big.Int).SetBytes(pubKeyBytes[32:64])
	} else {
		return false, errors.New("invalid public key length")
	}

	if !theCurve.IsOnCurve(pubX, pubY) {
		return false, errors.New("public key point is not on secp256k1 curve")
	}

	ecdsaPub := &ecdsa.PublicKey{
		Curve: theCurve,
		X:     pubX,
		Y:     pubY,
	}

	digest := p.Digest()
	return ecdsa.Verify(ecdsaPub, digest, r, s), nil
}
