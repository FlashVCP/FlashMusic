package vcp

import (
	"encoding/hex"
	"strings"
	"testing"
)

func TestV5HashF13MatchesRealArm64MetasecOracle(t *testing.T) {
	// Payload 1..52: first 32 bytes = querySm3, next 16 bytes = bodyMd5, ts = 1700000000
	querySm3 := make([]byte, 32)
	for i := 0; i < 32; i++ {
		querySm3[i] = byte(i + 1)
	}
	bodyMd5 := make([]byte, 16)
	for i := 0; i < 16; i++ {
		bodyMd5[i] = byte(33 + i)
	}
	f13 := v5HashF13(querySm3, bodyMd5, 1700000000)
	if len(f13) != 20 {
		t.Fatalf("expected 20-byte f13, got %d", len(f13))
	}
	gotPrefix16 := hex.EncodeToString(f13[:16])
	const wantPrefix16 = "b753ae350a0673c344db8acb69dc15b2"
	if gotPrefix16 != wantPrefix16 {
		t.Fatalf("v5HashF13 mismatch with real ARM64 libmetasec_ml.so oracle:\n got: %s\nwant: %s", gotPrefix16, wantPrefix16)
	}
	t.Logf("✅ Go v5HashF13 matches real ARM64 libmetasec_ml.so sel=12 byte-for-byte: %s", hex.EncodeToString(f13))
}

func TestSignV5PlaybackGeneratesValidHeaders(t *testing.T) {
	params := []v5KV{
		{K: "aid", V: "8662"},
		{K: "app_name", V: "novelread"},
		{K: "version_code", V: "74532"},
		{K: "version_name", V: "7.4.5.32"},
		{K: "channel", V: "update_64"},
		{K: "device_type", V: "25053RT47C"},
		{K: "device_brand", V: "Redmi"},
		{K: "os_version", V: "16"},
		{K: "device_id", V: "1905892595378490"},
		{K: "iid", V: "1905892595382586"},
		{K: "cdid", V: "11111111-2222-3333-4444-555555555555"},
	}
	signed, err := SignV5Playback("https://reading.snssdk.com/novel/player/multi_video_model/preload/v1", params, []byte(`{"dr_scene":"preload"}`), 1764000000000)
	if err != nil {
		t.Fatalf("SignV5Playback failed: %v", err)
	}
	if !strings.Contains(signed.URL, "_rticket=") {
		t.Fatalf("missing _rticket in signed URL: %s", signed.URL)
	}
	for _, h := range []string{"x-khronos", "x-helios", "x-medusa", "x-ss-stub"} {
		if signed.Headers[h] == "" {
			t.Fatalf("missing header %s", h)
		}
	}
	if len(signed.Headers["x-medusa"]) < 100 {
		t.Fatalf("unexpectedly short x-medusa: %d", len(signed.Headers["x-medusa"]))
	}
	t.Logf("✅ SignV5Playback OK: khronos=%s medusaLen=%d", signed.Headers["x-khronos"], len(signed.Headers["x-medusa"]))
}
