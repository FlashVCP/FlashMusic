package edgemedia

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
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
	"unicode/utf8"
)

var ErrMeshSessionInvalid = errors.New("MESH_SESSION_INVALID")
var ErrMeshSessionHTTPUnavailable = errors.New("MESH_SESSION_UNAVAILABLE")

// MeshSessionRevocationRequest is a local input, not a new wire contract.
// DeviceID is the caller's trusted expected binding and is never sent.
type MeshSessionRevocationRequest struct {
	SessionID, DeviceID, ActionID, Reason, ExpectedVersion string `json:"-"`
}

// MeshSessionRevocation proves only the Cloud session tombstone receipt.
// It is not a content revocation/drain ACK or an authorization to play.
type MeshSessionRevocation struct {
	SessionID                string `json:"sessionId"`
	DeviceID                 string `json:"deviceId"`
	State                    string `json:"state"`
	SessionRevocationVersion string `json:"sessionRevocationVersion"`
}

// MeshSessionHTTPError contains only the delivered controller vocabulary.
// Transport errors, bearer tokens, URLs and remote diagnostics are not exposed.
type MeshSessionHTTPError struct {
	Status    int
	Code      string
	Retryable bool
}

func (e *MeshSessionHTTPError) Error() string { return e.Code }

type MeshSessionHTTPClient struct {
	origin    string
	client    *http.Client
	transport *http.Transport
}

// NewMeshSessionHTTPClient pins a configured trusted HTTPS origin, with system
// trust when roots=nil. No proxy, redirects, cookies, insecure TLS, compression
// or automatic retries are used.
func NewMeshSessionHTTPClient(origin string, roots *x509.CertPool) (*MeshSessionHTTPClient, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(origin, "#") || (u.Path != "" && u.Path != "/") || u.Opaque != "" || u.RawPath != "" {
		return nil, ErrMeshSessionInvalid
	}
	if roots != nil {
		roots = roots.Clone()
	}
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
		TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 5 * time.Second,
		IdleConnTimeout: 30 * time.Second, MaxIdleConns: 4, MaxIdleConnsPerHost: 4,
		DisableCompression: true,
	}
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrMeshSessionHTTPUnavailable }}
	return &MeshSessionHTTPClient{origin: strings.TrimSuffix(origin, "/"), client: client, transport: transport}, nil
}

func (c *MeshSessionHTTPClient) CloseIdleConnections() { c.transport.CloseIdleConnections() }

// Revoke uses the original audience Cloud login JWT; an operator JWT is not
// that login. Only actionId/reason/expectedVersion are sent. Persist these
// original inputs before calling: an unknown result may already have committed.
// Recovery is an explicit same-action, same-input call, never an automatic retry.
func (c *MeshSessionHTTPClient) Revoke(ctx context.Context, bearer string, request MeshSessionRevocationRequest) (*MeshSessionRevocation, error) {
	if !meshRefs(map[string]any{"session": request.SessionID, "device": request.DeviceID, "action": request.ActionID}, "session", "device", "action") || !meshCounterValid(request.ExpectedVersion, false) || request.ExpectedVersion == "9223372036854775807" || !meshSessionReasonValid(request.Reason) || !meshSessionBearerValid(bearer) {
		return nil, ErrMeshSessionInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return nil, errors.Join(ErrMeshSessionHTTPUnavailable, ctx.Err())
	}
	// Preserve the original reason, including whitespace, for Cloud's fingerprint.
	raw, err := json.Marshal(struct {
		ActionID        string `json:"actionId"`
		Reason          string `json:"reason"`
		ExpectedVersion string `json:"expectedVersion"`
	}{request.ActionID, request.Reason, request.ExpectedVersion})
	if err != nil {
		return nil, ErrMeshSessionInvalid
	}
	defer clear(raw)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+"/api/edge/v1/mesh/sessions/"+request.SessionID+"/revoke", bytes.NewReader(raw))
	if err != nil {
		return nil, ErrMeshSessionHTTPUnavailable
	}
	// bytes.Reader makes NewRequest set GetBody. Remove it to prevent even
	// net/http's nothing-written retry on a failed reused connection.
	req.GetBody = nil
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	res, err := c.client.Do(req)
	if err != nil {
		return nil, errors.Join(ErrMeshSessionHTTPUnavailable, ctx.Err())
	}
	defer res.Body.Close()
	mediaType, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	noStore := false
	for _, directive := range strings.Split(res.Header.Get("Cache-Control"), ",") {
		if strings.EqualFold(strings.TrimSpace(directive), "no-store") {
			noStore = true
		}
	}
	if err != nil || mediaType != "application/json" || !noStore || res.Header.Get("Content-Encoding") != "" {
		return nil, ErrMeshSessionHTTPUnavailable
	}
	result, err := io.ReadAll(io.LimitReader(res.Body, 16*1024+1))
	if ctx.Err() != nil {
		return nil, errors.Join(ErrMeshSessionHTTPUnavailable, ctx.Err())
	}
	if err != nil || len(result) > 16*1024 {
		return nil, ErrMeshSessionHTTPUnavailable
	}
	m, err := uniqueJSONObject(result, 16*1024)
	if err != nil {
		return nil, ErrMeshSessionHTTPUnavailable
	}
	if res.StatusCode != http.StatusOK {
		code, _ := m["code"].(string)
		retryable, ok := m["retryable"].(bool)
		if !exact(m, []string{"code", "retryable"}) || !ok || retryable != (res.StatusCode == 503) || meshSessionErrorStatus(code) != res.StatusCode {
			return nil, ErrMeshSessionHTTPUnavailable
		}
		return nil, &MeshSessionHTTPError{Status: res.StatusCode, Code: code, Retryable: retryable}
	}
	version, _ := strconv.ParseInt(request.ExpectedVersion, 10, 64)
	expected := strconv.FormatInt(version+1, 10)
	if !exact(m, []string{"sessionId", "deviceId", "state", "sessionRevocationVersion"}) || m["sessionId"] != request.SessionID || m["deviceId"] != request.DeviceID || m["state"] != "REVOKED" || m["sessionRevocationVersion"] != expected {
		return nil, ErrMeshSessionInvalid
	}
	if ctx.Err() != nil {
		return nil, errors.Join(ErrMeshSessionHTTPUnavailable, ctx.Err())
	}
	return &MeshSessionRevocation{SessionID: request.SessionID, DeviceID: request.DeviceID, State: "REVOKED", SessionRevocationVersion: expected}, nil
}

func meshSessionBearerValid(bearer string) bool {
	if len(bearer) == 0 || len(bearer) > 8192 {
		return false
	}
	for i := 0; i < len(bearer); i++ {
		if bearer[i] < 0x21 || bearer[i] > 0x7e {
			return false
		}
	}
	return true
}

func meshSessionReasonValid(reason string) bool {
	if !utf8.ValidString(reason) {
		return false
	}
	units := 0
	for _, r := range reason {
		units++
		if r > 0xffff {
			units++
		}
		if units > 500 {
			return false
		}
	}
	// ECMAScript trim whitespace (not Go's larger unicode.IsSpace set).
	return strings.TrimFunc(reason, func(r rune) bool {
		return r == '\t' || r == '\n' || r == '\v' || r == '\f' || r == '\r' || r == ' ' || r == '\u00a0' || r == '\u1680' || (r >= '\u2000' && r <= '\u200a') || r == '\u2028' || r == '\u2029' || r == '\u202f' || r == '\u205f' || r == '\u3000' || r == '\ufeff'
	}) != ""
}

func meshSessionErrorStatus(code string) int {
	switch code {
	case "MESH_SESSION_INVALID":
		return 400
	case "MESH_SESSION_UNAUTHENTICATED":
		return 401
	case "MESH_SESSION_ACCOUNT":
		return 403
	case "MESH_SESSION_NOT_FOUND":
		return 404
	case "MESH_SESSION_VERSION", "MESH_SESSION_IDEMPOTENCY", "MESH_SESSION_REVOKED":
		return 409
	case "MESH_SESSION_RATE_LIMITED":
		return 429
	case "MESH_SESSION_DISABLED", "MESH_SESSION_AUTHORITY", "MESH_SESSION_COMMIT", "MESH_SESSION_UNAVAILABLE":
		return 503
	default:
		return 0
	}
}
