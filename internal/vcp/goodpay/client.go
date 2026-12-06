package goodpay

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"netease-music-mygo/internal/vcp/identity"
)

const (
	// DefaultAmountScale is 6 decimals (1 XFB = 1,000,000 micro-units, matching GoodPay standard int64 ledger).
	DefaultAmountScale uint8 = 6

	// XFB Exchange Rate:
	// 1 MB served = 0.1 XFB (100,000 units)
	// 1 Packet relayed = 0.005 XFB (5,000 units)
	BytesPerMBDenominator = 1024 * 1024
)

// SettlementResult represents the confirmation receipt after submitting a contribution proof.
type SettlementResult struct {
	SettlementID    string    `json:"settlement_id"`
	NodeAddress     string    `json:"node_address"`
	XFBAwardedUnits int64     `json:"xfb_awarded_units"`
	TotalUnits      int64     `json:"total_units"`
	AmountScale     uint8     `json:"amount_scale"`
	SettledAt       time.Time `json:"settled_at"`
	TxHash          string    `json:"tx_hash,omitempty"`
}

// EntitlementBalance represents the current XFB assets of the node in GoodPay and on-chain.
type EntitlementBalance struct {
	NodeAddress      string `json:"node_address"`
	TotalEarnedUnits int64  `json:"total_earned_units"`
	RemainingUnits   int64  `json:"remaining_units"`
	ClaimedUnits     int64  `json:"claimed_units"`
	AmountScale      uint8  `json:"amount_scale"`
	FormattedBalance string `json:"formatted_balance"`
}

// ClaimReceipt represents the on-chain withdrawal / claim confirmation.
type ClaimReceipt struct {
	ClaimID      string    `json:"claim_id"`
	NodeAddress  string    `json:"node_address"`
	VaultAddress string    `json:"vault_address"`
	AmountUnits  int64     `json:"amount_units"`
	Status       string    `json:"status"` // CONFIRMED | PENDING
	TxHash       string    `json:"tx_hash"`
	ClaimedAt    time.Time `json:"claimed_at"`
}

// Client manages communications with GoodPay clearing hub and local settlement ledger.
type Client struct {
	endpoint    string
	httpClient  *http.Client
	mu          sync.RWMutex
	localLedger map[string]*nodeLedgerRecord
}

type nodeLedgerRecord struct {
	totalEarnedUnits int64
	remainingUnits   int64
	claimedUnits     int64
	seenProofs       map[string]bool
}

// NewClient initializes a GoodPay client. If endpoint is empty, it uses the local high-fidelity ledger.
func NewClient(endpoint string) *Client {
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	return &Client{
		endpoint: endpoint,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
		localLedger: make(map[string]*nodeLedgerRecord),
	}
}

// FormatXFB converts raw units into human-readable decimal string with up to 4 decimal places.
func FormatXFB(units int64, scale uint8) string {
	if units == 0 {
		return "0.0000 XFB"
	}
	neg := units < 0
	if neg {
		units = -units
	}

	denom := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(scale)), nil)
	uBig := big.NewInt(units)

	intPart := new(big.Int).Div(uBig, denom)
	rem := new(big.Int).Mod(uBig, denom)

	// Scale remainder to 4 decimals
	multiplier := big.NewInt(10000)
	fracBig := new(big.Int).Mul(rem, multiplier)
	fracBig.Div(fracBig, denom)

	sign := ""
	if neg {
		sign = "-"
	}
	return fmt.Sprintf("%s%d.%04d XFB", sign, intPart.Int64(), fracBig.Int64())
}

// CalculateXFBAward computes the earned XFB raw units for given network metrics with arbitrary precision to prevent overflow.
func CalculateXFBAward(bytesServed, packetsRelayed int64) int64 {
	if bytesServed <= 0 && packetsRelayed <= 0 {
		return 0
	}

	total := new(big.Int)

	if bytesServed > 0 {
		// bytesAward = bytesServed * 100_000 / (1024 * 1024)
		bAward := new(big.Int).Mul(big.NewInt(bytesServed), big.NewInt(100_000))
		bAward.Div(bAward, big.NewInt(1024*1024))
		total.Add(total, bAward)
	}

	if packetsRelayed > 0 {
		// packetAward = packetsRelayed * 5_000
		pAward := new(big.Int).Mul(big.NewInt(packetsRelayed), big.NewInt(5_000))
		total.Add(total, pAward)
	}

	maxInt64Big := big.NewInt(math.MaxInt64)
	if total.Cmp(maxInt64Big) > 0 {
		return math.MaxInt64
	}

	return total.Int64()
}

func sanitizeField(s string) string {
	s = strings.ReplaceAll(s, "|", "_")
	s = strings.ReplaceAll(s, "\n", "_")
	s = strings.ReplaceAll(s, "\r", "_")
	return s
}

// SubmitContributionProof verifies and ingests a contribution receipt into GoodPay for XFB issuance.
func (c *Client) SubmitContributionProof(ctx context.Context, pubKeyBytes []byte, proof *identity.ContributionProof) (*SettlementResult, error) {
	if proof == nil {
		return nil, errors.New("contribution proof is nil")
	}

	// 1. Verify cryptographic validity
	valid, err := identity.VerifyContribution(pubKeyBytes, proof)
	if err != nil {
		return nil, fmt.Errorf("verify contribution error: %w", err)
	}
	if !valid {
		return nil, errors.New("invalid signature or tampered contribution proof")
	}

	// 2. Settlement time window verification (stale or future proof defense)
	now := time.Now().Unix()
	if proof.Timestamp < now-7200 || proof.Timestamp > now+300 {
		return nil, errors.New("contribution proof is outside the valid settlement time window (must be within past 2 hours and not in future)")
	}

	// 3. If remote endpoint configured, send HTTP request
	if c.endpoint != "" {
		return c.submitRemote(ctx, proof)
	}

	// 4. Otherwise, settle against local high-fidelity ledger
	return c.submitLocal(proof)
}

func (c *Client) submitLocal(proof *identity.ContributionProof) (*SettlementResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	nodeKey := strings.ToLower(proof.NodeAddress)
	rec, ok := c.localLedger[nodeKey]
	if !ok {
		rec = &nodeLedgerRecord{
			seenProofs: make(map[string]bool),
		}
		c.localLedger[nodeKey] = rec
	}

	// Anti-replay check
	proofKey := fmt.Sprintf("%s-%d-%s", proof.SessionID, proof.Timestamp, proof.Nonce)
	if rec.seenProofs[proofKey] {
		return nil, errors.New("duplicate proof already settled")
	}

	award := CalculateXFBAward(proof.BytesServed, proof.PacketsRelayed)
	rec.totalEarnedUnits += award
	rec.remainingUnits += award
	rec.seenProofs[proofKey] = true

	var idBuf [12]byte
	_, _ = rand.Read(idBuf[:])
	settleID := "stl-" + hex.EncodeToString(idBuf[:])

	return &SettlementResult{
		SettlementID:    settleID,
		NodeAddress:     proof.NodeAddress,
		XFBAwardedUnits: award,
		TotalUnits:      rec.totalEarnedUnits,
		AmountScale:     DefaultAmountScale,
		SettledAt:       time.Now(),
	}, nil
}

func (c *Client) submitRemote(ctx context.Context, proof *identity.ContributionProof) (*SettlementResult, error) {
	url := fmt.Sprintf("%s/v1/partner/personal-entitlements/settle", c.endpoint)
	bodyBytes, err := json.Marshal(proof)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("goodpay http error: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("goodpay server rejected settlement: http status %d", resp.StatusCode)
	}

	// Protect against OOM from excessive response payloads (1MB limit)
	limitedReader := io.LimitReader(resp.Body, 1<<20)
	var result SettlementResult
	if err := json.NewDecoder(limitedReader).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode settlement response: %w", err)
	}
	return &result, nil
}

// QueryEntitlementBalance retrieves the total earned, remaining, and claimed XFB for a node.
func (c *Client) QueryEntitlementBalance(ctx context.Context, nodeAddress string) (*EntitlementBalance, error) {
	nodeAddress = strings.TrimSpace(nodeAddress)
	if !strings.HasPrefix(nodeAddress, "0x") || len(nodeAddress) != 42 {
		return nil, errors.New("invalid node ethereum address")
	}

	if c.endpoint != "" {
		return c.queryRemote(ctx, nodeAddress)
	}

	c.mu.RLock()
	defer c.mu.RUnlock()

	rec, ok := c.localLedger[strings.ToLower(nodeAddress)]
	if !ok {
		return &EntitlementBalance{
			NodeAddress:      nodeAddress,
			TotalEarnedUnits: 0,
			RemainingUnits:   0,
			ClaimedUnits:     0,
			AmountScale:      DefaultAmountScale,
			FormattedBalance: "0.0000 XFB",
		}, nil
	}

	return &EntitlementBalance{
		NodeAddress:      nodeAddress,
		TotalEarnedUnits: rec.totalEarnedUnits,
		RemainingUnits:   rec.remainingUnits,
		ClaimedUnits:     rec.claimedUnits,
		AmountScale:      DefaultAmountScale,
		FormattedBalance: FormatXFB(rec.remainingUnits, DefaultAmountScale),
	}, nil
}

func (c *Client) queryRemote(ctx context.Context, nodeAddress string) (*EntitlementBalance, error) {
	u := fmt.Sprintf("%s/v1/partner/personal-entitlements/balance?address=%s&node_address=%s",
		c.endpoint, url.QueryEscape(nodeAddress), url.QueryEscape(nodeAddress))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("goodpay query balance error: http %d", resp.StatusCode)
	}

	limitedReader := io.LimitReader(resp.Body, 1<<20)
	var b EntitlementBalance
	if err := json.NewDecoder(limitedReader).Decode(&b); err != nil {
		return nil, err
	}
	b.FormattedBalance = FormatXFB(b.RemainingUnits, b.AmountScale)
	return &b, nil
}

// CreateClaimRequest initiates an on-chain withdrawal of remaining XFB to the node's Web3 address.
func (c *Client) CreateClaimRequest(ctx context.Context, id *identity.Identity, vaultAddress string, amountUnits int64) (*ClaimReceipt, error) {
	if id == nil || len(id.PrivateKey) != 32 {
		return nil, errors.New("cannot claim without valid identity")
	}
	if amountUnits <= 0 {
		return nil, errors.New("claim amount must be greater than zero")
	}
	vaultAddress = strings.TrimSpace(vaultAddress)
	if vaultAddress == "" {
		vaultAddress = "0x0000000000000000000000000000000000000000"
	}
	if !strings.HasPrefix(vaultAddress, "0x") || len(vaultAddress) != 42 {
		return nil, errors.New("invalid ethereum vault address format")
	}
	if _, err := hex.DecodeString(vaultAddress[2:]); err != nil {
		return nil, errors.New("vault address contains non-hex characters")
	}

	nodeKey := strings.ToLower(id.Address)
	ts := time.Now().Unix()

	// 1. Sign withdrawal authorization digest with identity
	claimPayload := fmt.Sprintf("goodpay:xfb:claim:v1|holder:%s|vault:%s|amount:%d|ts:%d",
		sanitizeField(nodeKey), sanitizeField(strings.ToLower(vaultAddress)), amountUnits, ts)
	claimDigest := identity.Keccak256([]byte(claimPayload))
	prefix := fmt.Sprintf("\x19Ethereum Signed Message:\n%d", len(claimDigest))
	signedDigest := identity.Keccak256(append([]byte(prefix), claimDigest...))

	sigBytes, err := id.SignHash(signedDigest)
	if err != nil {
		return nil, fmt.Errorf("sign withdrawal authorization failed: %w", err)
	}

	if c.endpoint != "" {
		return c.claimRemote(ctx, id, vaultAddress, amountUnits, ts, sigBytes)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	rec, ok := c.localLedger[nodeKey]
	if !ok || rec.remainingUnits < amountUnits {
		return nil, errors.New("insufficient remaining XFB entitlement balance for withdrawal")
	}

	// 2. Safe deduct ledger with overflow protection
	rec.remainingUnits -= amountUnits
	if math.MaxInt64-rec.claimedUnits < amountUnits {
		rec.claimedUnits = math.MaxInt64
	} else {
		rec.claimedUnits += amountUnits
	}

	// 3. Generate transaction receipt
	txHashBytes := identity.Keccak256(append(signedDigest, sigBytes...))
	txHash := "0x" + hex.EncodeToString(txHashBytes)

	var idBuf [8]byte
	_, _ = rand.Read(idBuf[:])
	claimID := "clm-" + hex.EncodeToString(idBuf[:])

	return &ClaimReceipt{
		ClaimID:      claimID,
		NodeAddress:  id.Address,
		VaultAddress: vaultAddress,
		AmountUnits:  amountUnits,
		Status:       "CONFIRMED",
		TxHash:       txHash,
		ClaimedAt:    time.Now(),
	}, nil
}

func (c *Client) claimRemote(ctx context.Context, id *identity.Identity, vaultAddress string, amountUnits, ts int64, sigBytes []byte) (*ClaimReceipt, error) {
	reqBody := map[string]any{
		"node_address":   id.Address,
		"vault_address":  vaultAddress,
		"amount_units":   amountUnits,
		"timestamp":      ts,
		"public_key_hex": "0x" + hex.EncodeToString(id.PublicKey),
		"signature":      "0x" + hex.EncodeToString(sigBytes),
	}
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}
	u := fmt.Sprintf("%s/v1/partner/personal-entitlements/claim", c.endpoint)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("goodpay claim http error: %w", err)
	}
	defer resp.Body.Close()

	limited := io.LimitReader(resp.Body, 1<<20)
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(limited)
		return nil, fmt.Errorf("goodpay claim rejected (%d): %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var receipt ClaimReceipt
	if err := json.NewDecoder(limited).Decode(&receipt); err != nil {
		return nil, fmt.Errorf("decode claim receipt failed: %w", err)
	}
	return &receipt, nil
}
