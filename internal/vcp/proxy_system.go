package vcp

import (
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	pacCacheTTL      = 30 * time.Second
	badProxyCooldown = 60 * time.Second
)

type pacCacheEntry struct {
	proxyStr string
	bypass   string
	expires  time.Time
}

var (
	proxyStateMu  sync.Mutex
	pacResultCache = make(map[string]pacCacheEntry)
	badProxyUntil  = make(map[string]time.Time)
	proxyNowFn     = time.Now
)

// ResolveSystemProxy inspects environment proxies and platform system/PAC proxy settings.
// Returns nil if the target should connect directly or if the resolved proxy is in cooldown.
func ResolveSystemProxy(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	host := strings.ToLower(strings.TrimSpace(req.URL.Hostname()))
	if isLoopbackHost(host) {
		return nil, nil
	}

	if envProxy, err := http.ProxyFromEnvironment(req); err == nil && envProxy != nil {
		if !isProxyInCooldown(envProxy) {
			return envProxy, nil
		}
		return nil, nil
	}

	proxyURL, err := resolvePlatformSystemProxy(req)
	if err != nil || proxyURL == nil {
		return nil, err
	}
	if isProxyInCooldown(proxyURL) {
		return nil, nil
	}
	return proxyURL, nil
}

func markProxyFailed(proxyURL *url.URL) {
	if proxyURL == nil {
		return
	}
	key := strings.ToLower(proxyURL.String())
	if key == "" {
		return
	}
	proxyStateMu.Lock()
	badProxyUntil[key] = proxyNowFn().Add(badProxyCooldown)
	proxyStateMu.Unlock()
}

func clearProxyCooldown(proxyURL *url.URL) {
	if proxyURL == nil {
		return
	}
	key := strings.ToLower(proxyURL.String())
	if key == "" {
		return
	}
	proxyStateMu.Lock()
	delete(badProxyUntil, key)
	proxyStateMu.Unlock()
}

func isProxyInCooldown(proxyURL *url.URL) bool {
	if proxyURL == nil {
		return false
	}
	key := strings.ToLower(proxyURL.String())
	if key == "" {
		return false
	}
	now := proxyNowFn()
	proxyStateMu.Lock()
	defer proxyStateMu.Unlock()
	until, ok := badProxyUntil[key]
	if !ok {
		return false
	}
	if !now.Before(until) {
		delete(badProxyUntil, key)
		return false
	}
	return true
}

func isLoopbackHost(host string) bool {
	if host == "" || host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

// parseWindowsProxyString parses HKCU ProxyServer strings such as:
// - "127.0.0.1:7890"
// - "http=127.0.0.1:7890;https=127.0.0.1:7891"
// - "socks=127.0.0.1:1080"
func parseWindowsProxyString(raw, targetScheme string) *url.URL {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	targetScheme = strings.ToLower(strings.TrimSpace(targetScheme))

	// Multi-protocol mapping: "http=...;https=...;socks=..."
	if strings.Contains(raw, "=") {
		mapping := make(map[string]string)
		for _, part := range strings.Split(raw, ";") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			kv := strings.SplitN(part, "=", 2)
			if len(kv) != 2 {
				continue
			}
			k := strings.ToLower(strings.TrimSpace(kv[0]))
			v := strings.TrimSpace(kv[1])
			if v != "" {
				mapping[k] = v
			}
		}
		if v := mapping[targetScheme]; v != "" {
			return normalizeProxyURL(v, "http")
		}
		if v := mapping["https"]; v != "" {
			return normalizeProxyURL(v, "http")
		}
		if v := mapping["http"]; v != "" {
			return normalizeProxyURL(v, "http")
		}
		if v := mapping["socks"]; v != "" {
			return normalizeProxyURL(v, "socks5")
		}
		if v := mapping["socks5"]; v != "" {
			return normalizeProxyURL(v, "socks5")
		}
		return nil
	}

	return normalizeProxyURL(raw, "http")
}

// parseWinHTTPProxyResult parses WinHTTP PAC strings such as:
// "PROXY 127.0.0.1:7890; DIRECT" or "SOCKS5 127.0.0.1:1080"
func parseWinHTTPProxyResult(raw, targetScheme string) *url.URL {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var fallback *url.URL
	for _, entry := range strings.Split(raw, ";") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		fields := strings.Fields(entry)
		if len(fields) == 0 {
			continue
		}
		kind := strings.ToUpper(fields[0])
		if kind == "DIRECT" {
			return nil
		}
		if len(fields) < 2 {
			continue
		}
		addr := strings.TrimSpace(fields[1])
		switch kind {
		case "PROXY", "HTTP", "HTTPS":
			if u := normalizeProxyURL(addr, "http"); u != nil {
				return u
			}
		case "SOCKS", "SOCKS5", "SOCKS4":
			if fallback == nil {
				fallback = normalizeProxyURL(addr, "socks5")
			}
		}
	}
	_ = targetScheme
	return fallback
}

func normalizeProxyURL(addr, defaultScheme string) *url.URL {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return nil
	}
	if !strings.Contains(addr, "://") {
		addr = defaultScheme + "://" + addr
	}
	u, err := url.Parse(addr)
	if err != nil || u.Host == "" {
		return nil
	}
	return u
}

// shouldBypassProxy checks Windows ProxyOverride patterns separated by ';'.
func shouldBypassProxy(target *url.URL, override string) bool {
	if target == nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(target.Hostname()))
	if isLoopbackHost(host) {
		return true
	}
	override = strings.TrimSpace(override)
	if override == "" {
		return false
	}
	hostPort := strings.ToLower(strings.TrimSpace(target.Host))
	for _, pat := range strings.Split(override, ";") {
		pat = strings.ToLower(strings.TrimSpace(pat))
		if pat == "" {
			continue
		}
		if pat == "<local>" {
			if !strings.Contains(host, ".") {
				return true
			}
			continue
		}
		if matchWildcardPattern(pat, host) || matchWildcardPattern(pat, hostPort) {
			return true
		}
	}
	return false
}

func matchWildcardPattern(pattern, value string) bool {
	if pattern == "*" {
		return true
	}
	if !strings.Contains(pattern, "*") {
		return pattern == value
	}
	parts := strings.Split(pattern, "*")
	if len(parts) == 2 && parts[0] == "" {
		return strings.HasSuffix(value, parts[1])
	}
	if len(parts) == 2 && parts[1] == "" {
		return strings.HasPrefix(value, parts[0])
	}
	pos := 0
	for i, part := range parts {
		if part == "" {
			continue
		}
		idx := strings.Index(value[pos:], part)
		if idx < 0 {
			return false
		}
		if i == 0 && idx != 0 {
			return false
		}
		pos += idx + len(part)
	}
	if last := parts[len(parts)-1]; last != "" && !strings.HasSuffix(value, last) {
		return false
	}
	return true
}
