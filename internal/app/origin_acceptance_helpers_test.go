//go:build windows && fm_origin_acceptance

package app

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"netease-music-mygo/internal/vcp"
)

// This public manifest identifies an explicitly started backend, never a key or bearer.
type originAcceptanceManifest struct {
	Protocol                 string    `json:"protocol"`
	EvidenceScope            string    `json:"evidenceScope"`
	SourcePath               string    `json:"sourcePath"`
	WorkerOnDemand           bool      `json:"workerOnDemand"`
	StationOrigin            string    `json:"stationOrigin"`
	MediaOrigin              string    `json:"mediaOrigin"`
	IsolatedAPIOrigin        string    `json:"isolatedApiOrigin"`
	EndpointPort             int       `json:"endpointPort"`
	DialAddress              string    `json:"dialAddress"`
	CAPEMFile                string    `json:"caPemFile"`
	PublicTrustFile          string    `json:"publicTrustFile"`
	VideoFile                string    `json:"videoFile"`
	RangesFile               string    `json:"rangesFile"`
	CloudMetadataFixtureFile string    `json:"cloudMetadataFixtureFile"`
	EventsFile               string    `json:"eventsFile"`
	StopFile                 string    `json:"stopFile"`
	OperatorID               string    `json:"operatorId"`
	Drama                    string    `json:"cloudDramaId"`
	Episode                  string    `json:"episodeId"`
	NextEpisode              string    `json:"nextEpisodeId"`
	RevokeFile               string    `json:"revokeFile"`
	RevokeAckFile            string    `json:"revokeAckFile"`
	RevokeScope              string    `json:"revokeScope"`
	RevokeDeniedStatus       int       `json:"revokeDeniedStatus"`
	SourceSHA256             string    `json:"sourceSha256"`
	SourceBytes              int64     `json:"sourceBytes"`
	RangeCount               int       `json:"rangeCount"`
	SourceExpiresAt          time.Time `json:"sourceExpiresAt"`
	Deadline                 time.Time `json:"deadline"`
}

func originAcceptanceReadManifest(path string, now time.Time) (originAcceptanceManifest, error) {
	var m originAcceptanceManifest
	if !filepath.IsAbs(path) {
		return m, errors.New("manifest must be an explicit absolute file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return m, errors.New("cannot read public acceptance manifest")
	}
	if len(raw) > 16*1024 {
		return m, errors.New("public acceptance manifest exceeds budget")
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if dec.Decode(&m) != nil || dec.Decode(new(any)) != io.EOF {
		return m, errors.New("invalid public acceptance manifest")
	}
	if err = m.validate(now); err != nil {
		return m, err
	}
	return m, nil
}

func (m originAcceptanceManifest) validate(now time.Time) error {
	if m.Protocol != "vcp.origin.acceptance/v1" || m.EndpointPort < 1 || m.EndpointPort > 65535 || m.EvidenceScope != "isolated-actual-production-runtime-with-test-trust-only" || m.WorkerOnDemand {
		return errors.New("invalid acceptance protocol, scope, worker mode or endpoint port")
	}
	if m.StationOrigin != vcp.OriginStationOrigin || m.MediaOrigin != vcp.OriginMediaOrigin || m.IsolatedAPIOrigin == "" {
		return errors.New("manifest origin pins changed")
	}
	host, port, err := net.SplitHostPort(m.DialAddress)
	ip := net.ParseIP(host)
	if err != nil || ip == nil || !ip.IsLoopback() || port != strconv.Itoa(m.EndpointPort) || m.IsolatedAPIOrigin != m.base() {
		return errors.New("acceptance dial address and isolated API must be loopback at endpointPort")
	}
	if m.SourcePath != "actual-source-prepublished-reuse-ready" || m.SourceSHA256 != "d09b6221afbc12c89baaa21204b72051e3e1bc3aaf633a722cf1e69dd83df404" || m.SourceBytes != 212155406 || m.RangeCount != 73 || !now.Before(m.SourceExpiresAt) {
		return errors.New("accepted full source identity, size, ranges or expiry changed")
	}
	for _, path := range []string{m.CAPEMFile, m.PublicTrustFile} {
		if !filepath.IsAbs(path) {
			return errors.New("CA and public trust must be explicit absolute files")
		}
	}
	validID := regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]{0,127}$`)
	if !validID.MatchString(m.OperatorID) || !validID.MatchString(m.Drama) || !validID.MatchString(m.Episode) || !validID.MatchString(m.NextEpisode) || m.NextEpisode == m.Episode {
		return errors.New("invalid explicit catalog selector")
	}
	if m.RevokeScope != "isolated-operator-guest-sessions" || m.RevokeDeniedStatus != http.StatusUnauthorized || !filepath.IsAbs(m.RevokeFile) || !filepath.IsAbs(m.RevokeAckFile) || m.RevokeFile == m.RevokeAckFile {
		return errors.New("invalid isolated revocation contract")
	}
	if !now.Before(m.Deadline) {
		return errors.New("acceptance backend manifest expired")
	}
	return nil
}

func (m originAcceptanceManifest) base() string {
	return "https://127.0.0.1:" + strconv.Itoa(m.EndpointPort)
}

type originAcceptanceRoute struct {
	Method string `json:"method"`
	Route  string `json:"route"`
	Status int    `json:"status"`
}

type originAcceptanceRoutes struct {
	mu     sync.Mutex
	events []originAcceptanceRoute
}

// The allowlist records route classes, never dynamic selectors, bodies or headers.
func originAcceptanceRouteName(path string) string {
	switch path {
	case "/api/v1/station/dramas":
		return "catalog"
	case "/api/v1/station/guest-sessions":
		return "guest-create"
	case "/api/v1/station/guest-session":
		return "guest-current"
	case "/v1/origin/intent":
		return "origin-intent"
	case "/v1/origin/challenge":
		return "origin-challenge"
	case "/v1/origin/session":
		return "origin-birth"
	}
	if strings.HasPrefix(path, "/api/v1/station/dramas/") {
		if strings.HasSuffix(path, "/preparation-intent") {
			return "prepare"
		}
		if strings.HasSuffix(path, "/episodes") {
			return "episodes"
		}
	}
	if strings.HasPrefix(path, "/v1/origin/sessions/") {
		if strings.HasSuffix(path, "/release") {
			return "release"
		}
		return "origin-current"
	}
	if strings.HasPrefix(path, "/v1/origin/playback/") {
		parts := strings.Split(strings.TrimPrefix(path, "/v1/origin/playback/"), "/")
		if len(parts) >= 4 {
			switch parts[3] {
			case "playlist", "key", "init", "segment":
				return "media-" + parts[3]
			case "blocks":
				if len(parts) >= 5 && (parts[4] == "init" || parts[4] == "segment") {
					return "media-" + parts[4]
				}
				return "media-block"
			}
		}
		return "media-resource"
	}
	return "other"
}

type originAcceptanceTransport struct {
	base   http.RoundTripper
	routes *originAcceptanceRoutes
}

func (tr originAcceptanceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	response, err := tr.base.RoundTrip(req)
	status := 0
	if response != nil {
		status = response.StatusCode
	}
	tr.routes.mu.Lock()
	tr.routes.events = append(tr.routes.events, originAcceptanceRoute{req.Method, originAcceptanceRouteName(req.URL.Path), status})
	tr.routes.mu.Unlock()
	return response, err
}

func (r *originAcceptanceRoutes) snapshot() []originAcceptanceRoute {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]originAcceptanceRoute(nil), r.events...)
}

func (r *originAcceptanceRoutes) succeeded(name string) bool {
	for _, event := range r.snapshot() {
		if event.Route == name && event.Status >= 200 && event.Status < 300 {
			return true
		}
	}
	return false
}

func (r *originAcceptanceRoutes) countSuccess(name string) int {
	count := 0
	for _, event := range r.snapshot() {
		if event.Route == name && event.Status >= 200 && event.Status < 300 {
			count++
		}
	}
	return count
}

func (r *originAcceptanceRoutes) deniedSince(start, status int) bool {
	for i, event := range r.snapshot() {
		if i >= start && event.Status == status && (event.Route == "origin-current" || strings.HasPrefix(event.Route, "media-")) {
			return true
		}
	}
	return false
}

type originAcceptanceRevokeAck struct {
	Protocol     string    `json:"protocol"`
	Scope        string    `json:"scope"`
	At           time.Time `json:"at"`
	RevokedCount int       `json:"revokedCount"`
}

func originAcceptanceReadRevokeAck(path string, requested time.Time) (originAcceptanceRevokeAck, error) {
	var ack originAcceptanceRevokeAck
	info, err := os.Lstat(path)
	if err != nil {
		return ack, err
	}
	if !info.Mode().IsRegular() || info.Size() > 4096 {
		return ack, errors.New("invalid revocation acknowledgement file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ack, err
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if dec.Decode(&ack) != nil || dec.Decode(new(any)) != io.EOF || ack.Protocol != "vcp.origin.acceptance.revoked/v1" || ack.Scope != "isolated-operator-guest-sessions" || ack.RevokedCount < 1 || ack.At.Before(requested.Add(-time.Second)) || ack.At.After(time.Now().Add(time.Second)) {
		return ack, errors.New("invalid revocation acknowledgement")
	}
	return ack, nil
}

func originAcceptanceWaitRevokeAck(ctx context.Context, path string, requested time.Time) (originAcceptanceRevokeAck, error) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		ack, err := originAcceptanceReadRevokeAck(path, requested)
		if err == nil {
			return ack, nil
		}
		select {
		case <-ctx.Done():
			return originAcceptanceRevokeAck{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

func originAcceptanceRequestRevoke(path, ackPath string) error {
	if _, err := os.Lstat(ackPath); !errors.Is(err, os.ErrNotExist) {
		return errors.New("revocation acknowledgement must not preexist")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errors.New("revocation sentinel must be a new regular file")
	}
	_, writeErr := file.WriteString("vcp.origin.acceptance.revoke/v1\n")
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

func originAcceptanceClients(m originAcceptanceManifest, roots *x509.CertPool, routes *originAcceptanceRoutes) (*http.Client, *http.Client, func()) {
	stationTransport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
	mediaTransport := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12, ServerName: "origin.flashvcp.org"},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if address != "origin.flashvcp.org:443" || network != "tcp" {
				return nil, errors.New("test media transport rejects non-fixed origin")
			}
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, m.DialAddress)
		},
	}
	client := func(tr *http.Transport) *http.Client {
		return &http.Client{Transport: originAcceptanceTransport{tr, routes}, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return client(stationTransport), client(mediaTransport), func() { stationTransport.CloseIdleConnections(); mediaTransport.CloseIdleConnections() }
}

// Inline the actual production entry and dependency graph; never inject a bridge or identity key opener.
func originAcceptanceDocument(ctx context.Context, frontend, output string) (string, string, error) {
	if !filepath.IsAbs(frontend) {
		return "", "", errors.New("FLASHMUSIC_ORIGIN_ACCEPTANCE_FRONTEND must be an explicit absolute frontend directory")
	}
	entry := filepath.Join(frontend, "src", "origin-player-entry.ts")
	esbuild := filepath.Join(frontend, "node_modules", "@esbuild", "win32-x64", "esbuild.exe")
	bundle := filepath.Join(output, "origin-player.iife.js")
	cmd := exec.CommandContext(ctx, esbuild, entry, "--bundle", "--format=iife", "--platform=browser", "--target=es2022", "--minify", "--outfile="+bundle, "--log-level=error")
	cmd.Dir = output
	if err := cmd.Run(); err != nil {
		return "", "", errors.New("actual origin frontend esbuild failed; no install or fake player fallback")
	}
	js, err := os.ReadFile(bundle)
	if err != nil {
		return "", "", err
	}
	source, err := os.ReadFile(filepath.Join(frontend, "origin-player.html"))
	if err != nil {
		return "", "", err
	}
	doc, err := originAcceptanceInline(string(source), string(js))
	if err != nil {
		return "", "", err
	}
	hash := sha256.Sum256(js)
	return doc, fmt.Sprintf("%x", hash), nil
}

func originAcceptanceInline(source, js string) (string, error) {
	const entry = `<script type="module" src="/src/origin-player-entry.ts"></script>`
	if strings.Count(source, entry) != 1 || strings.Count(source, "script-src 'self'") != 1 || !strings.Contains(source, `<video id="origin-video"`) || strings.Contains(strings.ToLower(js), "</script") {
		return "", errors.New("origin document shape changed; review test-only inline delivery")
	}
	if strings.Contains(js, "sourceMappingURL=") {
		return "", errors.New("acceptance bundle must be self-contained")
	}
	hash := sha256.Sum256([]byte(js))
	source = strings.Replace(source, "script-src 'self'", "script-src 'sha256-"+base64.StdEncoding.EncodeToString(hash[:])+"'", 1)
	return strings.Replace(source, entry, "<script>"+js+"</script>", 1), nil
}

// Sentinels are exclusive regular files and acknowledgements expose only fixed scope/time/count.
func TestOriginAcceptanceRevocationContract(t *testing.T) {
	dir := t.TempDir()
	request, ackPath := filepath.Join(dir, "REVOKE"), filepath.Join(dir, "revoke-ack.json")
	if err := originAcceptanceRequestRevoke(request, ackPath); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(request)
	if err != nil || string(raw) != "vcp.origin.acceptance.revoke/v1\n" {
		t.Fatal("sentinel wire changed")
	}
	if err := originAcceptanceRequestRevoke(request, ackPath); err == nil {
		t.Fatal("existing sentinel overwritten")
	}
	now := time.Now().UTC()
	ack := originAcceptanceRevokeAck{Protocol: "vcp.origin.acceptance.revoked/v1", Scope: "isolated-operator-guest-sessions", At: now, RevokedCount: 1}
	writeAck := func(value any) {
		t.Helper()
		raw, e := json.Marshal(value)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(ackPath, raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
	writeAck(ack)
	if _, err := originAcceptanceReadRevokeAck(ackPath, now); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*originAcceptanceRevokeAck){
		func(a *originAcceptanceRevokeAck) { a.Protocol = "other" },
		func(a *originAcceptanceRevokeAck) { a.Scope = "production" },
		func(a *originAcceptanceRevokeAck) { a.RevokedCount = 0 },
		func(a *originAcceptanceRevokeAck) { a.At = now.Add(-time.Minute) },
	} {
		bad := ack
		mutate(&bad)
		writeAck(bad)
		if _, err := originAcceptanceReadRevokeAck(ackPath, now); err == nil {
			t.Fatal("invalid acknowledgement accepted")
		}
	}
	writeAck(map[string]any{"protocol": ack.Protocol, "scope": ack.Scope, "at": ack.At, "revokedCount": 1, "secret": "must-not-log"})
	if _, err := originAcceptanceReadRevokeAck(ackPath, now); err == nil {
		t.Fatal("extra acknowledgement field accepted")
	}
	routes := &originAcceptanceRoutes{events: []originAcceptanceRoute{{"GET", "origin-current", 401}, {"POST", "release", 401}, {"GET", "media-segment", 200}}}
	if routes.deniedSince(1, 401) {
		t.Fatal("prior denial or release counted as revoked playback evidence")
	}
	routes.events = append(routes.events, originAcceptanceRoute{"GET", "origin-current", 401})
	if !routes.deniedSince(1, 401) {
		t.Fatal("actual new playback denial not observed")
	}
}

// The real frontend dependency graph must bundle without an injected player or key opener.
func TestOriginAcceptanceBuildRealDocument(t *testing.T) {
	frontend := os.Getenv("FLASHMUSIC_ORIGIN_ACCEPTANCE_FRONTEND")
	if frontend == "" {
		t.Skip("explicit frontend directory required for actual source bundle helper")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	doc, hash, err := originAcceptanceDocument(ctx, frontend, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(hash) != 64 || !strings.Contains(doc, "StationOriginPlayer.Bootstrap") || !strings.Contains(doc, "requestVideoFrameCallback") || !strings.Contains(doc, "script-src 'sha256-") || strings.Contains(doc, `src="/src/origin-player-entry.ts"`) {
		t.Fatal("actual fixed-origin player bundle incomplete")
	}
}

// Expired, non-loopback and ambiguous manifests cannot direct native credential traffic.
func TestOriginAcceptanceManifestValidation(t *testing.T) {
	now := time.Now()
	m := originAcceptanceManifest{Protocol: "vcp.origin.acceptance/v1", EvidenceScope: "isolated-actual-production-runtime-with-test-trust-only", SourcePath: "actual-source-prepublished-reuse-ready", StationOrigin: vcp.OriginStationOrigin, MediaOrigin: vcp.OriginMediaOrigin, IsolatedAPIOrigin: "https://127.0.0.1:31234", EndpointPort: 31234, DialAddress: "127.0.0.1:31234", CAPEMFile: filepath.Join(t.TempDir(), "ca.pem"), PublicTrustFile: filepath.Join(t.TempDir(), "trust.json"), OperatorID: "op", Drama: "drama", Episode: "one", NextEpisode: "two", RevokeFile: filepath.Join(t.TempDir(), "REVOKE"), RevokeAckFile: filepath.Join(t.TempDir(), "revoke-ack.json"), RevokeScope: "isolated-operator-guest-sessions", RevokeDeniedStatus: http.StatusUnauthorized, SourceSHA256: "d09b6221afbc12c89baaa21204b72051e3e1bc3aaf633a722cf1e69dd83df404", SourceBytes: 212155406, RangeCount: 73, SourceExpiresAt: now.Add(time.Minute), Deadline: now.Add(time.Minute)}
	if err := m.validate(now); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*originAcceptanceManifest){
		func(m *originAcceptanceManifest) { m.Protocol = "other" },
		func(m *originAcceptanceManifest) { m.IsolatedAPIOrigin = "https://evil.invalid" },
		func(m *originAcceptanceManifest) { m.StationOrigin = m.base() },
		func(m *originAcceptanceManifest) { m.SourceBytes-- },
		func(m *originAcceptanceManifest) { m.SourceSHA256 = strings.Repeat("0", 64) },
		func(m *originAcceptanceManifest) { m.WorkerOnDemand = true },
		func(m *originAcceptanceManifest) { m.SourceExpiresAt = now },
		func(m *originAcceptanceManifest) { m.DialAddress = "192.0.2.1:31234" },
		func(m *originAcceptanceManifest) { m.DialAddress = "localhost:31234" },
		func(m *originAcceptanceManifest) { m.EndpointPort++ },
		func(m *originAcceptanceManifest) { m.Deadline = now },
		func(m *originAcceptanceManifest) { m.Episode = "../one" },
		func(m *originAcceptanceManifest) { m.NextEpisode = m.Episode },
		func(m *originAcceptanceManifest) { m.RevokeScope = "production" },
		func(m *originAcceptanceManifest) { m.RevokeDeniedStatus = 403 },
		func(m *originAcceptanceManifest) { m.RevokeFile = "relative" },
		func(m *originAcceptanceManifest) { m.RevokeAckFile = m.RevokeFile },
		func(m *originAcceptanceManifest) { m.PublicTrustFile = "relative.json" },
	} {
		bad := m
		mutate(&bad)
		if bad.validate(now) == nil {
			t.Fatal("unsafe manifest accepted")
		}
	}
	path := filepath.Join(t.TempDir(), "public.json")
	raw, _ := json.Marshal(m)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := originAcceptanceReadManifest(path, now); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, []byte(` {}`)...), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := originAcceptanceReadManifest(path, now); err == nil {
		t.Fatal("trailing manifest JSON accepted")
	}
}

// In-memory delivery keeps exact document checks and a single hashed production script.
func TestOriginAcceptanceInlineDocument(t *testing.T) {
	source := `<meta content="default-src 'none'; script-src 'self'; connect-src 'none'"><video id="origin-video" playsinline autoplay></video><script type="module" src="/src/origin-player-entry.ts"></script>`
	doc, err := originAcceptanceInline(source, `(()=>{document.title="real entry"})()`)
	if err != nil || !strings.Contains(doc, "script-src 'sha256-") || strings.Contains(doc, "unsafe-eval") || !strings.Contains(doc, "connect-src 'none'") {
		t.Fatal("inlining weakened document policy")
	}
	if _, err := originAcceptanceInline(source, `</script><script>alert(1)`); err == nil {
		t.Fatal("script terminator accepted")
	}
	if vcp.OriginPlayerDocument != "https://origin.flashvcp.org/origin-player.html" {
		t.Fatal("review exact fixed document before using delivery hook")
	}
}

// Route evidence strips selectors rather than leaking URLs or bearer-bearing request bodies.
func TestOriginAcceptanceRouteSanitization(t *testing.T) {
	for path, want := range map[string]string{
		"/v1/origin/sessions/private-session/release":                  "release",
		"/v1/origin/playback/private-session/asset/full/key/key-id":    "media-key",
		"/v1/origin/playback/private-session/asset/full/segment/0":     "media-segment",
		"/api/v1/station/dramas/drama/episodes/one/preparation-intent": "prepare",
	} {
		if got := originAcceptanceRouteName(path); got != want {
			t.Fatalf("sanitized route = %s, want %s", got, want)
		}
	}
	routes := &originAcceptanceRoutes{}
	station, media, closeClients := originAcceptanceClients(originAcceptanceManifest{DialAddress: "127.0.0.1:1"}, x509.NewCertPool(), routes)
	defer closeClients()
	for _, client := range []*http.Client{station, media} {
		tr := client.Transport.(originAcceptanceTransport).base.(*http.Transport)
		if tr.TLSClientConfig.InsecureSkipVerify || tr.Proxy != nil {
			t.Fatal("test transport must verify TLS without ambient proxy")
		}
	}
	tr := media.Transport.(originAcceptanceTransport).base.(*http.Transport)
	if _, err := tr.DialContext(context.Background(), "tcp", "evil.invalid:443"); err == nil {
		t.Fatal("media dial escaped pinned origin")
	}
}
