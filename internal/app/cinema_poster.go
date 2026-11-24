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

const cinemaPosterPrefix = "cinema-poster:"

func cinemaPosterURL(endpoint, raw string) string {
	if raw == "" || len(raw) > 4096 {
		return ""
	}
	base, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	address, err := base.Parse(raw)
	if err != nil {
		return ""
	}
	if media := cinemaMediaURL(address.String()); media != "" {
		return cinemaPosterPrefix + cinemaScope(endpoint) + ":" + media
	}
	return ""
}

func loadCinemaPoster(key string) (*ui.Bitmap, image.Image, error) {
	_, address, ok := strings.Cut(strings.TrimPrefix(key, cinemaPosterPrefix), ":")
	if !ok || cinemaMediaURL(address) == "" {
		return nil, nil, errors.New("invalid cinema poster")
	}
	if data, ok := readCoverDiskCache(key); ok {
		if bitmap, img, err := decodeArt(data); err == nil {
			return bitmap, img, nil
		}
	}
	client := http.Client{
		Transport: cinemaPosterTransport(), Timeout: 6 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || cinemaMediaURL(req.URL.String()) == "" {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	req, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		return nil, nil, errors.New("invalid cinema poster")
	}
	req.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, errors.New("cinema poster unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, errors.New("cinema poster unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024+1))
	if err != nil || len(data) > 4*1024*1024 {
		return nil, nil, errors.New("invalid cinema poster data")
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 20000000 {
		return nil, nil, errors.New("invalid cinema poster dimensions")
	}
	bitmap, img, err := decodeArt(data)
	if err == nil {
		writeCoverDiskCache(key, data)
	}
	return bitmap, img, err
}

// Reuse the public-address check even for covers from an imported Station.
func cinemaPosterTransport() http.RoundTripper {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return http.DefaultTransport
	}
	transport := base.Clone()
	transport.Proxy = nil
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil || port != "443" {
			return nil, errors.New("invalid cinema poster destination")
		}
		addresses, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, address := range addresses {
			if !stationPosterPublicIP(address.IP) {
				return nil, errors.New("private cinema poster address")
			}
		}
		dialer := net.Dialer{Timeout: 5 * time.Second}
		for _, address := range addresses {
			connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(address.String(), port))
			if err == nil {
				return connection, nil
			}
		}
		return nil, errors.New("cinema poster connection unavailable")
	}
	return transport
}
