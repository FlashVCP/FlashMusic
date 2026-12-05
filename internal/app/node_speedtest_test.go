package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestFetchNodeSpeedtestTargetsPrefersBootstrapAndDefaultsToGuangzhou(t *testing.T) {
	t.Setenv("FLASHMUSIC_SPEEDTEST_URLS", "")

	// 1. Gateway bootstrap returns explicit Guangzhou speedtestUrls
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/node/bootstrap" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":            true,
				"speedtestUrls": []string{"http://81.71.54.153:18909/api/v1/node/speedtest/upload"},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	targets := FetchNodeSpeedtestTargets(srv.URL)
	if len(targets) != 1 || targets[0] != "http://81.71.54.153:18909/api/v1/node/speedtest/upload" {
		t.Fatalf("unexpected bootstrap targets: %#v", targets)
	}

	// 2. Unreachable gateway falls back to Guangzhou BGP rather than HK
	fallback := FetchNodeSpeedtestTargets("http://127.0.0.1:1")
	if len(fallback) != 1 || !strings.Contains(fallback[0], "81.71.54.153") {
		t.Fatalf("expected Guangzhou fallback, got: %#v", fallback)
	}
}

func TestMeasureNodeUploadSpeedStreamsAndReportsServerBytes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/node/speedtest/upload" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		n, _ := io.Copy(io.Discard, r.Body)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":    true,
			"bytes": n,
		})
	}))
	defer srv.Close()

	res := MeasureNodeUploadSpeed(context.Background(), []string{srv.URL + "/api/v1/node/speedtest/upload"}, 400*time.Millisecond)
	if res.UploadMbps <= 0 || res.TotalBytes <= 0 || res.Error != "" {
		t.Fatalf("expected positive upload speed, got: %+v", res)
	}
	if res.Streams != defaultSpeedtestStreams {
		t.Fatalf("expected %d streams, got %d", defaultSpeedtestStreams, res.Streams)
	}
}

func TestClassifyUploadMbpsGrades(t *testing.T) {
	cases := []struct {
		mbps string
		val  float64
	}{
		{"excellent", 24.28},
		{"good", 12.5},
		{"fair", 9.4},
		{"low", 4.09},
		{"failed", 0},
	}
	for _, tc := range cases {
		grade, _ := classifyUploadMbps(tc.val)
		if grade != tc.mbps {
			t.Fatalf("mbps=%.2f expected grade=%s, got=%s", tc.val, tc.mbps, grade)
		}
	}
}

func TestLiveGuangzhouSpeedtestViaHKBootstrap(t *testing.T) {
	if os.Getenv("FLASHMUSIC_RUN_LIVE_SPEEDTEST") != "1" {
		t.Skip("set FLASHMUSIC_RUN_LIVE_SPEEDTEST=1 to run live speedtest against HK bootstrap + GZ BGP")
	}
	targets := FetchNodeSpeedtestTargets("http://149.88.82.48:18909")
	if len(targets) == 0 || !strings.Contains(targets[0], "81.71.54.153") {
		t.Fatalf("expected Guangzhou target from HK bootstrap, got %#v", targets)
	}
	res := MeasureNodeUploadSpeed(context.Background(), targets, 4*time.Second)
	t.Logf("LIVE_SPEEDTEST_RESULT: url=%s mbps=%.2f bytes=%d ms=%d grade=%s advice=%s err=%s",
		res.TargetURL, res.UploadMbps, res.TotalBytes, res.DurationMs, res.Grade, res.Advice, res.Error)
	if res.UploadMbps <= 0 || res.Error != "" {
		t.Fatalf("live speedtest failed: %+v", res)
	}
}

func TestNodeSpeedtest24HourPersistenceCooldown(t *testing.T) {
	t.Setenv("FLASHMUSIC_NODE_STATE_ROOT", t.TempDir())
	a := &app{
		settings: settings{
			NodeLastUploadMbps:  23.74,
			NodeLastSpeedtestAt: time.Now().Add(-2 * time.Hour).Unix(),
			NodeLastSpeedtestIP: "14.20.128.164",
		},
	}
	p := a.getNodeService()
	p.lastNatProbe = &STUNProbeResult{PublicIP: "14.20.128.164"}
	if p.lastUploadSpeed == nil || p.lastUploadSpeed.UploadMbps != 23.74 {
		t.Fatalf("expected persisted speedtest restored, got %+v", p.lastUploadSpeed)
	}
	// Non-forced speedtest within 24h on same IP must return cached result without touching network
	res := a.runNodeUploadSpeedtest(p, "http://127.0.0.1:1", false)
	if res.UploadMbps != 23.74 {
		t.Fatalf("expected cached 23.74 Mbps within 24h cooldown, got %+v", res)
	}

	// Network change (different public IP) bypasses 24h cooldown and triggers fresh probe
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/node/speedtest/upload" && r.Method == http.MethodPost {
			n, _ := io.Copy(io.Discard, r.Body)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "bytes": n})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	t.Setenv("FLASHMUSIC_SPEEDTEST_URLS", srv.URL+"/api/v1/node/speedtest/upload")
	p.lastNatProbe = &STUNProbeResult{PublicIP: "203.0.113.9"}
	res2 := a.runNodeUploadSpeedtest(p, srv.URL, false)
	if res2.Error != "" || res2.PublicIP != "203.0.113.9" || res2.UploadMbps <= 0 {
		t.Fatalf("expected fresh speedtest on network change, got %+v", res2)
	}
}
