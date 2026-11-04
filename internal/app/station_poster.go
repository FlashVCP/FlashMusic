package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// Exact CDN hosts observed in the public Station catalog on 2026-11-04; no wildcard or unobserved p9 host.
const stationPosterPrefix = "station-poster:"

// The Station namespace cannot fall through to file, legacy cover or generic fetch handlers.
func stationPosterURL(raw string) string {
	if len(raw) > 4096 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || (u.Hostname() != "open.flashvcp.org" && u.Hostname() != "p6-novel.byteimg.com" && u.Hostname() != "p3-novel.byteimg.com") || (u.Port() != "" && u.Port() != "443") || strings.HasSuffix(u.Host, ":") || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return ""
	}
	return stationPosterPrefix + u.String()
}

func loadStationPoster(raw string) (*ui.Bitmap, image.Image, error) {
	raw = strings.TrimPrefix(raw, stationPosterPrefix)
	if stationPosterURL(raw) == "" {
		return nil, nil, errors.New("invalid Station poster URL")
	}
	client := http.Client{Transport: stationPosterTransport(), Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Get(raw)
	if err != nil {
		return nil, nil, errors.New("Station poster unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, nil, errors.New("Station poster unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 4*1024*1024+1))
	if err != nil || len(data) > 4*1024*1024 {
		return nil, nil, errors.New("invalid Station poster")
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 20000000 {
		return nil, nil, errors.New("invalid Station poster dimensions")
	}
	return decodeArt(data)
}

// Resolve once and dial only public IPs; no proxy or second hostname lookup can bypass this check.
func stationPosterTransport() http.RoundTripper {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return http.DefaultTransport
	} // Explicit test transport; production uses the standard transport.
	transport := base.Clone()
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil || port != "443" || (host != "open.flashvcp.org" && host != "p6-novel.byteimg.com" && host != "p3-novel.byteimg.com") {
			return nil, errors.New("untrusted poster host")
		}
		addresses, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, errors.New("poster DNS unavailable")
		}
		for _, address := range addresses {
			if !stationPosterPublicIP(address.IP) {
				return nil, errors.New("private poster address")
			}
		}
		dialer := net.Dialer{Timeout: 5 * time.Second}
		for _, address := range addresses {
			connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(address.IP.String(), port))
			if err == nil {
				return connection, nil
			}
		}
		return nil, errors.New("poster connection unavailable")
	}
	return transport
}

func stationPosterPublicIP(ip net.IP) bool {
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsUnspecified() && !(&net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}).Contains(ip)
}
