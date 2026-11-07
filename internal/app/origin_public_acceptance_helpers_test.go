//go:build windows && fm_origin_acceptance

package app

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"netease-music-mygo/internal/vcp"
)

// Only public, fixed-scope run inputs are accepted; no network/trust override exists.
type originPublicManifest struct {
	Protocol          string    `json:"protocol"`
	OperatorID        string    `json:"operatorId"`
	Drama             string    `json:"cloudDramaId"`
	Episode           string    `json:"episodeId"`
	PublicTrustFile   string    `json:"publicTrustFile"`
	PublicTrustSHA256 string    `json:"publicTrustSha256"`
	Deadline          time.Time `json:"deadline"`
	OutputDirectory   string    `json:"outputDirectory"`
}

func originPublicReadManifest(path string, now time.Time) (originPublicManifest, error) {
	var m originPublicManifest
	if !filepath.IsAbs(path) {
		return m, errors.New("public canary manifest must be an explicit absolute file")
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) > 16*1024 {
		return m, errors.New("cannot read bounded public canary manifest")
	}
	// encoding/json accepts duplicate and case-folded struct keys. Reject both
	// before decoding so there is exactly one public interpretation of the run.
	keys := map[string]bool{"protocol": false, "operatorId": false, "cloudDramaId": false, "episodeId": false, "publicTrustFile": false, "publicTrustSha256": false, "deadline": false, "outputDirectory": false}
	shape := json.NewDecoder(strings.NewReader(string(raw)))
	if first, e := shape.Token(); e != nil || first != json.Delim('{') {
		return m, errors.New("invalid public canary manifest shape")
	}
	for shape.More() {
		token, e := shape.Token()
		key, ok := token.(string)
		seen, allowed := keys[key]
		if e != nil || !ok || !allowed || seen {
			return m, errors.New("ambiguous or unknown public canary manifest field")
		}
		keys[key] = true
		var value json.RawMessage
		if shape.Decode(&value) != nil {
			return m, errors.New("invalid public canary manifest field")
		}
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if dec.Decode(&m) != nil || dec.Decode(new(any)) != io.EOF {
		return m, errors.New("invalid public canary manifest")
	}
	return m, m.validate(now)
}

func (m originPublicManifest) validate(now time.Time) error {
	if m.Protocol != "public-canary/v1" || m.OperatorID != "op-admin-root" || m.Drama != "drama-7683830067872418840" || m.Episode != "ep-7683830067872418840-1" {
		return errors.New("public canary protocol or fixed episode scope changed")
	}
	if !filepath.IsAbs(m.PublicTrustFile) || !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(m.PublicTrustSHA256) {
		return errors.New("public canary requires explicit public trust path and SHA256")
	}
	remaining := m.Deadline.Sub(now)
	if remaining < 180*time.Second || remaining > 10*time.Minute {
		return errors.New("public canary deadline must leave 180 to 600 seconds")
	}
	if !filepath.IsAbs(m.OutputDirectory) || strings.EqualFold(filepath.Clean(m.OutputDirectory), filepath.Clean(m.PublicTrustFile)) {
		return errors.New("public canary output must be a separate new absolute directory")
	}
	return nil
}

func originPublicReadTrust(m originPublicManifest) (vcp.OriginPlaybackTrust, error) {
	readHash := func() (string, error) {
		info, err := os.Lstat(m.PublicTrustFile)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 16*1024 {
			return "", errors.New("public trust must be a bounded regular file")
		}
		raw, err := os.ReadFile(m.PublicTrustFile)
		if err != nil || len(raw) > 16*1024 {
			return "", errors.New("cannot read public trust")
		}
		hash := sha256.Sum256(raw)
		return hex.EncodeToString(hash[:]), nil
	}
	if hash, err := readHash(); err != nil || hash != m.PublicTrustSHA256 {
		return vcp.OriginPlaybackTrust{}, errors.New("public trust SHA256 mismatch")
	}
	trust, err := vcp.LoadOriginPlaybackTrust(m.PublicTrustFile)
	if err != nil || trust.Realm.Environment != "production" || trust.Realm.Origin != vcp.OriginStationOrigin || trust.StationOrigin != vcp.OriginStationOrigin || trust.MediaOrigin != vcp.OriginMediaOrigin {
		return vcp.OriginPlaybackTrust{}, errors.New("public trust production realm or origin pin rejected")
	}
	if hash, err := readHash(); err != nil || hash != m.PublicTrustSHA256 {
		return vcp.OriginPlaybackTrust{}, errors.New("public trust changed during validation")
	}
	return trust, nil
}

type originPublicRoute struct {
	Method              string                  `json:"method"`
	Route               string                  `json:"route"`
	Status              int                     `json:"status"`
	CFRay               string                  `json:"cfRay,omitempty"`
	CacheStatus         string                  `json:"cacheStatus,omitempty"`
	NoStore             bool                    `json:"noStore"`
	TransportError      string                  `json:"transportError,omitempty"`
	ElapsedMilliseconds int64                   `json:"elapsedMilliseconds"`
	RequestContextError string                  `json:"requestContextError,omitempty"`
	TransportPhases     []originPublicHTTPPhase `json:"transportPhases,omitempty"`
	BodyRead            *originPublicBodyRead   `json:"bodyRead,omitempty"`
	body                *originPublicBodyTrace
}

type originPublicTrace struct {
	mu     sync.Mutex
	events []originPublicRoute
}

func (r *originPublicTrace) snapshot() []originPublicRoute {
	r.mu.Lock()
	defer r.mu.Unlock()
	events := append([]originPublicRoute(nil), r.events...)
	for i := range events {
		if events[i].body != nil {
			events[i].BodyRead = events[i].body.snapshot()
		}
	}
	return events
}

type originPublicTransport struct {
	base  http.RoundTripper
	trace *originPublicTrace
}

func (tr originPublicTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || req.URL.User != nil || (req.URL.Host != "open.flashvcp.org" && req.URL.Host != "origin.flashvcp.org") {
		return nil, errors.New("public trace refuses a non-fixed HTTPS origin")
	}
	started := time.Now()
	phases := &originPublicHTTPTrace{started: started}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), phases.callbacks()))
	response, err := tr.base.RoundTrip(req)
	e := originPublicRoute{Method: req.Method, Route: originAcceptanceRouteName(req.URL.Path), TransportError: originPublicTransportError(err), ElapsedMilliseconds: time.Since(started).Milliseconds(), RequestContextError: originPublicTransportError(req.Context().Err()), TransportPhases: phases.snapshot()}
	switch e.Method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
	default:
		e.Method = "OTHER"
	}
	if response != nil {
		if response.Body != nil {
			observedBody := &originPublicBodyTrace{body: response.Body, ctx: req.Context()}
			response.Body = observedBody
			e.body = observedBody
		}
		e.Status = response.StatusCode
		ray := response.Header.Get("CF-Ray")
		if regexp.MustCompile(`^[a-fA-F0-9]{6,32}-[A-Z]{3}$`).MatchString(ray) {
			e.CFRay = ray
		}
		switch status := response.Header.Get("CF-Cache-Status"); status {
		case "HIT", "MISS", "DYNAMIC", "BYPASS", "EXPIRED", "STALE", "UPDATING", "REVALIDATED":
			e.CacheStatus = status
		}
		for _, directive := range strings.Split(response.Header.Get("Cache-Control"), ",") {
			if strings.EqualFold(strings.TrimSpace(directive), "no-store") {
				e.NoStore = true
			}
		}
	}
	tr.trace.mu.Lock()
	tr.trace.events = append(tr.trace.events, e)
	tr.trace.mu.Unlock()
	return response, err
}

// Error values may contain credentials or request URLs. Export only typed categories.
func originPublicTransportError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "context_deadline"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "dns"
	}
	var verification *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var authority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var certificate x509.CertificateInvalidError
	if errors.As(err, &verification) || errors.As(err, &record) || errors.As(err, &authority) || errors.As(err, &hostname) || errors.As(err, &certificate) {
		return "tls"
	}
	var network net.Error
	if errors.As(err, &network) && network.Timeout() {
		return "net_timeout"
	}
	var operation *net.OpError
	if errors.As(err, &operation) {
		return "connection"
	}
	return "other"
}

// This output guard sees only the typed evidence, never native/renderer secrets.
func originPublicGuardEvidence(raw []byte) error {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return errors.New("invalid public evidence JSON")
	}
	var check func(any) bool
	check = func(v any) bool {
		switch typed := v.(type) {
		case map[string]any:
			for key, child := range typed {
				normalized := strings.ToLower(strings.NewReplacer("-", "", "_", "", " ", "").Replace(key))
				switch normalized {
				case "token", "bearer", "authorization", "password", "secret", "privatekey", "ck", "kek", "jwt", "proof", "challenge", "envelope", "descriptor", "mapraw", "requestbody", "responsebody", "headers", "setcookie":
					return false
				}
				if !check(child) {
					return false
				}
			}
		case []any:
			for _, child := range typed {
				if !check(child) {
					return false
				}
			}
		case string:
			if strings.Contains(strings.ToLower(typed), "bearer ") || strings.Contains(typed, "-----BEGIN PRIVATE KEY-----") {
				return false
			}
		}
		return true
	}
	if !check(value) {
		return errors.New("public evidence contains a forbidden secret-shaped payload")
	}
	return nil
}

// Native page observations are separate from HTTP metadata and never export URLs.
type originPublicPageEvent struct {
	Event               string                        `json:"event"`
	URLClass            string                        `json:"urlClass"`
	ElapsedMilliseconds int64                         `json:"elapsedMilliseconds"`
	Code                int                           `json:"code"`
	Document            *originPublicDocumentSnapshot `json:"documentSnapshot,omitempty"`
	Reason              string                        `json:"reason,omitempty"`
}
type originPublicPageTrace struct {
	mu      sync.Mutex
	started time.Time
	events  []originPublicPageEvent
}

func (tr *originPublicPageTrace) record(event, address string, code int, reason string) {
	switch event {
	case "will-navigate", "did-navigate", "dom-ready", "did-finish-load", "did-fail-load", "render-gone":
	default:
		event = "other"
	}
	if event == "render-gone" {
		switch reason {
		case "browser-exited", "crashed", "unresponsive":
		default:
			reason = "other"
		}
	} else if event == "did-fail-load" {
		switch reason {
		case "navigation_failed", "unknown", "other":
		default:
			reason = "other"
		}
	} else {
		reason = ""
	}
	e := originPublicPageEvent{Event: event, URLClass: originPublicPageURLClass(address), ElapsedMilliseconds: time.Since(tr.started).Milliseconds(), Code: code, Reason: reason}
	tr.mu.Lock()
	tr.events = append(tr.events, e)
	tr.mu.Unlock()
}
func (tr *originPublicPageTrace) snapshot() []originPublicPageEvent {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return append([]originPublicPageEvent(nil), tr.events...)
}
func originPublicPageURLClass(address string) string {
	switch address {
	case vcp.OriginPlayerDocument:
		return "fixed_document"
	case "", "about:blank":
		return "blank"
	default:
		return "other"
	}
}
func originPublicNotice(notice string) string {
	switch notice {
	case "固定播放器加载失败。":
		return "document_load_failed"
	case "播放会话已到期。":
		return "session_expired"
	case "播放校验失败，已停止本次会话。":
		return "playback_validation_failed"
	case "原生播放器不可用。":
		return "native_player_unavailable"
	case "播放会话已验证，正在加载固定播放器。":
		return "admitted_loading_document"
	case "本集准备中或原生播放信任配置不可用；尚未加载播放器。":
		return "admission_unavailable"
	case "正在请求本集准备…":
		return "preparing"
	case "":
		return ""
	default:
		return "other"
	}
}

// Only stage names, monotonic timings and error categories leave httptrace callbacks.
type originPublicHTTPPhase struct {
	Phase               string `json:"phase"`
	ElapsedMilliseconds int64  `json:"elapsedMilliseconds"`
	Error               string `json:"error,omitempty"`
	ConnectionReused    bool   `json:"connectionReused,omitempty"`
}
type originPublicHTTPTrace struct {
	mu      sync.Mutex
	started time.Time
	phases  []originPublicHTTPPhase
}

func (tr *originPublicHTTPTrace) record(phase string, err error, reused bool) {
	e := originPublicHTTPPhase{Phase: phase, ElapsedMilliseconds: time.Since(tr.started).Milliseconds(), Error: originPublicTransportError(err), ConnectionReused: reused}
	tr.mu.Lock()
	tr.phases = append(tr.phases, e)
	tr.mu.Unlock()
}
func (tr *originPublicHTTPTrace) snapshot() []originPublicHTTPPhase {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return append([]originPublicHTTPPhase(nil), tr.phases...)
}
func (tr *originPublicHTTPTrace) callbacks() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		DNSStart:             func(httptrace.DNSStartInfo) { tr.record("dns-start", nil, false) },
		DNSDone:              func(info httptrace.DNSDoneInfo) { tr.record("dns-done", info.Err, false) },
		ConnectStart:         func(string, string) { tr.record("connect-start", nil, false) },
		ConnectDone:          func(_, _ string, err error) { tr.record("connect-done", err, false) },
		TLSHandshakeStart:    func() { tr.record("tls-start", nil, false) },
		TLSHandshakeDone:     func(_ tls.ConnectionState, err error) { tr.record("tls-done", err, false) },
		GotConn:              func(info httptrace.GotConnInfo) { tr.record("connection-ready", nil, info.Reused) },
		WroteRequest:         func(info httptrace.WroteRequestInfo) { tr.record("request-written", info.Err, false) },
		GotFirstResponseByte: func() { tr.record("first-response-byte", nil, false) },
	}
}

// This delegate observes only caller-initiated I/O and retains no body bytes.
type originPublicBodyRead struct {
	Bytes             int64  `json:"bytes"`
	ReadMilliseconds  int64  `json:"readMilliseconds"`
	EOF               bool   `json:"eof"`
	Closed            bool   `json:"closed"`
	ReadError         string `json:"readError,omitempty"`
	ReadContextError  string `json:"readContextError,omitempty"`
	CloseError        string `json:"closeError,omitempty"`
	CloseContextError string `json:"closeContextError,omitempty"`
}
type originPublicBodyTrace struct {
	body         io.ReadCloser
	ctx          context.Context
	mu           sync.Mutex
	value        originPublicBodyRead
	readDuration time.Duration
}

func (b *originPublicBodyTrace) Read(p []byte) (int, error) {
	started := time.Now()
	n, err := b.body.Read(p)
	elapsed := time.Since(started)
	b.mu.Lock()
	b.value.Bytes += int64(n)
	b.readDuration += elapsed
	if errors.Is(err, io.EOF) {
		b.value.EOF = true
	} else if err != nil {
		b.value.ReadError = originPublicTransportError(err)
	}
	b.value.ReadContextError = originPublicTransportError(b.ctx.Err())
	b.mu.Unlock()
	return n, err
}
func (b *originPublicBodyTrace) Close() error {
	err := b.body.Close()
	b.mu.Lock()
	b.value.Closed = true
	b.value.CloseError = originPublicTransportError(err)
	b.value.CloseContextError = originPublicTransportError(b.ctx.Err())
	b.mu.Unlock()
	return err
}
func (b *originPublicBodyTrace) snapshot() *originPublicBodyRead {
	b.mu.Lock()
	defer b.mu.Unlock()
	value := b.value
	value.ReadMilliseconds = b.readDuration.Milliseconds()
	return &value
}

// This snapshot contains only fixed boolean observations of the loaded document.
type originPublicDocumentSnapshot struct {
	ProbeSucceeded         bool `json:"probeSucceeded"`
	LocationIsFixed        bool `json:"locationIsFixed"`
	HasVideo               bool `json:"hasVideo"`
	HasPinnedScript        bool `json:"hasPinnedScript"`
	TitleIsOriginPlayer    bool `json:"titleIsOriginPlayer"`
	CloudflareErrorDetails bool `json:"cloudflareErrorDetails"`
	CloudflareChallenge    bool `json:"cloudflareChallenge"`
	HasError1010           bool `json:"hasError1010"`
	HasError502            bool `json:"hasError502"`
	HasError1033           bool `json:"hasError1033"`
}

func originPublicParseDocumentSnapshot(raw []byte) (originPublicDocumentSnapshot, bool) {
	var fields map[string]json.RawMessage
	keys := []string{"probeSucceeded", "locationIsFixed", "hasVideo", "hasPinnedScript", "titleIsOriginPlayer", "cloudflareErrorDetails", "cloudflareChallenge", "hasError1010", "hasError502", "hasError1033"}
	if json.Unmarshal(raw, &fields) != nil || len(fields) != len(keys) {
		return originPublicDocumentSnapshot{}, false
	}
	for _, key := range keys {
		value := string(fields[key])
		if value != "true" && value != "false" {
			return originPublicDocumentSnapshot{}, false
		}
	}
	var result originPublicDocumentSnapshot
	if json.Unmarshal(raw, &result) != nil {
		return originPublicDocumentSnapshot{}, false
	}
	return result, true
}
func originPublicLoadErrorKind(description string, code int) string {
	if description == "navigation failed (COREWEBVIEW2_WEB_ERROR_STATUS "+strconv.Itoa(code)+")" {
		return "navigation_failed"
	}
	if description == "" || description == "unknown error" || description == "unknown" {
		return "unknown"
	}
	return "other"
}
func originPublicReadDocumentSnapshot(ctx context.Context, page *mygo.Page) originPublicDocumentSnapshot {
	value, err := page.EvalContext(ctx, `(() => {
        const text = document.body?.textContent ?? "";
        return {
            probeSucceeded: true,
            locationIsFixed: location.href === "https://origin.flashvcp.org/origin-player.html",
            hasVideo: !!document.querySelector("#origin-video"),
            hasPinnedScript: !!document.querySelector('script[type="module"][src="/origin-player-assets/origin-player-f77c0a350fd9806e6fc74549eda16e245116ce9757e09ef77cab537958e7c881.js"]'),
            titleIsOriginPlayer: document.title === "Origin Player",
            cloudflareErrorDetails: !!document.querySelector("#cf-error-details"),
            cloudflareChallenge: !!document.querySelector('#challenge-running,#challenge-stage,#cf-challenge-running,#challenge-form,#cf-chl-widget,[class*="cf-chl-"],script[src*="/cdn-cgi/challenge-platform/"],iframe[src*="challenges.cloudflare.com"]'),
            hasError1010: /Error(?:\s+code)?\s*:?\s*1010\b/i.test(text),
            hasError502: /(?:Error(?:\s+code)?\s*:?\s*502\b|502\s+Bad\s+Gateway)/i.test(text),
            hasError1033: /Error(?:\s+code)?\s*:?\s*1033\b/i.test(text)
        };
    })()`)
	if err != nil || value == nil {
		return originPublicDocumentSnapshot{}
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return originPublicDocumentSnapshot{}
	}
	snapshot, ok := originPublicParseDocumentSnapshot(raw)
	if !ok {
		return originPublicDocumentSnapshot{}
	}
	return snapshot
}
func (tr *originPublicPageTrace) recordDocument(address string, snapshot originPublicDocumentSnapshot) {
	event := originPublicPageEvent{Event: "dom-snapshot", URLClass: originPublicPageURLClass(address), ElapsedMilliseconds: time.Since(tr.started).Milliseconds(), Document: &snapshot}
	tr.mu.Lock()
	tr.events = append(tr.events, event)
	tr.mu.Unlock()
}
