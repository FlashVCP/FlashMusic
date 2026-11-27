package goodpay

import (
	"context"
	"strings"
	"testing"
	"time"

	"netease-music-mygo/internal/vcp/identity"
)

func TestGoodPaySettlementFlow(t *testing.T) {
	id, err := identity.CreateNewIdentity()
	if err != nil {
		t.Fatalf("CreateNewIdentity failed: %v", err)
	}
	defer id.Destroy()

	client := NewClient("")

	// 1. Query initial balance
	bal, err := client.QueryEntitlementBalance(context.Background(), id.Address)
	if err != nil {
		t.Fatalf("QueryEntitlementBalance failed: %v", err)
	}
	if bal.TotalEarnedUnits != 0 || bal.RemainingUnits != 0 {
		t.Errorf("initial balance should be zero: %+v", bal)
	}

	// 2. Create and sign contribution proof (100 MB served, 200 packets)
	proof := &identity.ContributionProof{
		Workload:       "MEDIA_SEGMENT_CACHE",
		SessionID:      "sess-settle-001",
		BytesServed:    100 * 1024 * 1024, // 100 MB
		PacketsRelayed: 200,
		Timestamp:      time.Now().Unix(),
		Nonce:          "nonce-settle-1",
	}
	if err := identity.SignContribution(id, proof); err != nil {
		t.Fatalf("SignContribution failed: %v", err)
	}

	// 3. Submit proof to GoodPay
	res, err := client.SubmitContributionProof(context.Background(), id.PublicKey, proof)
	if err != nil {
		t.Fatalf("SubmitContributionProof failed: %v", err)
	}

	// Expected: 100 MB * 0.1 XFB = 10 XFB (10,000,000 units), 200 packets * 0.005 XFB = 1 XFB (1,000,000 units) -> Total 11 XFB (11,000,000 units)
	expectedUnits := int64(11_000_000)
	if res.XFBAwardedUnits != expectedUnits {
		t.Errorf("expected %d units, got %d", expectedUnits, res.XFBAwardedUnits)
	}

	// 4. Query updated balance
	bal, err = client.QueryEntitlementBalance(context.Background(), id.Address)
	if err != nil {
		t.Fatalf("QueryEntitlementBalance failed: %v", err)
	}
	if bal.RemainingUnits != expectedUnits {
		t.Errorf("remaining units %d != %d", bal.RemainingUnits, expectedUnits)
	}
	if bal.FormattedBalance != "11.0000 XFB" {
		t.Errorf("expected '11.0000 XFB', got '%s'", bal.FormattedBalance)
	}

	// 5. Anti-replay: submitting same proof again should fail
	_, err = client.SubmitContributionProof(context.Background(), id.PublicKey, proof)
	if err == nil {
		t.Fatalf("duplicate proof should be rejected by anti-replay")
	}

	// 6. Submit second proof (50 MB)
	proof2 := &identity.ContributionProof{
		Workload:       "MEDIA_SEGMENT_CACHE",
		SessionID:      "sess-settle-002",
		BytesServed:    50 * 1024 * 1024,
		PacketsRelayed: 0,
		Timestamp:      time.Now().Unix(),
		Nonce:          "nonce-settle-2",
	}
	if err := identity.SignContribution(id, proof2); err != nil {
		t.Fatal(err)
	}
	res2, err := client.SubmitContributionProof(context.Background(), id.PublicKey, proof2)
	if err != nil {
		t.Fatalf("Submit second proof failed: %v", err)
	}
	if res2.XFBAwardedUnits != 5_000_000 {
		t.Errorf("expected 5 XFB, got %d", res2.XFBAwardedUnits)
	}

	bal, _ = client.QueryEntitlementBalance(context.Background(), id.Address)
	if bal.FormattedBalance != "16.0000 XFB" {
		t.Errorf("expected '16.0000 XFB', got '%s'", bal.FormattedBalance)
	}

	// 7. Withdraw / Claim 6 XFB to on-chain vault
	claimAmount := int64(6_000_000)
	receipt, err := client.CreateClaimRequest(context.Background(), id, "0x1111111111111111111111111111111111111111", claimAmount)
	if err != nil {
		t.Fatalf("CreateClaimRequest failed: %v", err)
	}
	if receipt.Status != "CONFIRMED" || !strings.HasPrefix(receipt.TxHash, "0x") {
		t.Errorf("invalid claim receipt: %+v", receipt)
	}

	// 8. Verify balance after withdrawal (16 - 6 = 10 XFB remaining, 6 XFB claimed)
	bal, _ = client.QueryEntitlementBalance(context.Background(), id.Address)
	if bal.RemainingUnits != 10_000_000 {
		t.Errorf("expected 10 XFB remaining, got %d", bal.RemainingUnits)
	}
	if bal.ClaimedUnits != claimAmount {
		t.Errorf("expected 6 XFB claimed, got %d", bal.ClaimedUnits)
	}
	if bal.FormattedBalance != "10.0000 XFB" {
		t.Errorf("expected '10.0000 XFB', got '%s'", bal.FormattedBalance)
	}

	// 9. Overdraft claim should fail
	_, err = client.CreateClaimRequest(context.Background(), id, "0x1111111111111111111111111111111111111111", 20_000_000)
	if err == nil {
		t.Fatalf("overdraft claim should fail")
	}

	// 10. Malformed vault address should fail
	_, err = client.CreateClaimRequest(context.Background(), id, "invalid-vault-address", 1_000_000)
	if err == nil {
		t.Fatalf("invalid vault address should fail")
	}
}

func TestCalculateXFBAwardOverflowDefense(t *testing.T) {
	// 1. Extreme 100 TB traffic: 100 * 1024 * 1024 * 1024 * 1024 bytes
	var tb100 int64 = 100 * 1024 * 1024 * 1024 * 1024
	award := CalculateXFBAward(tb100, 1_000_000)
	if award <= 0 {
		t.Fatalf("CalculateXFBAward overflowed to negative or zero: %d", award)
	}

	// 2. Extreme 10 PB traffic: must not panic or overflow
	var pb10 int64 = 10 * 1024 * 1024 * 1024 * 1024 * 1024
	awardPB := CalculateXFBAward(pb10, 0)
	if awardPB <= 0 {
		t.Fatalf("CalculateXFBAward for 10PB overflowed: %d", awardPB)
	}
}

func TestSettlementTimeWindowDefense(t *testing.T) {
	id, err := identity.CreateNewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	defer id.Destroy()

	client := NewClient("")

	// 1. Stale proof (3 hours ago)
	staleProof := &identity.ContributionProof{
		Workload:       "MEDIA_SEGMENT_CACHE",
		SessionID:      "sess-stale",
		BytesServed:    1024 * 1024,
		PacketsRelayed: 10,
		Timestamp:      time.Now().Unix() - 10800, // 3 hours ago
		Nonce:          "stale-nonce",
	}
	_ = identity.SignContribution(id, staleProof)
	_, err = client.SubmitContributionProof(context.Background(), id.PublicKey, staleProof)
	if err == nil {
		t.Fatalf("stale proof (3 hours old) must be rejected by settlement time window")
	}

	// 2. Future proof (1 hour in future)
	futureProof := &identity.ContributionProof{
		Workload:       "MEDIA_SEGMENT_CACHE",
		SessionID:      "sess-future",
		BytesServed:    1024 * 1024,
		PacketsRelayed: 10,
		Timestamp:      time.Now().Unix() + 3600, // 1 hour in future
		Nonce:          "future-nonce",
	}
	_ = identity.SignContribution(id, futureProof)
	_, err = client.SubmitContributionProof(context.Background(), id.PublicKey, futureProof)
	if err == nil {
		t.Fatalf("future proof must be rejected by settlement time window")
	}
}

func TestFormatXFB(t *testing.T) {
	cases := []struct {
		units    int64
		expected string
	}{
		{0, "0.0000 XFB"},
		{1_000_000, "1.0000 XFB"},
		{500_000, "0.5000 XFB"},
		{123_456_789, "123.4567 XFB"},
	}
	for _, tc := range cases {
		got := FormatXFB(tc.units, DefaultAmountScale)
		if got != tc.expected {
			t.Errorf("FormatXFB(%d) = %s, expected %s", tc.units, got, tc.expected)
		}
	}
}
