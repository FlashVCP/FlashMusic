package vcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	dohDefaultTimeout    = 3 * time.Second
	dohMinTTL            = 60 * time.Second
	dohMaxTTL            = 10 * time.Minute
	maxCDNProbeAddresses = 4
)

var defaultDoHEndpoints = []string{
	"https://223.5.5.5/resolve",
	"https://dns.alidns.com/resolve",
	"https://doh.pub/dns-query",
}

type dohCacheEntry struct {
	addresses []string
	expires   time.Time
}

type dohResolver struct {
	client    *http.Client
	endpoints []string
	now       func() time.Time
	ipFilter  func(string) (string, bool)
	mu        sync.Mutex
	cache     map[string]dohCacheEntry
	inFlight  map[string]chan struct{}
}

func newDoHResolver(endpoints ...string) *dohResolver {
	ep := endpoints
	if len(ep) == 0 {
		ep = defaultDoHEndpoints
	}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   2500 * time.Millisecond,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   2500 * time.Millisecond,
		ResponseHeaderTimeout: dohDefaultTimeout,
		MaxIdleConns:          8,
		IdleConnTimeout:       60 * time.Second,
	}
	return &dohResolver{
		client: &http.Client{
			Timeout:   dohDefaultTimeout,
			Transport: transport,
		},
		endpoints: ep,
		now:       time.Now,
		cache:     make(map[string]dohCacheEntry),
		inFlight:  make(map[string]chan struct{}),
	}
}

func isUsablePublicIPv4(raw string) (string, bool) {
	ip := net.ParseIP(strings.TrimSpace(raw))
	if ip == nil {
		return "", false
	}
	v4 := ip.To4()
	if v4 == nil || !v4.IsGlobalUnicast() || v4.IsPrivate() || v4.IsLoopback() || v4.IsLinkLocalUnicast() || v4.IsMulticast() {
		return "", false
	}
	return v4.String(), true
}

func (r *dohResolver) lookupEntry(ctx context.Context, host, subnet string) (dohCacheEntry, error) {
	cacheKey := strings.ToLower(strings.TrimSpace(host)) + "|" + subnet
	for {
		r.mu.Lock()
		if entry, ok := r.cache[cacheKey]; ok && r.now().Before(entry.expires) {
			r.mu.Unlock()
			return entry, nil
		}
		if waitCh := r.inFlight[cacheKey]; waitCh != nil {
			r.mu.Unlock()
			select {
			case <-waitCh:
				continue
			case <-ctx.Done():
				return dohCacheEntry{}, ctx.Err()
			}
		}
		ch := make(chan struct{})
		r.inFlight[cacheKey] = ch
		r.mu.Unlock()

		entry, err := r.query(ctx, host, subnet)

		r.mu.Lock()
		if err == nil {
			r.cache[cacheKey] = entry
		}
		close(ch)
		delete(r.inFlight, cacheKey)
		r.mu.Unlock()
		return entry, err
	}
}

func (r *dohResolver) query(ctx context.Context, host, subnet string) (dohCacheEntry, error) {
	lastErr := errors.New("doh returned no usable public IPv4")
	for _, ep := range r.endpoints {
		if ctx.Err() != nil {
			return dohCacheEntry{}, ctx.Err()
		}
		u, err := url.Parse(ep)
		if err != nil {
			continue
		}
		q := u.Query()
		q.Set("name", host)
		q.Set("type", "A")
		if subnet != "" {
			q.Set("edns_client_subnet", subnet)
		}
		u.RawQuery = q.Encode()

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			continue
		}
		req.Header.Set("Accept", "application/dns-json")
		resp, err := r.client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		var payload struct {
			Status int `json:"Status"`
			Answer []struct {
				Type int    `json:"type"`
				TTL  int    `json:"TTL"`
				Data string `json:"data"`
			} `json:"Answer"`
		}
		decErr := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&payload)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || decErr != nil || payload.Status != 0 {
			lastErr = fmt.Errorf("doh query failed: status=%d apiStatus=%d", resp.StatusCode, payload.Status)
			continue
		}

		minTTL := int(dohMaxTTL / time.Second)
		seen := make(map[string]bool)
		addrs := make([]string, 0, len(payload.Answer))
		for _, ans := range payload.Answer {
			if ans.Type != 1 {
				continue
			}
			filterFn := r.ipFilter
			if filterFn == nil {
				filterFn = isUsablePublicIPv4
			}
			ipStr, ok := filterFn(ans.Data)
			if !ok || seen[ipStr] {
				continue
			}
			seen[ipStr] = true
			addrs = append(addrs, ipStr)
			if ans.TTL > 0 && ans.TTL < minTTL {
				minTTL = ans.TTL
			}
		}
		if len(addrs) == 0 {
			lastErr = errors.New("doh answer contained no valid public IPv4")
			continue
		}
		ttl := time.Duration(minTTL) * time.Second
		if ttl < dohMinTTL {
			ttl = dohMinTTL
		} else if ttl > dohMaxTTL {
			ttl = dohMaxTTL
		}
		return dohCacheEntry{
			addresses: addrs,
			expires:   r.now().Add(ttl),
		}, nil
	}
	return dohCacheEntry{}, lastErr
}

type cdnRouteEntry struct {
	address string
	expires time.Time
}

// ResilientCDNTransport wraps a base *http.Transport with system/PAC proxy auto-resolution
// (with fast direct failover if the system proxy is unreachable) and DoH alternate-IP failover.
type ResilientCDNTransport struct {
	base            *http.Transport
	resolver        *dohResolver
	proxyResolver   func(*http.Request) (*url.URL, error)
	now             func() time.Time
	mu              sync.Mutex
	transports      map[string]*http.Transport
	proxyTransports map[string]*http.Transport
	preferred       map[string]cdnRouteEntry
}

// NewResilientCDNTransport builds a resilient HTTPS transport backed by system/PAC proxy routing
// (auto-falling back to direct connection on proxy failure) and DoH alternate IP fallback.
func NewResilientCDNTransport(base *http.Transport) *ResilientCDNTransport {
	var proxyFn func(*http.Request) (*url.URL, error)
	if base == nil {
		base = &http.Transport{
			Proxy:                 nil,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 8 * time.Second,
			MaxIdleConns:          32,
			MaxIdleConnsPerHost:   8,
			IdleConnTimeout:       60 * time.Second,
		}
		proxyFn = ResolveSystemProxy
	} else if base.Proxy == nil {
		proxyFn = ResolveSystemProxy
	}
	return &ResilientCDNTransport{
		base:            base,
		resolver:        newDoHResolver(),
		proxyResolver:   proxyFn,
		now:             time.Now,
		transports:      make(map[string]*http.Transport),
		proxyTransports: make(map[string]*http.Transport),
		preferred:       make(map[string]cdnRouteEntry),
	}
}

func canReplayRequestForFallback(req *http.Request) bool {
	if req == nil {
		return false
	}
	if req.Method == http.MethodGet || req.Method == http.MethodHead || req.Body == nil {
		return true
	}
	if req.GetBody != nil {
		newBody, err := req.GetBody()
		if err == nil {
			req.Body = newBody
			return true
		}
	}
	return false
}

func (t *ResilientCDNTransport) proxyTransportFor(proxyURL *url.URL) *http.Transport {
	key := strings.ToLower(proxyURL.String())
	t.mu.Lock()
	defer t.mu.Unlock()
	if tr := t.proxyTransports[key]; tr != nil {
		return tr
	}
	tr := t.base.Clone()
	tr.Proxy = http.ProxyURL(proxyURL)
	t.proxyTransports[key] = tr
	return tr
}

func shouldBypassCDNDoH(req *http.Request) bool {
	if req == nil || req.URL == nil {
		return true
	}
	if !strings.EqualFold(req.URL.Scheme, "https") {
		return true
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		return true
	}
	host := strings.ToLower(req.URL.Hostname())
	if host == "" || host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return true
	}
	return false
}

// RoundTrip executes the request via active system/PAC proxy when healthy, falling back to
// direct connection and DoH-resolved IPs on failure.
func (t *ResilientCDNTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.proxyResolver != nil {
		if proxyURL, err := t.proxyResolver(req); err == nil && proxyURL != nil {
			resp, pErr := t.proxyTransportFor(proxyURL).RoundTrip(req)
			if pErr == nil {
				clearProxyCooldown(proxyURL)
				return resp, nil
			}
			if req.Context().Err() != nil {
				return nil, req.Context().Err()
			}
			// Mark dead/unreachable proxy for cooldown and transparently fail over to direct / DoH.
			markProxyFailed(proxyURL)
			if !canReplayRequestForFallback(req) {
				return nil, pErr
			}
		}
	}

	if shouldBypassCDNDoH(req) {
		return t.base.RoundTrip(req)
	}

	host := strings.ToLower(req.URL.Hostname())
	routeKey := req.URL.Host
	t.mu.Lock()
	pref := t.preferred[routeKey]
	t.mu.Unlock()

	tried := make(map[string]bool)
	var err error
	var resp *http.Response

	if pref.address != "" && t.now().Before(pref.expires) {
		tried[pref.address] = true
		resp, err = t.roundTripIP(req, host, pref.address)
		if err == nil {
			return resp, nil
		}
		t.mu.Lock()
		if cur, ok := t.preferred[routeKey]; ok && cur.address == pref.address {
			delete(t.preferred, routeKey)
		}
		t.mu.Unlock()
	} else {
		resp, err = t.base.RoundTrip(req)
		if err == nil {
			return resp, nil
		}
	}

	if req.Context().Err() != nil {
		return nil, req.Context().Err()
	}

	lastErr := err
	for _, subnet := range []string{"", "114.114.114.0/24"} {
		entry, lookupErr := t.resolver.lookupEntry(req.Context(), host, subnet)
		if lookupErr != nil {
			if req.Context().Err() != nil {
				return nil, req.Context().Err()
			}
			continue
		}
		for _, addr := range entry.addresses {
			if tried[addr] || len(tried) >= maxCDNProbeAddresses {
				continue
			}
			tried[addr] = true
			resp, err = t.roundTripIP(req, host, addr)
			if err == nil {
				t.mu.Lock()
				t.preferred[routeKey] = cdnRouteEntry{address: addr, expires: entry.expires}
				t.mu.Unlock()
				return resp, nil
			}
			if req.Context().Err() != nil {
				return nil, req.Context().Err()
			}
			lastErr = err
		}
	}
	return nil, lastErr
}

func (t *ResilientCDNTransport) roundTripIP(req *http.Request, sniHost, targetIP string) (*http.Response, error) {
	pinned := t.pinnedTransport(sniHost, targetIP)
	return pinned.RoundTrip(req)
}

func (t *ResilientCDNTransport) pinnedTransport(sniHost, targetIP string) *http.Transport {
	key := sniHost + "|" + targetIP
	t.mu.Lock()
	defer t.mu.Unlock()
	if tr := t.transports[key]; tr != nil {
		return tr
	}
	tr := t.base.Clone()
	if tr.TLSClientConfig != nil {
		cfg := tr.TLSClientConfig.Clone()
		if cfg.ServerName == "" {
			cfg.ServerName = sniHost
		}
		tr.TLSClientConfig = cfg
	}
	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		_, port, err := net.SplitHostPort(addr)
		if err != nil || port == "" {
			port = "443"
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort(targetIP, port))
	}
	t.transports[key] = tr
	return tr
}
