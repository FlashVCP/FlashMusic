package identity

import (
	"encoding/hex"
	"math/big"
	"testing"
	"time"
)

func TestChallengeResponseFlow(t *testing.T) {
	id, err := CreateNewIdentity()
	if err != nil {
		t.Fatalf("CreateNewIdentity failed: %v", err)
	}
	defer id.Destroy()

	// 1. Server creates challenge
	challenge, err := CreateChallenge(id.Address, "MEDIA_SEGMENT_CACHE")
	if err != nil {
		t.Fatalf("CreateChallenge failed: %v", err)
	}

	if challenge.NodeAddress != id.Address {
		t.Errorf("expected node address %s, got %s", id.Address, challenge.NodeAddress)
	}

	// 2. Client signs challenge
	resp, err := SignChallenge(id, challenge)
	if err != nil {
		t.Fatalf("SignChallenge failed: %v", err)
	}

	if resp.ChallengeID != challenge.ChallengeID {
		t.Errorf("expected challenge ID %s, got %s", challenge.ChallengeID, resp.ChallengeID)
	}

	// 3. Server verifies authentic response
	valid, err := VerifyChallenge(resp, challenge)
	if err != nil {
		t.Fatalf("VerifyChallenge failed with error: %v", err)
	}
	if !valid {
		t.Fatalf("expected challenge response to be valid, got false")
	}

	// 4. Tampered challenge replay attack (tamper nonce)
	tamperedChallenge := *challenge
	tamperedChallenge.Nonce = "tampered-random-nonce"
	valid, err = VerifyChallenge(resp, &tamperedChallenge)
	if err != nil {
		t.Fatalf("expected verify return false, got error: %v", err)
	}
	if valid {
		t.Fatalf("tampered challenge should fail verification")
	}

	// 5. Expired challenge
	expiredChallenge := *challenge
	expiredChallenge.Timestamp = time.Now().Unix() - 600 // 10 minutes ago
	_, err = VerifyChallenge(resp, &expiredChallenge)
	if err == nil {
		t.Fatalf("expired challenge should be rejected")
	}

	// 6. Impersonation attack (wrong identity signing)
	attacker, err := CreateNewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	defer attacker.Destroy()

	_, err = SignChallenge(attacker, challenge)
	if err == nil {
		t.Fatalf("attacker should not be able to sign challenge for another node address")
	}

	// 7. Signature Malleability Attack (EIP-2 Low-S defense)
	sigHex := resp.Signature[2:]
	rBytes, _ := hex.DecodeString(sigHex[:64])
	sBytes, _ := hex.DecodeString(sigHex[64:128])
	r := new(big.Int).SetBytes(rBytes)
	s := new(big.Int).SetBytes(sBytes)

	// Invert s: highS = N - s
	highS := new(big.Int).Sub(theCurve.params.N, s)
	malleableSig := make([]byte, 65)
	r.FillBytes(malleableSig[:32])
	highS.FillBytes(malleableSig[32:64])
	malleableSig[64] = 0

	malleableResp := *resp
	malleableResp.Signature = "0x" + hex.EncodeToString(malleableSig)

	valid, err = VerifyChallenge(&malleableResp, challenge)
	if valid || err == nil {
		t.Fatalf("malleable signature with high-S must be rejected by EIP-2 check")
	}

	// 8. Invalid curve point attack
	invalidPubResp := *resp
	// Change public key so it is not on secp256k1 curve
	badPub := make([]byte, 65)
	copy(badPub, id.PublicKey)
	badPub[10] ^= 0xff
	invalidPubResp.PublicKey = "0x" + hex.EncodeToString(badPub)
	valid, err = VerifyChallenge(&invalidPubResp, challenge)
	if valid || err == nil {
		t.Fatalf("invalid curve point should be rejected")
	}
}
