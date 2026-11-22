//go:build windows

package vcp

import (
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

const (
	winhttpAccessTypeNoProxy    = 1
	winhttpAccessTypeNamedProxy = 3
	winhttpAutoProxyAutoDetect  = 0x00000001
	winhttpAutoProxyConfigURL   = 0x00000002
	winhttpAutoDetectDHCPAndDNS = 0x00000003
)

type winhttpAutoProxyOptions struct {
	dwFlags                uint32
	dwAutoDetectFlags      uint32
	lpszAutoConfigUrl      *uint16
	lpvReserved            uintptr
	dwReserved             uint32
	fAutoLogonIfChallenged int32
}

type winhttpProxyInfo struct {
	dwAccessType    uint32
	lpszProxy       *uint16
	lpszProxyBypass *uint16
}

var (
	modWinHTTP              = syscall.NewLazyDLL("winhttp.dll")
	procWinHttpOpen         = modWinHTTP.NewProc("WinHttpOpen")
	procWinHttpGetProxy     = modWinHTTP.NewProc("WinHttpGetProxyForUrl")
	procWinHttpCloseHandle  = modWinHTTP.NewProc("WinHttpCloseHandle")
	modKernel32             = syscall.NewLazyDLL("kernel32.dll")
	procGlobalFree          = modKernel32.NewProc("GlobalFree")
)

type windowsInternetSettings struct {
	proxyEnable   uint64
	proxyServer   string
	proxyOverride string
	autoConfigURL string
	autoDetect    uint64
}

func readWindowsInternetSettings() windowsInternetSettings {
	var cfg windowsInternetSettings
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return cfg
	}
	defer key.Close()

	if v, _, err := key.GetIntegerValue("ProxyEnable"); err == nil {
		cfg.proxyEnable = v
	}
	if v, _, err := key.GetStringValue("ProxyServer"); err == nil {
		cfg.proxyServer = strings.TrimSpace(v)
	}
	if v, _, err := key.GetStringValue("ProxyOverride"); err == nil {
		cfg.proxyOverride = strings.TrimSpace(v)
	}
	if v, _, err := key.GetStringValue("AutoConfigURL"); err == nil {
		cfg.autoConfigURL = strings.TrimSpace(v)
	}
	if v, _, err := key.GetIntegerValue("AutoDetect"); err == nil {
		cfg.autoDetect = v
	}
	return cfg
}

func resolvePlatformSystemProxy(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	cfg := readWindowsInternetSettings()

	// 1. PAC / AutoDetect via WinHTTP (cached 30s per target scheme+host)
	if cfg.autoConfigURL != "" || cfg.autoDetect != 0 {
		if pacProxy, bypass, ok := resolveWinHTTPPAC(req.URL.String(), req.URL.Scheme, req.URL.Host, cfg.autoConfigURL, cfg.autoDetect != 0); ok {
			if bypass != "" && shouldBypassProxy(req.URL, bypass) {
				return nil, nil
			}
			if u := parseWinHTTPProxyResult(pacProxy, req.URL.Scheme); u != nil {
				return u, nil
			}
			// PAC explicitly resolved DIRECT
			return nil, nil
		}
	}

	// 2. Static ProxyEnable / ProxyServer / ProxyOverride
	if cfg.proxyEnable != 0 && cfg.proxyServer != "" {
		if shouldBypassProxy(req.URL, cfg.proxyOverride) {
			return nil, nil
		}
		return parseWindowsProxyString(cfg.proxyServer, req.URL.Scheme), nil
	}

	return nil, nil
}

func resolveWinHTTPPAC(targetURL, scheme, host, pacURL string, autoDetect bool) (proxyStr string, bypass string, ok bool) {
	cacheKey := strings.ToLower(pacURL) + "|" + strings.ToLower(scheme) + "|" + strings.ToLower(host)
	now := proxyNowFn()
	proxyStateMu.Lock()
	if cached, hit := pacResultCache[cacheKey]; hit && now.Before(cached.expires) {
		proxyStateMu.Unlock()
		return cached.proxyStr, cached.bypass, true
	}
	proxyStateMu.Unlock()

	if err := modWinHTTP.Load(); err != nil {
		return "", "", false
	}

	uaPtr, err := syscall.UTF16PtrFromString("FlashMusic/1.0")
	if err != nil {
		return "", "", false
	}
	hSession, _, _ := procWinHttpOpen.Call(
		uintptr(unsafe.Pointer(uaPtr)),
		uintptr(winhttpAccessTypeNoProxy),
		0,
		0,
		0,
	)
	if hSession == 0 {
		return "", "", false
	}
	defer procWinHttpCloseHandle.Call(hSession)

	targetPtr, err := syscall.UTF16PtrFromString(targetURL)
	if err != nil {
		return "", "", false
	}

	var opts winhttpAutoProxyOptions
	opts.fAutoLogonIfChallenged = 1
	if pacURL != "" {
		pacPtr, pErr := syscall.UTF16PtrFromString(pacURL)
		if pErr != nil {
			return "", "", false
		}
		opts.dwFlags |= winhttpAutoProxyConfigURL
		opts.lpszAutoConfigUrl = pacPtr
	}
	if autoDetect && pacURL == "" {
		opts.dwFlags |= winhttpAutoProxyAutoDetect
		opts.dwAutoDetectFlags = winhttpAutoDetectDHCPAndDNS
	}

	var info winhttpProxyInfo
	ret, _, _ := procWinHttpGetProxy.Call(
		hSession,
		uintptr(unsafe.Pointer(targetPtr)),
		uintptr(unsafe.Pointer(&opts)),
		uintptr(unsafe.Pointer(&info)),
	)
	if info.lpszProxy != nil {
		proxyStr = utf16PtrToString(info.lpszProxy)
		_, _, _ = procGlobalFree.Call(uintptr(unsafe.Pointer(info.lpszProxy)))
	}
	if info.lpszProxyBypass != nil {
		bypass = utf16PtrToString(info.lpszProxyBypass)
		_, _, _ = procGlobalFree.Call(uintptr(unsafe.Pointer(info.lpszProxyBypass)))
	}
	if ret == 0 {
		return "", "", false
	}
	if info.dwAccessType != winhttpAccessTypeNamedProxy {
		proxyStr = "DIRECT"
	}

	proxyStateMu.Lock()
	pacResultCache[cacheKey] = pacCacheEntry{
		proxyStr: proxyStr,
		bypass:   bypass,
		expires:  now.Add(pacCacheTTL),
	}
	proxyStateMu.Unlock()
	return proxyStr, bypass, true
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	// Cap scan to 4096 UTF-16 code units for safety.
	var buf [4096]uint16
	n := 0
	for n < len(buf) {
		ch := *(*uint16)(unsafe.Add(unsafe.Pointer(p), uintptr(n)*2))
		if ch == 0 {
			break
		}
		buf[n] = ch
		n++
	}
	return syscall.UTF16ToString(buf[:n])
}
