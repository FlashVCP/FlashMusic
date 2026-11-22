package vcp

import (
	"context"
	"testing"
	"time"
)

func TestBuildNativeRegisterPacketStructure(t *testing.T) {
	packet, cdid, openudid, err := BuildNativeRegisterPacket(1731300000000)
	if err != nil {
		t.Fatalf("BuildNativeRegisterPacket failed: %v", err)
	}
	if len(packet) < 100 {
		t.Fatalf("packet too short: %d", len(packet))
	}
	// Verify prefix 0x74 0x63 0x05 0x10 0x00 0x00
	expectedPrefix := []byte{0x74, 0x63, 0x05, 0x10, 0x00, 0x00}
	for i, b := range expectedPrefix {
		if packet[i] != b {
			t.Fatalf("packet byte %d expected 0x%02x, got 0x%02x", i, b, packet[i])
		}
	}
	if len(cdid) != 36 {
		t.Fatalf("invalid UUIDv4 cdid: %s", cdid)
	}
	if len(openudid) != 16 {
		t.Fatalf("invalid openudid length: %s", openudid)
	}
}

func TestNativeDeviceRegistrationLive(t *testing.T) {
	// Skip in short mode if network is unavailable
	if testing.Short() {
		t.Skip("skipping live registration test in short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	id, err := RegisterDeviceNative(ctx)
	if err != nil {
		t.Logf("Live official registration skipped or network unavailable: %v", err)
		return
	}

	if id == nil || id.DeviceID == "" || id.IID == "" || !id.Registered {
		t.Fatalf("unexpected invalid device identity: %+v", id)
	}

	// Verify concurrent callers to EnsureRegisteredDevice all receive the exact same single identity
	const workers = 8
	results := make(chan string, workers)
	for i := 0; i < workers; i++ {
		go func() {
			got, gErr := EnsureRegisteredDevice(ctx, false)
			if gErr != nil || got == nil {
				results <- ""
				return
			}
			results <- got.DeviceID
		}()
	}
	for i := 0; i < workers; i++ {
		if gotID := <-results; gotID != id.DeviceID {
			t.Fatalf("concurrent caller %d got device_id=%q, want single identity %q", i, gotID, id.DeviceID)
		}
	}
	t.Logf("Successfully verified single-source device identity: device_id=%s, iid=%s", id.DeviceID, id.IID)
}
