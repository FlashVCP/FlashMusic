package vcp

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLocalDeviceIdentity(t *testing.T) {
	id, err := GetOrCreateDeviceIdentity()
	if err != nil {
		t.Fatalf("GetOrCreateDeviceIdentity failed: %v", err)
	}
	if len(id.DeviceID) < 15 || len(id.IID) < 15 {
		t.Errorf("Invalid generated device/iid length: %+v", id)
	}
	if len(id.CDID) != 36 || len(id.OpenUDID) != 16 {
		t.Errorf("Invalid generated cdid/openudid: %+v", id)
	}
	t.Logf("✅ Unique Local Device Identity verified: device_id=%s, cdid=%s", id.DeviceID, id.CDID)
}

func TestStreamTTLCache(t *testing.T) {
	cache := &StreamTTLCache{items: make(map[string]*StreamResult)}

	// Test Miss
	if _, ok := cache.Get("7435160877864815141", 1); ok {
		t.Fatal("Expected cache miss for new key")
	}

	// Test Set & Hit
	streams := map[string]string{
		"1080p": "https://v3-default.idouyinvod.com/stream-1080p.mp4",
		"720p":  "https://v3-default.idouyinvod.com/stream-720p.mp4",
	}
	cache.Set("7435160877864815141", 1, streams, "a36a0532a2d6931d21604b28bb8999c2", 2*time.Hour)

	res, ok := cache.Get("7435160877864815141", 1)
	if !ok || res == nil {
		t.Fatal("Expected cache hit after Set")
	}
	if !res.Cached {
		t.Errorf("Expected Cached flag to be true")
	}
	if res.Streams["1080p"] != streams["1080p"] {
		t.Errorf("Cached stream mismatch: %v", res.Streams)
	}

	// Test Expiry
	cache.Set("7435160877864815141", 2, streams, "", -1*time.Second)
	if _, ok := cache.Get("7435160877864815141", 2); ok {
		t.Fatal("Expired item should not be returned")
	}
	t.Log("✅ StreamTTLCache hit/miss/expiry verified successfully")
}

func TestVerifyRuleSignature(t *testing.T) {
	rulesPath := filepath.Join("..", "..", "..", "vcp", "rules", "engine-rules.js")
	sigPath := filepath.Join("..", "..", "..", "vcp", "rules", "engine-rules.sig")

	data, err := os.ReadFile(rulesPath)
	if err != nil {
		t.Skipf("rules file not found at %s: %v", rulesPath, err)
		return
	}
	sigHex, err := os.ReadFile(sigPath)
	if err != nil {
		t.Skipf("sig file not found at %s: %v", sigPath, err)
		return
	}

	// Valid signature check
	if !VerifyRuleSignature(data, string(sigHex)) {
		t.Fatal("Rule signature verification failed for genuine rule file!")
	}
	t.Log("✅ Ed25519 signature verified for genuine engine-rules.js")

	// Tampered data check (防篡改测试)
	tampered := append(data, []byte("// malicious comment")...)
	if VerifyRuleSignature(tampered, string(sigHex)) {
		t.Fatal("Tampered data should be REJECTED by Ed25519 verification!")
	}
	t.Log("✅ Tampered data successfully REJECTED by Ed25519 verification")
}
