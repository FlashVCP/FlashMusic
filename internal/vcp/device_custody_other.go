//go:build !windows

package vcp

import "context"

// No plaintext fallback or unreviewed portable key store is available.
func OpenNativeOriginDevice(ctx context.Context, path string) (*NativeOriginDevice, error) {
	if err := deviceContext(ctx); err != nil {
		return nil, err
	}
	return nil, ErrNativeDeviceUnavailable
}
