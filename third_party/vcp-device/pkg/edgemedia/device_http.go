package edgemedia

import (
	"bytes"
	"context"
	"crypto/ecdh"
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
	"strings"
	"time"
)

var ErrMeshDeviceHTTPUnavailable = errors.New("MESH_DEVICE_UNAVAILABLE")

// MeshDeviceHTTPError exposes only the delivered controller's error vocabulary.
// It never contains a bearer, proof, URL, remote diagnostic or transport error.
type MeshDeviceHTTPError struct {
	Status    int
	Code      string
	Retryable bool
}

func (e *MeshDeviceHTTPError) Error() string { return e.Code }

// MeshDeviceHTTPClient consumes the original Cloud device HTTP API. Trust must
// come from authenticated service discovery/configuration, never a playlist or
// a challenge. It neither proxies a browser's device keys nor grants playback.
type MeshDeviceHTTPClient struct {
	origin, domain, environment, epoch string
	client                             *http.Client
	transport                          *http.Transport
	now                                func() time.Time
}

// NewMeshDeviceHTTPClient pins an HTTPS origin and current authority realm.
// roots=nil uses system trust. There is no proxy, redirect, cookie jar, insecure
// TLS option, alternate path, or automatic application-level retry.
func NewMeshDeviceHTTPClient(origin, domain, environment, epoch string, roots *x509.CertPool) (*MeshDeviceHTTPClient, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Opaque != "" || u.RawPath != "" || !meshRefs(map[string]any{"domain": domain}, "domain") || !meshEnvironment(environment) || !meshCounterValid(epoch, false) {
		return nil, ErrMeshDeviceInvalid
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
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrMeshDeviceHTTPUnavailable }}
	return &MeshDeviceHTTPClient{origin: strings.TrimSuffix(origin, "/"), domain: domain, environment: environment, epoch: epoch, client: client, transport: transport, now: time.Now}, nil
}

func (c *MeshDeviceHTTPClient) CloseIdleConnections() { c.transport.CloseIdleConnections() }

// Register uses a caller-persisted CSPRNG 32-byte nonce and device-owned keys.
// The bearer and expected account MUST identify the same current Cloud login;
// a VCP operator token is not that login. Retry ambiguous results explicitly
// with the same nonce/keys within the original challenge lifetime. No success
// is returned until complete's original receipt has been fully checked.
//
// The result is the original HTTP view, not a new wire contract or durable
// current-device assertion: later rights/wrapping operations must recheck the
// authority's current registration/revocation state. Keys are never persisted.
func (c *MeshDeviceHTTPClient) Register(ctx context.Context, bearer, account, requestNonce string, encryptionPrivateKey []byte, signingPrivateKey ed25519.PrivateKey) (map[string]any, error) {
	if !meshRefs(map[string]any{"account": account}, "account") || len(bearer) == 0 || len(bearer) > 8192 || strings.ContainsAny(bearer, " \t\r\n") || len(signingPrivateKey) != ed25519.PrivateKeySize || len(encryptionPrivateKey) != 32 {
		return nil, ErrMeshDeviceInvalid
	}
	if _, ok := meshRawBase64URL(requestNonce, 32); !ok {
		return nil, ErrMeshDeviceInvalid
	}
	skEd := bytes.Clone(signingPrivateKey)
	defer clear(skEd)
	skX := bytes.Clone(encryptionPrivateKey)
	defer clear(skX)
	derived := ed25519.NewKeyFromSeed(skEd[:ed25519.SeedSize])
	defer clear(derived)
	if !bytes.Equal(derived, skEd) {
		return nil, ErrMeshDeviceInvalid
	}
	xKey, err := ecdh.X25519().NewPrivateKey(skX)
	if err != nil {
		return nil, ErrMeshDeviceInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	begin := map[string]any{"requestNonce": requestNonce, "signingPublicKey": base64.RawURLEncoding.EncodeToString(skEd[ed25519.SeedSize:]), "encryptionPublicKey": base64.RawURLEncoding.EncodeToString(xKey.PublicKey().Bytes())}
	response, raw, err := c.post(ctx, bearer, "challenges", begin)
	if err != nil {
		return nil, err
	}
	if ValidateMeshDeviceChallengeResponse(response) != "" {
		return nil, ErrMeshDeviceInvalid
	}
	challenge := response["challenge"].(map[string]any)
	expected := map[string]any{"accountId": account, "authorityDomainId": c.domain, "environment": c.environment, "regionEpoch": c.epoch, "requestNonce": requestNonce, "signingPublicKey": begin["signingPublicKey"], "encryptionPublicKey": begin["encryptionPublicKey"]}
	for field, value := range expected {
		if challenge[field] != value {
			return nil, ErrMeshDeviceInvalid
		}
	}
	// Only server-generated IDs/times remain after all locally known scope and
	// key fields are matched. The response is from the pinned TLS service.
	challengeRaw, _ := json.Marshal(challenge)
	secret, signature, err := CreateMeshDeviceProof(raw, challengeRaw, skX, skEd, c.now)
	if err != nil {
		return nil, ErrMeshDeviceInvalid
	}
	view, _, err := c.post(ctx, bearer, "complete", map[string]any{"challengeId": challenge["challengeId"], "secret": secret, "signature": signature})
	if err != nil {
		return nil, err
	}
	fields := []string{"deviceId", "accountId", "signingPublicKey", "encryptionPublicKey", "deviceKeyHash", "deviceEncryptionKeyHash", "registrationVersion", "deviceRevocationVersion", "state"}
	withCredential := append(append([]string{}, fields...), "credentialId")
	hasCredential := exact(view, withCredential)
	if !exact(view, fields) && !hasCredential || view["state"] != "ACTIVE" || !meshCounterValid(view["registrationVersion"], false) || !meshCounterValid(view["deviceRevocationVersion"], true) || hasCredential && !meshRefs(map[string]any{"credentialId": view["credentialId"]}, "credentialId") {
		return nil, ErrMeshDeviceInvalid
	}
	for _, field := range []string{"deviceId", "accountId", "signingPublicKey", "encryptionPublicKey"} {
		if view[field] != challenge[field] {
			return nil, ErrMeshDeviceInvalid
		}
	}
	for _, pair := range [][2]string{{"deviceKeyHash", "signingPublicKey"}, {"deviceEncryptionKeyHash", "encryptionPublicKey"}} {
		publicKey, _ := meshRawBase64URL(text(challenge[pair[1]]), 32)
		sum := sha256.Sum256(publicKey)
		if view[pair[0]] != hex.EncodeToString(sum[:]) {
			return nil, ErrMeshDeviceInvalid
		}
	}
	if ctx.Err() != nil || !keyWrapTimeValid(challenge, c.now) {
		return nil, ErrMeshDeviceInvalid
	}
	return view, nil
}

func (c *MeshDeviceHTTPClient) post(ctx context.Context, bearer, action string, body map[string]any) (map[string]any, []byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, nil, ErrMeshDeviceInvalid
	}
	defer clear(raw)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+"/api/edge/v1/mesh/devices/"+action, bytes.NewReader(raw))
	if err != nil {
		return nil, nil, ErrMeshDeviceHTTPUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	res, err := c.client.Do(req)
	if err != nil {
		return nil, nil, ErrMeshDeviceHTTPUnavailable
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
		return nil, nil, ErrMeshDeviceHTTPUnavailable
	}
	result, err := io.ReadAll(io.LimitReader(res.Body, 16*1024+1))
	if err != nil || len(result) > 16*1024 {
		return nil, nil, ErrMeshDeviceHTTPUnavailable
	}
	m, err := uniqueJSONObject(result, 16*1024)
	if err != nil {
		return nil, nil, ErrMeshDeviceInvalid
	}
	if res.StatusCode == http.StatusOK {
		return m, result, nil
	}
	code, _ := m["code"].(string)
	retryable, ok := m["retryable"].(bool)
	if !exact(m, []string{"code", "retryable"}) || !ok || retryable != (res.StatusCode == 503) || meshDeviceErrorStatus(code) != res.StatusCode {
		return nil, nil, ErrMeshDeviceHTTPUnavailable
	}
	return nil, nil, &MeshDeviceHTTPError{Status: res.StatusCode, Code: code, Retryable: retryable}
}

func meshDeviceErrorStatus(code string) int {
	switch code {
	case "MESH_DEVICE_INVALID":
		return 400
	case "MESH_DEVICE_UNAUTHENTICATED":
		return 401
	case "MESH_DEVICE_CHALLENGE", "MESH_DEVICE_PROOF", "MESH_DEVICE_ACCOUNT", "MESH_DEVICE_REVOKED":
		return 403
	case "MESH_DEVICE_NOT_FOUND":
		return 404
	case "MESH_DEVICE_VERSION", "MESH_DEVICE_IDEMPOTENCY", "MESH_DEVICE_KEY_BOUND":
		return 409
	case "MESH_DEVICE_RATE_LIMITED":
		return 429
	case "MESH_DEVICE_DISABLED", "MESH_DEVICE_AUTHORITY", "MESH_DEVICE_COMMIT", "MESH_DEVICE_UNAVAILABLE":
		return 503
	default:
		return 0
	}
}
