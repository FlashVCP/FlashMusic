package identity

import (
	"encoding/hex"
	"math/big"
	"testing"
	"time"
)

func TestContributionProofSignAndVerify(t *testing.T) {
	id, err := CreateNewIdentity()
	if err != nil {
		t.Fatalf("CreateNewIdentity failed: %v", err)
	}
	defer id.Destroy()

	proof := &ContributionProof{
		Workload:       "MEDIA_SEGMENT_CACHE",
		SessionID:      "sess-node-test-999",
		BytesServed:    104857600, // 100 MB
		PacketsRelayed: 1500,
		Timestamp:      time.Now().Unix(),
		Nonce:          "a1b2c3d4e5f6",
	}

	// 1. Sign
	if err := SignContribution(id, proof); err != nil {
		t.Fatalf("SignContribution failed: %v", err)
	}
	if proof.Signature == "" {
		t.Fatalf("Signature is empty after signing")
	}
	if proof.NodeAddress != id.Address {
		t.Errorf("NodeAddress not set to identity address")
	}

	// 2. Verify with correct public key
	valid, err := VerifyContribution(id.PublicKey, proof)
	if err != nil {
		t.Fatalf("VerifyContribution error: %v", err)
	}
	if !valid {
		t.Errorf("Valid signature was rejected")
	}

	// 3. Tampered bytes must fail verification
	tamperedProof := *proof
	tamperedProof.BytesServed = 999999999 // Forged traffic
	valid, err = VerifyContribution(id.PublicKey, &tamperedProof)
	if err != nil {
		t.Fatalf("VerifyContribution error on tampered: %v", err)
	}
	if valid {
		t.Errorf("Tampered bytes should fail verification")
	}

	// 4. Mismatch address must fail
	mismatchedProof := *proof
	mismatchedProof.NodeAddress = "0x0000000000000000000000000000000000000001"
	_, err = VerifyContribution(id.PublicKey, &mismatchedProof)
	if err == nil {
		t.Errorf("Mismatched node address should error")
	}

	// 5. Negative metrics rejection
	negProof := *proof
	negProof.BytesServed = -1024
	if err := SignContribution(id, &negProof); err == nil {
		t.Errorf("SignContribution should reject negative bytes")
	}
	_, err = VerifyContribution(id.PublicKey, &negProof)
	if err == nil {
		t.Errorf("VerifyContribution should reject negative bytes")
	}

	// 6. Empty SessionID rejection
	emptySessionProof := *proof
	emptySessionProof.SessionID = "   "
	_, err = VerifyContribution(id.PublicKey, &emptySessionProof)
	if err == nil {
		t.Errorf("VerifyContribution should reject empty session id")
	}

	// 7. Signature Malleability Attack (EIP-2 Low-S defense)
	sigHex := proof.Signature[2:]
	rBytes, _ := hex.DecodeString(sigHex[:64])
	sBytes, _ := hex.DecodeString(sigHex[64:128])
	r := new(big.Int).SetBytes(rBytes)
	s := new(big.Int).SetBytes(sBytes)

	// High S: s' = N - s
	highS := new(big.Int).Sub(theCurve.params.N, s)
	malleableSig := make([]byte, 65)
	r.FillBytes(malleableSig[:32])
	highS.FillBytes(malleableSig[32:64])
	malleableSig[64] = 0

	malleableProof := *proof
	malleableProof.Signature = "0x" + hex.EncodeToString(malleableSig)

	valid, err = VerifyContribution(id.PublicKey, &malleableProof)
	if valid || err == nil {
		t.Errorf("malleable signature with high-S must be rejected by EIP-2 check")
	}
}
