//go:build !windows

package vcp

import "errors"

func decodeHEIFToPNG(raw []byte) ([]byte, error) {
	return nil, errors.New("WIC HEIF decode is only available on Windows")
}
