package vcp

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestWindowsProxyParsingAndBypass(t *testing.T) {
	u := parseWindowsProxyString("127.0.0.1:7890", "https")
	if u == nil || u.String() != "http://127.0.0.1:7890" {
		t.Fatalf("single proxy parse failed: %v", u)
	}

	u2 := parseWindowsProxyString("http=127.0.0.1:8080;https=127.0.0.1:8443;socks=127.0.0.1:1080", "https")
	if u2 == nil || u2.String() != "http://127.0.0.1:8443" {
		t.Fatalf("multi-scheme https parse failed: %v", u2)
	}

	uSocks := parseWindowsProxyString("socks=127.0.0.1:1080", "https")
	if uSocks == nil || uSocks.String() != "socks5://127.0.0.1:1080" {
		t.Fatalf("socks proxy parse failed: %v", uSocks)
	}

	pacProxy := parseWinHTTPProxyResult("PROXY 10.0.0.2:3128; DIRECT", "https")
	if pacProxy == nil || pacProxy.String() != "http://10.0.0.2:3128" {
		t.Fatalf("PAC proxy parse failed: %v", pacProxy)
	}
	if pacDirect := parseWinHTTPProxyResult("DIRECT; PROXY 10.0.0.2:3128", "https"); pacDirect != nil {
		t.Fatalf("expected DIRECT when first PAC entry is DIRECT, got %v", pacDirect)
	}

	localTarget, _ := url.Parse("https://intranet/api")
	if !shouldBypassProxy(localTarget, "<local>;*.corp") {
		t.Fatal("expected <local> to bypass dotless hostname")
	}
	lanTarget, _ := url.Parse("https://192.168.1.50:8080/x")
	if !shouldBypassProxy(lanTarget, "127.*;192.168.*;*.internal") {
		t.Fatal("expected wildcard prefix 192.168.* to bypass")
	}
	extTarget, _ := url.Parse("https://api.example.com/v1")
	if shouldBypassProxy(extTarget, "<local>;127.*;*.internal") {
		t.Fatal("did not expect external host to bypass")
	}

	// Verify loopback always bypasses ResolveSystemProxy
	req, _ := http.NewRequest("GET", "http://127.0.0.1:9999/stream/cenc", nil)
	if p, err := ResolveSystemProxy(req); err != nil || p != nil {
		t.Fatalf("expected loopback request to bypass system proxy, got %v %v", p, err)
	}

	// Verify bad proxy cooldown expiry
	prevNow := proxyNowFn
	baseNow := time.Unix(1700000000, 0)
	proxyNowFn = func() time.Time { return baseNow }
	defer func() { proxyNowFn = prevNow }()

	testProxy, _ := url.Parse("http://127.0.0.1:59999")
	markProxyFailed(testProxy)
	if !isProxyInCooldown(testProxy) {
		t.Fatal("expected proxy in cooldown immediately after markProxyFailed")
	}
	proxyNowFn = func() time.Time { return baseNow.Add(badProxyCooldown + time.Second) }
	if isProxyInCooldown(testProxy) {
		t.Fatal("expected proxy cooldown to expire after cooldown duration")
	}
}
