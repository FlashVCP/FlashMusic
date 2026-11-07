//go:build windows && fm_origin_acceptance

package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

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
	Method      string `json:"method"`
	Route       string `json:"route"`
	Status      int    `json:"status"`
	CFRay       string `json:"cfRay,omitempty"`
	CacheStatus string `json:"cacheStatus,omitempty"`
	NoStore     bool   `json:"noStore"`
}

type originPublicTrace struct {
	mu     sync.Mutex
	events []originPublicRoute
}

func (r *originPublicTrace) snapshot() []originPublicRoute {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]originPublicRoute(nil), r.events...)
}

type originPublicTransport struct {
	base  http.RoundTripper
	trace *originPublicTrace
}

func (tr originPublicTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || req.URL.User != nil || (req.URL.Host != "open.flashvcp.org" && req.URL.Host != "origin.flashvcp.org") {
		return nil, errors.New("public trace refuses a non-fixed HTTPS origin")
	}
	response, err := tr.base.RoundTrip(req)
	e := originPublicRoute{Method: req.Method, Route: originAcceptanceRouteName(req.URL.Path)}
	switch e.Method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
	default:
		e.Method = "OTHER"
	}
	if response != nil {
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
