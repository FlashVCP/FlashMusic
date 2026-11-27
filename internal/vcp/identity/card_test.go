package identity

import (
	"os"
	"testing"
)

func TestIdentityCardRenderAndParse(t *testing.T) {
	id, err := CreateNewIdentity()
	if err != nil {
		t.Fatalf("CreateNewIdentity failed: %v", err)
	}
	defer id.Destroy()

	password := "FlashMusic2026Secure!"
	cardPngBytes, err := RenderIdentityCard(id, password)
	if err != nil {
		t.Fatalf("RenderIdentityCard failed: %v", err)
	}
	if len(cardPngBytes) == 0 {
		t.Fatalf("Rendered card is empty")
	}

	// Parse card image bytes back to compact Base64
	parsedB64, err := ParseIdentityCard(cardPngBytes)
	if err != nil {
		t.Fatalf("ParseIdentityCard failed: %v", err)
	}
	if parsedB64 == "" {
		t.Fatalf("Parsed payload is empty")
	}

	// Decrypt using password
	recovered, err := ImportFromCompactBase64(parsedB64, password)
	if err != nil {
		t.Fatalf("ImportFromCompactBase64 failed: %v", err)
	}
	defer recovered.Destroy()

	if recovered.Address != id.Address {
		t.Errorf("Address mismatch from parsed card: %s vs %s", recovered.Address, id.Address)
	}

	// Parse direct base64 string
	parsedDirect, err := ParseIdentityCard([]byte(parsedB64))
	if err != nil {
		t.Fatalf("ParseIdentityCard direct string failed: %v", err)
	}
	if parsedDirect != parsedB64 {
		t.Errorf("Direct string parse mismatch")
	}
}


func TestParseIdentityCardFromPathAndOOMDefense(t *testing.T) {
	id, err := CreateNewIdentity()
	if err != nil {
		t.Fatalf("CreateNewIdentity failed: %v", err)
	}
	defer id.Destroy()

	password := "FlashMusic2026Safe!"
	cardPngBytes, err := RenderIdentityCard(id, password)
	if err != nil {
		t.Fatalf("RenderIdentityCard failed: %v", err)
	}

	// Write to temp file
	tmpFile, err := os.CreateTemp("", "flashmusic-card-*.png")
	if err != nil {
		t.Fatalf("CreateTemp failed: %v", err)
	}
	defer os.Remove(tmpFile.Name())
	_, _ = tmpFile.Write(cardPngBytes)
	_ = tmpFile.Close()

	// Parse by passing file path directly
	parsed, err := ParseIdentityCard([]byte(tmpFile.Name()))
	if err != nil {
		t.Fatalf("ParseIdentityCard via file path failed: %v", err)
	}

	rec, err := ImportFromCompactBase64(parsed, password)
	if err != nil {
		t.Fatalf("ImportFromCompactBase64 failed: %v", err)
	}
	defer rec.Destroy()

	if rec.Address != id.Address {
		t.Errorf("Address mismatch from path-parsed card: %s vs %s", rec.Address, id.Address)
	}

	// Large file defense (>10MB)
	hugeInput := make([]byte, 11*1024*1024)
	if _, err := ParseIdentityCard(hugeInput); err == nil {
		t.Errorf("Expected huge input >10MB to be rejected")
	}
}
