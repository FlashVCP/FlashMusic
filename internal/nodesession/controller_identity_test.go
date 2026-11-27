package nodesession

import (
	"testing"

	"netease-music-mygo/internal/vcp/identity"
)

func TestControllerApplyWithIdentityChallengeResponse(t *testing.T) {
	id, err := identity.CreateNewIdentity()
	if err != nil {
		t.Fatalf("CreateNewIdentity failed: %v", err)
	}
	defer id.Destroy()

	c, a := testController(t, "APPROVED")
	a.unbound = true

	// 1. Apply with sovereign identity, agent handles challenge-response
	if err := c.ApplyWithIdentity(t.Context(), id, SegmentCache); err != nil {
		t.Fatalf("ApplyWithIdentity failed: %v", err)
	}

	st := c.Status()
	if !st.IdentityBound {
		t.Errorf("expected IdentityBound to be true")
	}
	if st.NodeAddress != id.Address {
		t.Errorf("expected NodeAddress %s, got %s", id.Address, st.NodeAddress)
	}
	if !a.authChallenged {
		t.Errorf("expected agent auth_challenge to be called")
	}
	if !a.authVerified {
		t.Errorf("expected agent auth_verify to be called")
	}
	if !a.created {
		t.Errorf("expected agent create to be called")
	}
	if !a.registered {
		t.Errorf("expected agent register to be called")
	}

	// 2. Start sharing and verify identity retention in status
	if err := c.Start(t.Context()); err != nil {
		t.Fatalf("Start sharing failed: %v", err)
	}

	sharingSt := c.Status()
	if sharingSt.Stage != "SHARING" {
		t.Errorf("expected stage SHARING, got %s", sharingSt.Stage)
	}
	if sharingSt.NodeAddress != id.Address || !sharingSt.IdentityBound {
		t.Errorf("sharing status lost node identity: %+v", sharingSt)
	}

	// 3. Generate Contribution Proof with bound identity
	proof, err := c.GenerateContributionProof(10485760, 256)
	if err != nil {
		t.Fatalf("GenerateContributionProof failed: %v", err)
	}
	if proof.NodeAddress != id.Address {
		t.Errorf("proof node address %s mismatch with %s", proof.NodeAddress, id.Address)
	}
	if proof.BytesServed != 10485760 || proof.PacketsRelayed != 256 {
		t.Errorf("proof metrics mismatch: %+v", proof)
	}

	// 4. Verify cryptographic signature of the proof
	valid, err := identity.VerifyContribution(id.PublicKey, proof)
	if err != nil || !valid {
		t.Fatalf("cryptographic verification failed: %v, valid=%v", err, valid)
	}

	// 5. Tampered proof rejection
	tampered := *proof
	tampered.BytesServed = 999999999
	valid, err = identity.VerifyContribution(id.PublicKey, &tampered)
	if err != nil {
		t.Fatalf("verify error: %v", err)
	}
	if valid {
		t.Errorf("tampered contribution proof should be rejected")
	}

	// 6. Negative metrics rejection
	if _, err := c.GenerateContributionProof(-1024, 10); err == nil {
		t.Errorf("expected negative bytesServed to be rejected")
	}

	// 7. Stop sharing and verify proof cannot be generated when not sharing
	if err := c.Stop(t.Context()); err != nil {
		t.Fatalf("Stop sharing failed: %v", err)
	}
	if _, err := c.GenerateContributionProof(1024, 10); err == nil {
		t.Errorf("expected proof generation to fail when not in SHARING session")
	}
}

func TestControllerApplyWithIdentityFallbackLogin(t *testing.T) {
	id, err := identity.CreateNewIdentity()
	if err != nil {
		t.Fatalf("CreateNewIdentity failed: %v", err)
	}
	defer id.Destroy()

	c, a := testController(t, "APPROVED")
	a.unbound = true
	a.disableChallenge = true // Agent does not support challenge, falls back to legacy login

	if err := c.ApplyWithIdentity(t.Context(), id, SegmentCache); err != nil {
		t.Fatalf("ApplyWithIdentity fallback failed: %v", err)
	}

	st := c.Status()
	if !st.IdentityBound || st.NodeAddress != id.Address {
		t.Errorf("status identity mismatch: %+v", st)
	}
	if !a.login {
		t.Errorf("expected fallback login to be called")
	}
	if a.authVerified {
		t.Errorf("auth_verify should not have been called when challenge disabled")
	}
}
