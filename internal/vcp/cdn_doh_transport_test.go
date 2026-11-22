package vcp

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

func newTestTLSSelfSignedCert(t *testing.T, dnsName string, ip net.IP) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{dnsName},
		IPAddresses:  []net.IP{ip},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  priv,
	}, pool
}

func TestResilientCDNTransportDoHAndBadProxyFailover(t *testing.T) {
	cert, pool := newTestTLSSelfSignedCert(t, "cdn.mock.local", net.ParseIP("127.0.0.1"))

	var cdnHits int32
	cdnSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&cdnHits, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("cdn-ok"))
	}))
	cdnSrv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	cdnSrv.StartTLS()
	defer cdnSrv.Close()

	_, cdnPort, _ := net.SplitHostPort(stringsTrimPrefix(cdnSrv.URL, "https://"))

	var dohHits int32
	dohSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&dohHits, 1)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"Status": 0,
			"Answer": []map[string]interface{}{
				{"type": 1, "TTL": 120, "data": "127.0.0.1"},
			},
		})
	}))
	defer dohSrv.Close()

	var baseDialCalls int32
	base := &http.Transport{
		Proxy:           nil,
		TLSClientConfig: &tls.Config{RootCAs: pool},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			atomic.AddInt32(&baseDialCalls, 1)
			return nil, errors.New("simulated regional ISP blackhole")
		},
	}

	rt := NewResilientCDNTransport(base)
	rt.resolver = newDoHResolver(dohSrv.URL)
	rt.resolver.ipFilter = func(raw string) (string, bool) {
		if raw == "127.0.0.1" {
			return raw, true
		}
		return isUsablePublicIPv4(raw)
	}
	// Inject a broken system proxy URL that refuses connections, verifying automatic cooldown & failover
	deadProxy, _ := url.Parse("http://127.0.0.1:1")
	defer clearProxyCooldown(deadProxy)
	rt.proxyResolver = func(r *http.Request) (*url.URL, error) {
		if isProxyInCooldown(deadProxy) {
			return nil, nil
		}
		return deadProxy, nil
	}

	client := &http.Client{Transport: rt, Timeout: 5 * time.Second}
	targetURL := "https://cdn.mock.local:" + cdnPort + "/clip.mp4"

	// First request: dead proxy fails -> marked cooldown -> base dial fails -> DoH returns 127.0.0.1 -> succeeds & pins preferred!
	resp1, err := client.Get(targetURL)
	if err != nil {
		t.Fatalf("first resilient GET failed: %v", err)
	}
	b1, _ := io.ReadAll(resp1.Body)
	resp1.Body.Close()
	if string(b1) != "cdn-ok" {
		t.Fatalf("unexpected body: %q", string(b1))
	}
	if !isProxyInCooldown(deadProxy) {
		t.Fatal("expected unreachable proxy to enter cooldown")
	}
	if atomic.LoadInt32(&dohHits) == 0 {
		t.Fatal("expected DoH lookup on primary dial failure")
	}

	baseCallsAfterFirst := atomic.LoadInt32(&baseDialCalls)
	dohCallsAfterFirst := atomic.LoadInt32(&dohHits)

	// Second request: bypasses dead proxy & failing base dial, directly hits pinned preferred node!
	resp2, err := client.Get(targetURL)
	if err != nil {
		t.Fatalf("second pinned GET failed: %v", err)
	}
	b2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if string(b2) != "cdn-ok" {
		t.Fatalf("unexpected second body: %q", string(b2))
	}
	if atomic.LoadInt32(&baseDialCalls) != baseCallsAfterFirst || atomic.LoadInt32(&dohHits) != dohCallsAfterFirst {
		t.Fatalf("expected preferred IP reuse without re-querying DoH/base, deltaBase=%d deltaDoH=%d",
			atomic.LoadInt32(&baseDialCalls)-baseCallsAfterFirst, atomic.LoadInt32(&dohHits)-dohCallsAfterFirst)
	}
}

func stringsTrimPrefix(s, p string) string {
	if len(s) >= len(p) && s[:len(p)] == p {
		return s[len(p):]
	}
	return s
}
