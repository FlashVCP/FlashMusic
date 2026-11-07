//go:build windows && fm_origin_acceptance

package app

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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
