//go:build !windows

package vcp

import (
	"net/http"
	"net/url"
)

func resolvePlatformSystemProxy(req *http.Request) (*url.URL, error) {
	return nil, nil
}
