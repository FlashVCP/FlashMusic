//go:build windows && fm_origin_acceptance

package app

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Renderer timestamps preserve normal 1x progress even when IPC deliveries arrive in a burst.
func TestOriginPublicOneXRendererClockRejectsSeekAndRateChanges(t *testing.T) {
	previous := originPublicDOM{CurrentTime: 1.086, PlaybackRate: 1, MonotonicMilliseconds: 10000}
	next := originPublicDOM{CurrentTime: 2.1037, PlaybackRate: 1, MonotonicMilliseconds: 11017.7}
	// These reads may arrive only 302ms apart; media and performance.now were
	// sampled together in the renderer 1017.7ms apart, so arrival time is irrelevant.
	if !originPublicOneXDOMContinues(previous, next) {
		t.Fatal("compressed IPC delivery rejected real renderer-timed 1x playback")
	}
	for _, tc := range []struct {
		name string
		next originPublicDOM
	}{
		{"forward-seek", originPublicDOM{CurrentTime: 8, PlaybackRate: 1, MonotonicMilliseconds: 11017.7}},
		{"backward-seek", originPublicDOM{CurrentTime: .5, PlaybackRate: 1, MonotonicMilliseconds: 11017.7}},
		{"rate2", originPublicDOM{CurrentTime: 2.1037, PlaybackRate: 2, MonotonicMilliseconds: 11017.7}},
		{"paused", originPublicDOM{CurrentTime: 2.1037, PlaybackRate: 1, Paused: true, MonotonicMilliseconds: 11017.7}},
		{"ended", originPublicDOM{CurrentTime: 2.1037, PlaybackRate: 1, Ended: true, MonotonicMilliseconds: 11017.7}},
		{"stale-renderer-time", originPublicDOM{CurrentTime: 2.1037, PlaybackRate: 1, MonotonicMilliseconds: 10000}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if originPublicOneXDOMContinues(previous, tc.next) {
				t.Fatal("invalid continuous 1x renderer observation accepted")
			}
		})
	}
}

// Both real wall time and observed media progression must reach 30s, with new actual frames.
func TestOriginPublicOneXCompletionKeepsBothThirtySecondGates(t *testing.T) {
	for _, tc := range []struct {
		name   string
		wall   time.Duration
		media  float64
		frames uint64
		want   bool
	}{
		{"complete", 30 * time.Second, 30, 301, true},
		{"compressed-arrival-not-30s-wall", 302 * time.Millisecond, 30, 301, false},
		{"insufficient-media", 31 * time.Second, 29.9, 301, false},
		{"no-new-frame", 31 * time.Second, 30, 6, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := originPublicOneXComplete(tc.wall, 1.086, 1.086+tc.media, 6, tc.frames); got != tc.want {
				t.Fatalf("completion = %v, want %v", got, tc.want)
			}
		})
	}
}

// Selection evidence distinguishes which fixed scope condition failed without exporting IDs.
func TestOriginPublicSelectionObservationKeepsScopeGuard(t *testing.T) {
	for _, tc := range []struct {
		name, episode, drama string
		autoNext             bool
		want                 [4]bool
	}{
		{"fixed", "episode-canary", "drama-canary", false, [4]bool{true, true, true, true}},
		{"episode-changed", "episode-other", "drama-canary", false, [4]bool{false, true, true, false}},
		{"drama-changed", "episode-canary", "drama-other", false, [4]bool{true, false, true, false}},
		{"auto-next-enabled", "episode-canary", "drama-canary", true, [4]bool{true, true, false, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sample originPublicSample
			sample.recordSelection(tc.episode, tc.drama, "episode-canary", "drama-canary", tc.autoNext)
			raw, err := json.Marshal(sample)
			if err != nil {
				t.Fatal(err)
			}
			var value map[string]any
			if json.Unmarshal(raw, &value) != nil {
				t.Fatal("selection evidence JSON unavailable")
			}
			for i, key := range []string{"selectedEpisodeMatches", "selectedDramaMatches", "autoNextDisabled", "selectedCanary"} {
				if value[key] != tc.want[i] {
					t.Fatalf("%s = %v, want %v", key, value[key], tc.want[i])
				}
			}
			if strings.Contains(string(raw), "episode-") || strings.Contains(string(raw), "drama-") {
				t.Fatal("selection evidence exposed IDs")
			}
		})
	}
}

func originPublicTestManifest(t *testing.T, now time.Time) originPublicManifest {
	t.Helper()
	dir := t.TempDir()
	return originPublicManifest{Protocol: "public-canary/v1", OperatorID: "op-admin-root", Drama: "drama-7683830067872418840", Episode: "ep-7683830067872418840-1", PublicTrustFile: filepath.Join(dir, "public-trust.json"), PublicTrustSHA256: strings.Repeat("a", 64), Deadline: now.Add(4 * time.Minute), OutputDirectory: filepath.Join(dir, "new-evidence")}
}

// A public trust file with a stale hash or test realm cannot authorize production.
func TestOriginPublicTrustHashAndRealm(t *testing.T) {
	now := time.Now()
	m := originPublicTestManifest(t, now)
	pub := ed25519.NewKeyFromSeed(make([]byte, 32)).Public().(ed25519.PublicKey)
	write := func(environment string) {
		t.Helper()
		issuer := map[string]any{"issuerId": "public-issuer", "signingKeyId": "public-signing", "publicKey": base64.RawURLEncoding.EncodeToString(pub)}
		wire := map[string]any{"stationOrigin": "https://open.flashvcp.org", "mediaOrigin": "https://origin.flashvcp.org", "realm": map[string]any{"authorityDomainId": "public-authority", "environment": environment, "centerId": "public-center", "regionEpoch": "1", "issuer": "public-guest"}, "sourceIssuer": issuer, "keyIssuer": issuer}
		raw, err := json.Marshal(wire)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(m.PublicTrustFile, raw, 0600); err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256(raw)
		m.PublicTrustSHA256 = hex.EncodeToString(hash[:])
	}
	write("production")
	trust, err := originPublicReadTrust(m)
	if err != nil || trust.Realm.Origin != "https://open.flashvcp.org" {
		t.Fatal("valid public production trust rejected")
	}
	m.PublicTrustSHA256 = strings.Repeat("f", 64)
	if _, err = originPublicReadTrust(m); err == nil {
		t.Fatal("public trust hash mismatch accepted")
	}
	write("test")
	if _, err = originPublicReadTrust(m); err == nil {
		t.Fatal("fixture trust accepted for public canary")
	}
}

type originPublicRoundTripFunc func(*http.Request) (*http.Response, error)

func (f originPublicRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Evidence retains the actual CDN status and route class while excluding secrets and paths.
func TestOriginPublicTraceRedaction(t *testing.T) {
	trace := &originPublicTrace{}
	tr := originPublicTransport{trace: trace, base: originPublicRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Cf-Ray": []string{"abc123def456-HKG"}, "Cf-Cache-Status": []string{"DYNAMIC"}, "Cache-Control": []string{"private, no-store"}, "Authorization": []string{"Bearer must-not-log"}, "Set-Cookie": []string{"session=must-not-log"}}, Body: io.NopCloser(strings.NewReader("must-not-read-body"))}, nil
	})}
	req, _ := http.NewRequest("GET", "https://origin.flashvcp.org/v1/origin/playback/secret-session/secret-asset/full/blocks/segment/1?token=must-not-log", nil)
	req.Header.Set("Authorization", "Bearer must-not-log")
	response, err := tr.RoundTrip(req)
	if err != nil || response.StatusCode != 200 {
		t.Fatal("read-only trace changed HTTP result")
	}
	defer response.Body.Close()
	body, readErr := io.ReadAll(response.Body)
	if readErr != nil || string(body) != "must-not-read-body" {
		t.Fatal("metadata trace consumed or changed response body")
	}
	events := trace.snapshot()
	if len(events) != 1 {
		t.Fatal("actual HTTP response metadata missing")
	}
	e := events[0]
	if e.Route != "media-segment" || e.CacheStatus != "DYNAMIC" || e.CFRay != "abc123def456-HKG" || !e.NoStore {
		t.Fatal("actual no-store media CDN metadata changed or mislabeled")
	}
	raw, _ := json.Marshal(events)
	var publicEvents []map[string]any
	if json.Unmarshal(raw, &publicEvents) != nil || len(publicEvents) != 1 {
		t.Fatal("successful transport evidence missing")
	}
	if _, exists := publicEvents[0]["transportError"]; exists {
		t.Fatal("successful transport invented an error classification")
	}
	if elapsed, ok := publicEvents[0]["elapsedMilliseconds"].(float64); !ok || elapsed < 0 {
		t.Fatal("successful transport elapsed time missing or negative")
	}
	for _, value := range []string{"secret-session", "secret-asset", "must-not-log", "must-not-read-body", "HIT", "MISS", "Authorization", "Set-Cookie"} {
		if strings.Contains(string(raw), value) {
			t.Fatal("trace leaked or invented HTTP evidence")
		}
	}
	poisoned := originPublicTransport{trace: trace, base: originPublicRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Cf-Ray": []string{"token=must-not-log"}, "Cf-Cache-Status": []string{"token=must-not-log"}}}, nil
	})}
	if _, err = poisoned.RoundTrip(req); err != nil {
		t.Fatal(err)
	}
	if event := trace.snapshot()[1]; event.CFRay != "" || event.CacheStatus != "" {
		t.Fatal("untrusted response header leaked into evidence")
	}
	for _, address := range []string{"http://origin.flashvcp.org/v1/origin/session", "https://127.0.0.1/v1/origin/session", "https://origin.flashvcp.org.evil.invalid/v1/origin/session"} {
		unsafe, _ := http.NewRequest("GET", address, nil)
		if _, err = tr.RoundTrip(unsafe); err == nil {
			t.Fatal("non-fixed HTTPS origin reached transport")
		}
	}
}

// The evidence writer must reject raw credentials or renderer key material.
func TestOriginPublicEvidenceGuard(t *testing.T) {
	if err := originPublicGuardEvidence([]byte(`{"protocol":"public-canary/v1","routes":[{"route":"media-key","cacheStatus":"BYPASS"}]}`)); err != nil {
		t.Fatal("safe route class rejected")
	}
	for _, raw := range []string{`{"token":"value"}`, `{"nested":{"authorization":"value"}}`, `{"reports":[{"privateKey":"value"}]}`, `{"CK":"value"}`, `{"kek":"value"}`, `{"jwt":"value"}`, `{"mapRaw":"value"}`, `{"envelope":"value"}`} {
		if originPublicGuardEvidence([]byte(raw)) == nil {
			t.Fatal("secret-shaped evidence payload accepted")
		}
	}
}

// A manifest must not widen the one-episode public canary or shorten worker preparation.
func TestOriginPublicManifestScope(t *testing.T) {
	now := time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)
	good := originPublicTestManifest(t, now)
	if err := good.validate(now); err != nil {
		t.Fatal("valid fixed public canary rejected")
	}
	for _, tc := range []struct {
		name string
		edit func(*originPublicManifest)
	}{
		{"fixture-protocol", func(m *originPublicManifest) { m.Protocol = "vcp.origin.acceptance/v1" }},
		{"operator-widened", func(m *originPublicManifest) { m.OperatorID = "other" }},
		{"drama-widened", func(m *originPublicManifest) { m.Drama = "other" }},
		{"second-episode", func(m *originPublicManifest) { m.Episode = "ep-7683830067872418840-2" }},
		{"relative-trust", func(m *originPublicManifest) { m.PublicTrustFile = "trust.json" }},
		{"bad-hash", func(m *originPublicManifest) { m.PublicTrustSHA256 = strings.Repeat("A", 64) }},
		{"insufficient-worker-time", func(m *originPublicManifest) { m.Deadline = now.Add(179 * time.Second) }},
		{"unbounded-run", func(m *originPublicManifest) { m.Deadline = now.Add(11 * time.Minute) }},
		{"relative-output", func(m *originPublicManifest) { m.OutputDirectory = ".tmp/evidence" }},
		{"output-clobbers-trust", func(m *originPublicManifest) { m.OutputDirectory = m.PublicTrustFile }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := good
			tc.edit(&bad)
			if bad.validate(now) == nil {
				t.Fatal("unsafe public canary manifest accepted")
			}
		})
	}
}

// Extra fields and multiple JSON documents cannot smuggle fixture/URL/secret inputs.
func TestOriginPublicManifestStrictJSON(t *testing.T) {
	now := time.Now()
	m := originPublicTestManifest(t, now)
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "manifest.json")
	for _, extra := range []string{`,"stationOrigin":"https://127.0.0.1"}`, `,"caPemFile":"fixture.pem"}`, `,"token":"must-not-log"}`, `,"protocol":"public-canary/v1"}`, `} {}`} {
		poisoned := append(append([]byte(nil), raw[:len(raw)-1]...), extra...)
		if err = os.WriteFile(path, poisoned, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = originPublicReadManifest(path, now); err == nil {
			t.Fatal("ambiguous or unknown manifest data accepted")
		}
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = originPublicReadManifest(path, now); err != nil {
		t.Fatal("valid strict manifest rejected")
	}
}

// Transport failures retain only a fixed classification and elapsed time, never error text.
func TestOriginPublicTraceTransportFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"deadline", fmt.Errorf("token=must-not-log: %w", context.DeadlineExceeded), "context_deadline"},
		{"canceled", fmt.Errorf("Bearer must-not-log: %w", context.Canceled), "canceled"},
		{"dns", &net.DNSError{Err: "must-not-log", Name: "secret-host.invalid"}, "dns"},
		{"tls", tls.RecordHeaderError{Msg: "must-not-log"}, "tls"},
		{"network-timeout", &net.OpError{Op: "must-not-log", Net: "tcp", Err: syscall.ETIMEDOUT}, "net_timeout"},
		{"connection", &net.OpError{Op: "must-not-log", Net: "tcp", Err: syscall.ECONNREFUSED}, "connection"},
		{"other", errors.New("Bearer must-not-log https://secret.invalid/path?token=must-not-log"), "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trace := &originPublicTrace{}
			transport := originPublicTransport{trace: trace, base: originPublicRoundTripFunc(func(*http.Request) (*http.Response, error) { return nil, tc.err })}
			req, _ := http.NewRequest("GET", "https://origin.flashvcp.org/v1/origin/playback/secret-session/secret-asset/full/playlist?token=must-not-log", nil)
			response, err := transport.RoundTrip(req)
			if response != nil || err != tc.err {
				t.Fatal("trace changed the actual failed transport result")
			}
			raw, marshalErr := json.Marshal(trace.snapshot())
			if marshalErr != nil || originPublicGuardEvidence(raw) != nil {
				t.Fatal("failed transport evidence is not safe JSON")
			}
			var events []map[string]any
			if json.Unmarshal(raw, &events) != nil || len(events) != 1 {
				t.Fatal("failed transport event missing")
			}
			event := events[0]
			if event["transportError"] != tc.want || event["status"] != float64(0) || event["route"] != "media-playlist" {
				t.Fatal("failed transport classification missing or changed")
			}
			elapsed, ok := event["elapsedMilliseconds"].(float64)
			if !ok || elapsed < 0 {
				t.Fatal("failed transport elapsed time missing or negative")
			}
			for _, secret := range []string{"must-not-log", "secret-host", "secret-session", "secret-asset", "secret.invalid", "Bearer"} {
				if strings.Contains(string(raw), secret) {
					t.Fatal("transport error text or request details leaked")
				}
			}
		})
	}
}

// Native event observations cannot leak URLs, engine descriptions or arbitrary notice text.
func TestOriginPublicPageMetadataRedaction(t *testing.T) {
	for _, tc := range []struct{ address, want string }{
		{"https://origin.flashvcp.org/origin-player.html", "fixed_document"},
		{"", "blank"}, {"about:blank", "blank"},
		{"https://origin.flashvcp.org/origin-player.html?token=must-not-log", "other"},
		{"https://secret.invalid/private", "other"},
	} {
		if got := originPublicPageURLClass(tc.address); got != tc.want {
			t.Fatal("page URL classification lost its exact pin or exported an unsafe value")
		}
	}
	trace := &originPublicPageTrace{started: time.Now()}
	trace.record("did-fail-load", "https://secret.invalid/?token=must-not-log", 14, "Bearer must-not-log")
	trace.record("render-gone", "about:blank", 0, "crashed")
	trace.record("render-gone", "", 0, "must-not-log")
	trace.record("must-not-log", "", 0, "must-not-log")
	events := trace.snapshot()
	if len(events) != 4 || events[0].Event != "did-fail-load" || events[0].URLClass != "other" || events[0].Code != 14 || events[0].Reason != "other" || events[1].Reason != "crashed" || events[2].Reason != "other" || events[3].Event != "other" {
		t.Fatal("native event metadata classification missing or changed")
	}
	raw, err := json.Marshal(events)
	if err != nil || originPublicGuardEvidence(raw) != nil {
		t.Fatal("native event metadata is not safe JSON")
	}
	for _, secret := range []string{"must-not-log", "secret.invalid", "Bearer", "token="} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("native event metadata leaked text or a URL")
		}
	}
}

// Only known native notices are retained as fixed categories.
func TestOriginPublicNoticeClassification(t *testing.T) {
	for _, tc := range []struct{ notice, want string }{
		{"固定播放器加载失败。", "document_load_failed"},
		{"播放会话已到期。", "session_expired"},
		{"播放校验失败，已停止本次会话。", "playback_validation_failed"},
		{"原生播放器不可用。", "native_player_unavailable"},
		{"播放会话已验证，正在加载固定播放器。", "admitted_loading_document"},
		{"本集准备中或原生播放信任配置不可用；尚未加载播放器。", "admission_unavailable"},
		{"正在请求本集准备…", "preparing"},
		{"", ""}, {"Bearer must-not-log", "other"},
	} {
		if got := originPublicNotice(tc.notice); got != tc.want {
			t.Fatal("notice classification missing or unsafe")
		}
	}
}

// Network stages expose timing and fixed errors without DNS, peer or TLS identity data.
func TestOriginPublicTraceNetworkPhases(t *testing.T) {
	trace := &originPublicTrace{}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	transport := originPublicTransport{trace: trace, base: originPublicRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if observed := httptrace.ContextClientTrace(req.Context()); observed != nil {
			observed.DNSStart(httptrace.DNSStartInfo{Host: "must-not-log.invalid"})
			observed.DNSDone(httptrace.DNSDoneInfo{})
			observed.ConnectStart("tcp", "must-not-log:443")
			observed.ConnectDone("tcp", "must-not-log:443", nil)
			observed.TLSHandshakeStart()
			observed.TLSHandshakeDone(tls.ConnectionState{ServerName: "must-not-log.invalid"}, nil)
			observed.GotConn(httptrace.GotConnInfo{Reused: true})
			observed.WroteRequest(httptrace.WroteRequestInfo{})
			observed.GotFirstResponseByte()
		}
		return nil, errors.New("net/http: request canceled must-not-log")
	})}
	req, _ := http.NewRequestWithContext(canceled, "GET", "https://origin.flashvcp.org/v1/origin/playback/secret/asset/full/playlist", nil)
	_, _ = transport.RoundTrip(req)
	raw, err := json.Marshal(trace.snapshot())
	if err != nil || originPublicGuardEvidence(raw) != nil {
		t.Fatal("network phase evidence is unsafe")
	}
	var events []struct {
		RequestContextError string `json:"requestContextError"`
		TransportPhases     []struct {
			Phase               string `json:"phase"`
			ElapsedMilliseconds int64  `json:"elapsedMilliseconds"`
			ConnectionReused    bool   `json:"connectionReused"`
		} `json:"transportPhases"`
	}
	if json.Unmarshal(raw, &events) != nil || len(events) != 1 || events[0].RequestContextError != "canceled" {
		t.Fatal("request context classification missing")
	}
	phases := events[0].TransportPhases
	want := []string{"dns-start", "dns-done", "connect-start", "connect-done", "tls-start", "tls-done", "connection-ready", "request-written", "first-response-byte"}
	if len(phases) != len(want) {
		t.Fatal("network phases missing")
	}
	for i, phase := range phases {
		if phase.Phase != want[i] || phase.ElapsedMilliseconds < 0 {
			t.Fatal("network phase ordering or time changed")
		}
	}
	if !phases[6].ConnectionReused {
		t.Fatal("actual connection reuse evidence missing")
	}
	if strings.Contains(string(raw), "must-not-log") || strings.Contains(string(raw), "secret") {
		t.Fatal("network metadata leaked addresses or TLS identity")
	}
}

type originPublicTestBody struct {
	reader     io.Reader
	closeErr   error
	closeCount int
}

func (b *originPublicTestBody) Read(p []byte) (int, error) { return b.reader.Read(p) }
func (b *originPublicTestBody) Close() error               { b.closeCount++; return b.closeErr }

// Body observation delegates reads and close exactly, retaining counts without any bytes.
func TestOriginPublicTraceBodyReadObservation(t *testing.T) {
	trace := &originPublicTrace{}
	closeErr := errors.New("must-not-log close token=private")
	body := &originPublicTestBody{reader: strings.NewReader("must-not-log payload"), closeErr: closeErr}
	response := &http.Response{StatusCode: 200, Header: http.Header{}, Body: body}
	transport := originPublicTransport{trace: trace, base: originPublicRoundTripFunc(func(*http.Request) (*http.Response, error) { return response, nil })}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://origin.flashvcp.org/v1/origin/playback/private/asset/full/blocks/segment/0/0", nil)
	got, err := transport.RoundTrip(req)
	if err != nil || got != response {
		t.Fatal("body observation changed the HTTP response")
	}
	before, _ := json.Marshal(trace.snapshot())
	var initial []struct {
		BodyRead *struct {
			Bytes  int64 `json:"bytes"`
			Closed bool  `json:"closed"`
		} `json:"bodyRead"`
	}
	if json.Unmarshal(before, &initial) != nil || len(initial) != 1 || initial[0].BodyRead == nil || initial[0].BodyRead.Bytes != 0 || initial[0].BodyRead.Closed {
		t.Fatal("observer read or closed a body before its caller")
	}
	raw, readErr := io.ReadAll(got.Body)
	if readErr != nil || string(raw) != "must-not-log payload" {
		t.Fatal("observer consumed or changed body bytes")
	}
	cancel()
	if got.Body.Close() != closeErr || body.closeCount != 1 {
		t.Fatal("observer changed the delegated close result")
	}
	evidence, marshalErr := json.Marshal(trace.snapshot())
	if marshalErr != nil || originPublicGuardEvidence(evidence) != nil || strings.Contains(string(evidence), "must-not-log") || strings.Contains(string(evidence), "token=") {
		t.Fatal("body evidence leaked bytes or error text")
	}
	var events []struct {
		BodyRead struct {
			Bytes             int64  `json:"bytes"`
			ReadMilliseconds  int64  `json:"readMilliseconds"`
			EOF               bool   `json:"eof"`
			Closed            bool   `json:"closed"`
			CloseError        string `json:"closeError"`
			CloseContextError string `json:"closeContextError"`
		} `json:"bodyRead"`
	}
	if json.Unmarshal(evidence, &events) != nil || len(events) != 1 {
		t.Fatal("body observation missing")
	}
	observed := events[0].BodyRead
	if observed.Bytes != 20 || observed.ReadMilliseconds < 0 || !observed.EOF || !observed.Closed || observed.CloseError != "other" || observed.CloseContextError != "canceled" {
		t.Fatal("body completion counts or context evidence changed")
	}
}

// Document diagnostics accept only the exact boolean shape and never retain arbitrary data.
func TestOriginPublicDocumentSnapshotShape(t *testing.T) {
	good := `{"probeSucceeded":true,"locationIsFixed":true,"hasVideo":true,"hasPinnedScript":true,"titleIsOriginPlayer":true,"cloudflareErrorDetails":false,"cloudflareChallenge":false,"hasError1010":false,"hasError502":false,"hasError1033":false}`
	snapshot, ok := originPublicParseDocumentSnapshot([]byte(good))
	if !ok || !snapshot.ProbeSucceeded || !snapshot.LocationIsFixed || !snapshot.HasVideo || !snapshot.HasPinnedScript || !snapshot.TitleIsOriginPlayer || snapshot.CloudflareErrorDetails || snapshot.CloudflareChallenge || snapshot.HasError1010 || snapshot.HasError502 {
		t.Fatal("fixed boolean document snapshot rejected")
	}
	for _, bad := range []string{strings.Replace(good, `"hasVideo":true`, `"hasVideo":"must-not-log"`, 1), strings.Replace(good, `"hasVideo":true`, `"hasVideo":null`, 1), strings.Replace(good, `"hasVideo":true,`, "", 1), strings.Replace(good, `"hasVideo":true`, `"hasVideo":1`, 1), strings.TrimSuffix(good, "}") + `,"body":"must-not-log"}`} {
		if _, ok := originPublicParseDocumentSnapshot([]byte(bad)); ok {
			t.Fatal("non-boolean or unknown document data accepted")
		}
	}
	raw, err := json.Marshal(snapshot)
	if err != nil || originPublicGuardEvidence(raw) != nil || strings.Contains(string(raw), "must-not-log") {
		t.Fatal("unsafe document snapshot output")
	}
}

// Native load descriptions produce only fixed categories, including code zero.
func TestOriginPublicLoadErrorClassification(t *testing.T) {
	zero, err := json.Marshal(originPublicPageEvent{Event: "did-fail-load", Code: 0})
	if err != nil || !strings.Contains(string(zero), `"code":0`) {
		t.Fatal("native failure code zero was omitted")
	}
	for _, tc := range []struct {
		description string
		code        int
		want        string
	}{
		{"navigation failed (COREWEBVIEW2_WEB_ERROR_STATUS 0)", 0, "navigation_failed"},
		{"navigation failed (COREWEBVIEW2_WEB_ERROR_STATUS 7)", 7, "navigation_failed"},
		{"navigation failed (COREWEBVIEW2_WEB_ERROR_STATUS 7)", 0, "other"},
		{"", 0, "unknown"}, {"unknown error", 0, "unknown"},
		{"Bearer must-not-log https://private.invalid", 0, "other"},
	} {
		if originPublicLoadErrorKind(tc.description, tc.code) != tc.want {
			t.Fatal("load error classification missing or unsafe")
		}
	}
}

// Tunnel Error 1033 is retained as a boolean without exporting the error page text.
func TestOriginPublicDocumentSnapshotTunnel1033(t *testing.T) {
	raw := []byte(`{"probeSucceeded":true,"locationIsFixed":true,"hasVideo":false,"hasPinnedScript":false,"titleIsOriginPlayer":false,"cloudflareErrorDetails":true,"cloudflareChallenge":false,"hasError1010":false,"hasError502":false,"hasError1033":true}`)
	snapshot, ok := originPublicParseDocumentSnapshot(raw)
	if !ok {
		t.Fatal("fixed tunnel 1033 boolean shape rejected")
	}
	encoded, err := json.Marshal(snapshot)
	var fields map[string]any
	if err != nil || json.Unmarshal(encoded, &fields) != nil || fields["hasError1033"] != true || originPublicGuardEvidence(encoded) != nil {
		t.Fatal("tunnel 1033 boolean missing or unsafe")
	}
}
