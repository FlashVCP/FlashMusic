//go:build windows

package mpv

import (
	"image"
	"testing"
)

func TestLibMPVInitAndRenderContext(t *testing.T) {
	if err := Init(); err != nil {
		t.Fatalf("Init() failed: %v", err)
	}
	ver, err := ClientAPIVersion()
	if err != nil || ver == 0 {
		t.Fatalf("ClientAPIVersion() = %d, %v", ver, err)
	}
	t.Logf("Loaded libmpv from %s, client API version=0x%x", LibraryPath(), ver)

	c, err := New()
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	defer c.Close()

	if err := c.SetPropertyDouble("volume", 80); err != nil {
		t.Fatalf("SetPropertyDouble(volume) failed: %v", err)
	}
	vol, err := c.GetPropertyDouble("volume")
	if err != nil || vol < 79.5 || vol > 80.5 {
		t.Fatalf("GetPropertyDouble(volume) = %v, %v", vol, err)
	}

	rc, err := c.CreateSWRenderContext(func() {})
	if err != nil {
		t.Fatalf("CreateSWRenderContext failed: %v", err)
	}
	defer rc.Close()

	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	if err := rc.RenderSW(img); err != nil {
		t.Fatalf("RenderSW failed: %v", err)
	}
}

func TestLibMPVWithWID(t *testing.T) {
	if err := Init(); err != nil {
		t.Fatalf("Init() failed: %v", err)
	}
	c, err := NewWithWID(1)
	if err != nil {
		t.Fatalf("NewWithWID failed: %v", err)
	}
	defer c.Close()
}
