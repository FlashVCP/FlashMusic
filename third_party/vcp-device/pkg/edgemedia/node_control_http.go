package edgemedia

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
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

var ErrMeshNodeControlHTTPUnavailable = errors.New("MESH_NODE_CONTROL_UNAVAILABLE")

type MeshNodeControlHTTPError struct {
	Status    int
	Code      string
	Retryable bool
}

func (e *MeshNodeControlHTTPError) Error() string { return e.Code }

type MeshNodeControlHTTPClient struct {
	origin    string
	client    *http.Client
	transport *http.Transport
}

func NewMeshNodeControlHTTPClient(origin string, roots *x509.CertPool) (*MeshNodeControlHTTPClient, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Opaque != "" || u.RawPath != "" {
		return nil, ErrMeshNodeControlInvalid
	}
	if roots != nil {
		roots = roots.Clone()
	}
	transport := &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 5 * time.Second, IdleConnTimeout: 30 * time.Second, MaxIdleConns: 4, MaxIdleConnsPerHost: 4, DisableCompression: true}
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrMeshNodeControlHTTPUnavailable }}
	return &MeshNodeControlHTTPClient{origin: strings.TrimSuffix(origin, "/"), client: client, transport: transport}, nil
}

func (c *MeshNodeControlHTTPClient) CloseIdleConnections() { c.transport.CloseIdleConnections() }

func (c *MeshNodeControlHTTPClient) Control(ctx context.Context, operation string, input MeshNodeControlInput, privateKey ed25519.PrivateKey) (map[string]any, error) {
	body, err := BuildMeshNodeControl(operation, input, privateKey)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, ErrMeshNodeControlInvalid
	}
	defer clear(raw)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+"/api/edge/v1/nodes/"+input.NodeID+"/"+operation, bytes.NewReader(raw))
	if err != nil {
		return nil, ErrMeshNodeControlHTTPUnavailable
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	res, err := c.client.Do(req)
	if err != nil {
		return nil, ErrMeshNodeControlHTTPUnavailable
	}
	defer res.Body.Close()
	media, _, mediaErr := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if mediaErr != nil || media != "application/json" || res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("Content-Encoding") != "" {
		return nil, ErrMeshNodeControlHTTPUnavailable
	}
	result, err := io.ReadAll(io.LimitReader(res.Body, 16*1024+1))
	if err != nil || len(result) > 16*1024 {
		return nil, ErrMeshNodeControlHTTPUnavailable
	}
	m, err := uniqueJSONObject(result, 16*1024)
	if err != nil {
		return nil, ErrMeshNodeControlHTTPUnavailable
	}
	if res.StatusCode != http.StatusOK {
		code, _ := m["code"].(string)
		retry, _ := m["retryable"].(bool)
		return nil, &MeshNodeControlHTTPError{Status: res.StatusCode, Code: code, Retryable: retry}
	}
	if !exact(m, []string{"requestId", "serverTime", "resourceVersion", "data"}) || m["requestId"] != input.RequestID || !meshCounterValid(m["resourceVersion"], false) {
		return nil, ErrMeshNodeControlInvalid
	}
	if _, ok := m["data"].(map[string]any); !ok {
		return nil, ErrMeshNodeControlInvalid
	}
	return m, nil
}
