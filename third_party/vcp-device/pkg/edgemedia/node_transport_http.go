package edgemedia

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var ErrEdgeNodeHTTPUnavailable = errors.New("EDGE_NODE_UNAVAILABLE")

type EdgeNodeHTTPError struct {
	Status    int
	Code      string
	Retryable bool
}

func (e *EdgeNodeHTTPError) Error() string { return e.Code }

type EdgeNodeHTTPClient struct {
	origin    string
	client    *http.Client
	transport *http.Transport
	now       func() time.Time
}

type EdgeNodeIdentity struct {
	NodeID         string `json:"nodeId"`
	IdentityID     string `json:"identityId"`
	KeyID          string `json:"keyId"`
	KeyAlgorithm   string `json:"keyAlgorithm"`
	KeyFingerprint string `json:"keyFingerprint"`
	State          string `json:"state"`
	Generation     string `json:"generation"`
	Version        string `json:"version"`
}

type EdgeNodeAttestationRequest struct {
	ChallengeID       string
	ApplicationID     string
	NodeID            string
	KeyID             string
	Nonce             []byte
	AttestationDigest string
}

type EdgeNodeSessionRequest struct {
	NodeID            string             `json:"nodeId"`
	BootID            string             `json:"bootId"`
	AuthorityCenterID string             `json:"authorityCenterId"`
	AuthorityEpoch    string             `json:"authorityEpoch"`
	RequestID         string             `json:"requestId"`
	IdempotencyKey    string             `json:"idempotencyKey"`
	HostContext       *HostSourceContext `json:"hostContext,omitempty"`
	HostContextDigest string             `json:"hostContextDigest,omitempty"`
}

type EdgeNodeSession struct {
	NodeID                   string             `json:"nodeId"`
	SessionID                string             `json:"sessionId"`
	BootID                   string             `json:"bootId"`
	Generation               string             `json:"generation"`
	AuthorityCenterID        string             `json:"authorityCenterId"`
	AuthorityEpoch           string             `json:"authorityEpoch"`
	State                    string             `json:"state"`
	SessionRevocationVersion string             `json:"sessionRevocationVersion"`
	IssuedAt                 string             `json:"issuedAt"`
	ExpiresAt                string             `json:"expiresAt"`
	HeartbeatDeadline        string             `json:"heartbeatDeadline"`
	HostContext              *HostSourceContext `json:"hostContext,omitempty"`
}

type EdgeNodeHeartbeatRequest struct {
	NodeID            string
	SessionID         string
	BootID            string
	Sequence          int64
	ObservedAt        string
	CapacitySnapshot  any
	AuthorityCenterID string
	AuthorityEpoch    string
	CapabilityDigest  string
	HostContext       *HostSourceContext
}

type EdgeNodeRuntime struct {
	NodeID            string             `json:"nodeId"`
	BootID            string             `json:"bootId"`
	SessionID         string             `json:"sessionId"`
	AuthorityCenterID string             `json:"authorityCenterId"`
	AuthorityEpoch    string             `json:"authorityEpoch"`
	State             string             `json:"state"`
	HeartbeatSequence string             `json:"heartbeatSequence"`
	Version           string             `json:"version"`
	HostContext       *HostSourceContext `json:"hostContext,omitempty"`
}

type EdgeNodeUsageWindowRequest struct {
	UsageID           string `json:"usageId"`
	IdempotencyKey    string `json:"idempotencyKey"`
	OperatorID        string `json:"operatorId"`
	NodeID            string `json:"nodeId"`
	SessionID         string `json:"sessionId"`
	Generation        string `json:"generation"`
	AuthorityDomainID string `json:"authorityDomainId"`
	RegionEpoch       string `json:"regionEpoch"`
	Sequence          int64  `json:"sequence"`
	StartedAt         string `json:"startedAt"`
	EndedAt           string `json:"endedAt"`
	Bytes             int64  `json:"bytes"`
}

type EdgeNodeUsageReceipt struct {
	UsageID        string `json:"usageId"`
	IdempotencyKey string `json:"idempotencyKey"`
	OperatorID     string `json:"operatorId"`
	NodeID         string `json:"nodeId"`
	SessionID      string `json:"sessionId"`
	Generation     string `json:"generation"`
	Sequence       int64  `json:"sequence"`
	Digest         string `json:"digest"`
	Status         string `json:"status"`
}

type EdgeNodeResourceBill struct {
	BillID         string `json:"billId"`
	UsageID        string `json:"usageId"`
	OperatorID     string `json:"operatorId"`
	NodeID         string `json:"nodeId"`
	Currency       string `json:"currency"`
	PricingVersion string `json:"pricingVersion"`
	AmountCents    int64  `json:"amountCents"`
	Status         string `json:"status"`
	Digest         string `json:"digest"`
}

type EdgeNodeUsageWindowResponse struct {
	Usage EdgeNodeUsageReceipt `json:"usage"`
	Bill  EdgeNodeResourceBill `json:"bill"`
}

type edgeNodeHeartbeatWire struct {
	NodeID            string             `json:"nodeId"`
	SessionID         string             `json:"sessionId"`
	BootID            string             `json:"bootId"`
	Sequence          int64              `json:"sequence"`
	ObservedAt        string             `json:"observedAt"`
	CapacitySnapshot  any                `json:"capacitySnapshot"`
	AuthorityCenterID string             `json:"authorityCenterId"`
	AuthorityEpoch    string             `json:"authorityEpoch"`
	CapabilityDigest  string             `json:"capabilityDigest"`
	HostContext       *HostSourceContext `json:"hostContext,omitempty"`
}

func NewEdgeNodeHTTPClient(origin string, roots *x509.CertPool) (*EdgeNodeHTTPClient, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Opaque != "" || u.RawPath != "" {
		return nil, ErrEdgeNodeHTTPUnavailable
	}
	if roots != nil {
		roots = roots.Clone()
	}
	transport := &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 5 * time.Second, IdleConnTimeout: 30 * time.Second, MaxIdleConns: 4, MaxIdleConnsPerHost: 4, DisableCompression: true}
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrEdgeNodeHTTPUnavailable }}
	return &EdgeNodeHTTPClient{origin: strings.TrimSuffix(origin, "/"), client: client, transport: transport, now: time.Now}, nil
}

// NewEdgeNodeHTTPClientForLocalDevelopment is an explicit loopback-only
// escape hatch for the local non-production harness. The normal constructor
// remains HTTPS-only; callers must never use this constructor for staging or
// production traffic.
func NewEdgeNodeHTTPClientForLocalDevelopment(origin string) (*EdgeNodeHTTPClient, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Hostname() == "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Opaque != "" || u.RawPath != "" {
		return nil, ErrEdgeNodeHTTPUnavailable
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return nil, ErrEdgeNodeHTTPUnavailable
	}
	transport := &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 5 * time.Second, IdleConnTimeout: 30 * time.Second, MaxIdleConns: 4, MaxIdleConnsPerHost: 4, DisableCompression: true}
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrEdgeNodeHTTPUnavailable }}
	return &EdgeNodeHTTPClient{origin: strings.TrimSuffix(origin, "/"), client: client, transport: transport, now: time.Now}, nil
}

func (c *EdgeNodeHTTPClient) CloseIdleConnections() {
	if c != nil && c.transport != nil {
		c.transport.CloseIdleConnections()
	}
}

func (c *EdgeNodeHTTPClient) Attest(ctx context.Context, input EdgeNodeAttestationRequest, privateKey ed25519.PrivateKey) (EdgeNodeIdentity, error) {
	if c == nil || len(privateKey) != ed25519.PrivateKeySize || len(input.Nonce) == 0 || input.ChallengeID == "" || input.ApplicationID == "" || input.NodeID == "" || input.KeyID == "" || input.AttestationDigest == "" {
		return EdgeNodeIdentity{}, ErrEdgeNodeHTTPUnavailable
	}
	publicKey := privateKey.Public().(ed25519.PublicKey)
	keySum := sha256.Sum256(publicKey)
	nonceSum := sha256.Sum256(input.Nonce)
	canonical, err := CanonicalEdgeAttestation(EdgeAttestationEnvelope{ChallengeID: input.ChallengeID, ApplicationID: input.ApplicationID, NodeID: input.NodeID, KeyID: input.KeyID, PublicKeyDigest: hex.EncodeToString(keySum[:]), AttestationDigest: input.AttestationDigest, NonceDigest: hex.EncodeToString(nonceSum[:])})
	if err != nil {
		return EdgeNodeIdentity{}, ErrEdgeNodeHTTPUnavailable
	}
	signature, err := SignEdgeEnvelope(canonical, privateKey)
	if err != nil {
		return EdgeNodeIdentity{}, ErrEdgeNodeHTTPUnavailable
	}
	body, _ := json.Marshal(map[string]string{"challengeId": input.ChallengeID, "applicationId": input.ApplicationID, "nodeId": input.NodeID, "keyId": input.KeyID, "publicKey": base64.RawURLEncoding.EncodeToString(publicKey), "attestationDigest": input.AttestationDigest, "signature": signature})
	var result EdgeNodeIdentity
	if err := c.postJSON(ctx, "/api/edge/v1/mesh/nodes/"+input.NodeID+"/attest", body, map[string]string{"X-Edge-Signature": signature}, &result); err != nil {
		return EdgeNodeIdentity{}, err
	}
	if result.NodeID != input.NodeID || result.KeyID != input.KeyID || result.State != "VERIFIED" || !validEdgeNodeCounter(result.Generation) || !validEdgeNodeCounter(result.Version) {
		return EdgeNodeIdentity{}, ErrEdgeNodeHTTPUnavailable
	}
	return result, nil
}

func (c *EdgeNodeHTTPClient) OpenSession(ctx context.Context, input EdgeNodeSessionRequest, privateKey ed25519.PrivateKey) (EdgeNodeSession, error) {
	if c == nil || len(privateKey) != ed25519.PrivateKeySize || input.NodeID == "" || input.BootID == "" || input.AuthorityCenterID == "" || input.AuthorityEpoch == "" || input.RequestID == "" || input.IdempotencyKey == "" {
		return EdgeNodeSession{}, ErrEdgeNodeHTTPUnavailable
	}
	if input.HostContext != nil {
		digest, err := HostSourceContextDigest(*input.HostContext)
		if err != nil {
			return EdgeNodeSession{}, ErrEdgeNodeHTTPUnavailable
		}
		if input.HostContextDigest != "" && input.HostContextDigest != digest {
			return EdgeNodeSession{}, ErrEdgeNodeHTTPUnavailable
		}
		input.HostContextDigest = digest
	} else if input.HostContextDigest != "" {
		return EdgeNodeSession{}, ErrEdgeNodeHTTPUnavailable
	}
	timestamp := c.now().UTC().Format(time.RFC3339)
	values := []string{"mesh-node-hello-v1", "POST", "/api/edge/v1/mesh/nodes/" + input.NodeID + "/hello", input.NodeID, input.BootID, input.AuthorityCenterID, input.AuthorityEpoch, input.RequestID, input.IdempotencyKey, timestamp}
	if input.HostContext != nil {
		values = append(values, input.HostContextDigest)
	}
	canonical := strings.Join(values, "\n")
	signature, err := SignEdgeEnvelope(canonical, privateKey)
	if err != nil {
		return EdgeNodeSession{}, ErrEdgeNodeHTTPUnavailable
	}
	body, _ := json.Marshal(input)
	var result EdgeNodeSession
	if err := c.postJSON(ctx, "/api/edge/v1/mesh/nodes/"+input.NodeID+"/hello", body, map[string]string{"X-Edge-Timestamp": timestamp, "X-Edge-Signature": signature}, &result); err != nil {
		return EdgeNodeSession{}, err
	}
	if result.NodeID != input.NodeID || result.BootID != input.BootID || result.SessionID == "" || result.AuthorityCenterID != input.AuthorityCenterID || result.AuthorityEpoch != input.AuthorityEpoch || !validEdgeNodeCounter(result.Generation) || !validEdgeNodeCounter(result.SessionRevocationVersion) || !validEdgeSessionTimes(result.IssuedAt, result.ExpiresAt, result.HeartbeatDeadline) {
		return EdgeNodeSession{}, ErrEdgeNodeHTTPUnavailable
	}
	if input.HostContext != nil && !sameHostSourceContext(input.HostContext, result.HostContext) {
		return EdgeNodeSession{}, ErrEdgeNodeHTTPUnavailable
	}
	return result, nil
}

func (c *EdgeNodeHTTPClient) Heartbeat(ctx context.Context, input EdgeNodeHeartbeatRequest, privateKey ed25519.PrivateKey) (EdgeNodeRuntime, error) {
	if c == nil || len(privateKey) != ed25519.PrivateKeySize || input.NodeID == "" || input.SessionID == "" || input.BootID == "" || input.Sequence < 1 || input.ObservedAt == "" || input.AuthorityCenterID == "" || input.AuthorityEpoch == "" || input.CapabilityDigest == "" {
		return EdgeNodeRuntime{}, ErrEdgeNodeHTTPUnavailable
	}
	if input.HostContext != nil {
		if err := ValidateHostSourceContext(*input.HostContext); err != nil {
			return EdgeNodeRuntime{}, ErrEdgeNodeHTTPUnavailable
		}
	}
	wire := edgeNodeHeartbeatWire{NodeID: input.NodeID, SessionID: input.SessionID, BootID: input.BootID, Sequence: input.Sequence, ObservedAt: input.ObservedAt, CapacitySnapshot: input.CapacitySnapshot, AuthorityCenterID: input.AuthorityCenterID, AuthorityEpoch: input.AuthorityEpoch, CapabilityDigest: input.CapabilityDigest, HostContext: input.HostContext}
	body, err := json.Marshal(wire)
	if err != nil {
		return EdgeNodeRuntime{}, ErrEdgeNodeHTTPUnavailable
	}
	timestamp := c.now().UTC().Format(time.RFC3339)
	canonical, err := CanonicalEdgeHeartbeat("POST", "/api/edge/v1/mesh/nodes/"+input.NodeID+"/heartbeat", EdgeHeartbeatEnvelope{NodeID: input.NodeID, SessionID: input.SessionID, BootID: input.BootID, Sequence: strconv.FormatInt(input.Sequence, 10), AuthorityCenterID: input.AuthorityCenterID, AuthorityEpoch: input.AuthorityEpoch}, timestamp, body)
	if err != nil {
		return EdgeNodeRuntime{}, ErrEdgeNodeHTTPUnavailable
	}
	signature, err := SignEdgeEnvelope(canonical, privateKey)
	if err != nil {
		return EdgeNodeRuntime{}, ErrEdgeNodeHTTPUnavailable
	}
	var result EdgeNodeRuntime
	if err := c.postJSON(ctx, "/api/edge/v1/mesh/nodes/"+input.NodeID+"/heartbeat", body, map[string]string{"X-Edge-Node-Id": input.NodeID, "X-Edge-Session-Id": input.SessionID, "X-Edge-Timestamp": timestamp, "X-Edge-Signature": signature}, &result); err != nil {
		return EdgeNodeRuntime{}, err
	}
	if result.NodeID != input.NodeID || result.SessionID != input.SessionID || result.BootID != input.BootID || result.AuthorityCenterID != input.AuthorityCenterID || result.AuthorityEpoch != input.AuthorityEpoch || result.State != "ONLINE" || result.HeartbeatSequence != strconv.FormatInt(input.Sequence, 10) || !validEdgeNodeCounter(result.Version) {
		return EdgeNodeRuntime{}, ErrEdgeNodeHTTPUnavailable
	}
	if input.HostContext != nil && !sameHostSourceContext(input.HostContext, result.HostContext) {
		return EdgeNodeRuntime{}, ErrEdgeNodeHTTPUnavailable
	}
	return result, nil
}

func (c *EdgeNodeHTTPClient) SubmitUsageWindow(ctx context.Context, input EdgeNodeUsageWindowRequest, privateKey ed25519.PrivateKey) (EdgeNodeUsageWindowResponse, error) {
	if c == nil || len(privateKey) != ed25519.PrivateKeySize || input.NodeID == "" || input.SessionID == "" || input.Generation == "" || input.AuthorityDomainID == "" || input.RegionEpoch == "" || input.Sequence < 1 || input.Bytes < 0 || input.UsageID == "" || input.IdempotencyKey == "" || input.OperatorID == "" || input.StartedAt == "" || input.EndedAt == "" {
		return EdgeNodeUsageWindowResponse{}, ErrEdgeNodeHTTPUnavailable
	}
	body, err := json.Marshal(input)
	if err != nil {
		return EdgeNodeUsageWindowResponse{}, ErrEdgeNodeHTTPUnavailable
	}
	timestamp := c.now().UTC().Format(time.RFC3339)
	bodySum := sha256.Sum256(body)
	path := "/api/edge/v1/mesh/usage-windows"
	canonical := strings.Join([]string{"mesh-node-usage-v1", http.MethodPost, path, input.NodeID, input.SessionID, strconv.FormatInt(input.Sequence, 10), timestamp, hex.EncodeToString(bodySum[:])}, "\n")
	signature, err := SignEdgeEnvelope(canonical, privateKey)
	if err != nil {
		return EdgeNodeUsageWindowResponse{}, ErrEdgeNodeHTTPUnavailable
	}
	var result EdgeNodeUsageWindowResponse
	if err := c.postJSON(ctx, path, body, map[string]string{"X-Edge-Node-Id": input.NodeID, "X-Edge-Session-Id": input.SessionID, "X-Edge-Timestamp": timestamp, "X-Edge-Signature": signature}, &result); err != nil {
		return EdgeNodeUsageWindowResponse{}, err
	}
	if result.Usage.NodeID != input.NodeID || result.Usage.SessionID != input.SessionID || result.Usage.Generation != input.Generation || result.Usage.Sequence != input.Sequence || result.Usage.Status != "COMMITTED" || result.Bill.BillID == "" || result.Bill.UsageID != input.UsageID || result.Bill.OperatorID != input.OperatorID || result.Bill.Currency != "CNY" || result.Bill.AmountCents <= 0 {
		return EdgeNodeUsageWindowResponse{}, ErrEdgeNodeHTTPUnavailable
	}
	return result, nil
}

func validEdgeNodeCounter(value string) bool {
	if value == "" {
		return false
	}
	n, err := strconv.ParseInt(value, 10, 64)
	return err == nil && n > 0
}

func validEdgeSessionTimes(issuedAt, expiresAt, heartbeatDeadline string) bool {
	issued, issuedErr := time.Parse(time.RFC3339, issuedAt)
	expires, expiresErr := time.Parse(time.RFC3339, expiresAt)
	deadline, deadlineErr := time.Parse(time.RFC3339, heartbeatDeadline)
	return issuedErr == nil && expiresErr == nil && deadlineErr == nil && expires.After(issued) && !deadline.Before(issued) && !deadline.After(expires)
}

func (c *EdgeNodeHTTPClient) postJSON(ctx context.Context, path string, body []byte, headers map[string]string, result any) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+path, bytes.NewReader(body))
	if err != nil {
		return ErrEdgeNodeHTTPUnavailable
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	res, err := c.client.Do(req)
	if err != nil {
		return ErrEdgeNodeHTTPUnavailable
	}
	defer res.Body.Close()
	mediaType, _, mediaErr := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if mediaErr != nil || mediaType != "application/json" || res.Header.Get("Content-Encoding") != "" || !strings.Contains(strings.ToLower(res.Header.Get("Cache-Control")), "no-store") {
		return ErrEdgeNodeHTTPUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 16*1024+1))
	if err != nil || len(raw) > 16*1024 {
		return ErrEdgeNodeHTTPUnavailable
	}
	if res.StatusCode != http.StatusOK {
		var item struct {
			Code      string `json:"code"`
			Retryable bool   `json:"retryable"`
		}
		if json.Unmarshal(raw, &item) != nil || item.Code == "" {
			return ErrEdgeNodeHTTPUnavailable
		}
		return &EdgeNodeHTTPError{Status: res.StatusCode, Code: item.Code, Retryable: item.Retryable}
	}
	if err := json.Unmarshal(raw, result); err != nil {
		return ErrEdgeNodeHTTPUnavailable
	}
	return nil
}
