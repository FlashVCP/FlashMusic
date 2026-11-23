package vcp

import (
	"encoding/hex"
	"os"
	"testing"
)

func TestCencMp4HeaderParsing(t *testing.T) {
	data, err := os.ReadFile("D:/vcp/scripts/sample_encrypted.mp4")
	if err != nil {
		t.Skip("sample_encrypted.mp4 not found, skipping real sample test")
		return
	}

	headerEnd, err := FindHeaderEnd(data[:min(len(data), 2*1024*1024)], int64(len(data)))
	if err != nil {
		t.Fatalf("FindHeaderEnd failed: %v", err)
	}
	t.Logf("Header end found at: %d bytes", headerEnd)

	prep, err := PrepareCenc(data[:headerEnd], "")
	if err != nil {
		t.Fatalf("PrepareCenc failed: %v", err)
	}

	t.Logf("Prepared: Codec=%s, KeyID=%s, Samples=%d", prep.Codec, prep.KeyID, len(prep.Samples))
	if len(prep.Samples) == 0 {
		t.Fatal("expected non-zero samples")
	}

	// Test decrypting first 1MB chunk with a dummy key
	dummyKey, _ := hex.DecodeString("00112233445566778899aabbccddeeff")
	chunk, err := DecryptCencChunk(data[:1024*1024], 0, dummyKey, prep)
	if err != nil {
		t.Fatalf("DecryptCencChunk failed: %v", err)
	}
	if len(chunk) != 1024*1024 {
		t.Fatalf("expected 1MB decrypted output, got %d", len(chunk))
	}
}

func TestDeriveContentKey(t *testing.T) {
	spade := "zuMtm1TjLZpX4i6bVOIumFXgLJlW4CyaV+MtmVbjLZhR4A=="
	key := DeriveContentKey(spade)
	expected := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if key != expected {
		t.Fatalf("DeriveContentKey = %q; expected %q", key, expected)
	}
	t.Logf("✅ DeriveContentKey successfully derived key: %s", key)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
