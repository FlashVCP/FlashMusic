package app

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"netease-music-mygo/internal/vcp"
)

// A title-only result must not claim an episode count or a completed series.
func TestDramaCatalogEpisodeLabel(t *testing.T) {
	tests := []struct {
		name string
		item vcp.DramaItem
		want string
	}{
		{name: "title only"},
		{name: "known count", item: vcp.DramaItem{EpisodeCount: 12}, want: "12 集"},
		{name: "scheduled", item: vcp.DramaItem{AwaitingRelease: true}, want: "待上线"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := dramaCatalogEpisodeLabel(&test.item); got != test.want {
				t.Errorf("label = %q, want %q", got, test.want)
			}
		})
	}
}

// Missing Station covers can only use an image already cached on this machine.
func TestStationDramaCatalogCoverURL(t *testing.T) {
	drama := vcp.DramaItem{ID: 42, CloudDramaID: "drama-42"}
	if got := resolveDramaCoverURL(&drama); got != "flashmusic://drama-cover-cache/42" {
		t.Fatalf("unsupplied Station cover = %q", got)
	}
	drama.CoverURL = "https://media.example.test/poster.jpg"
	if got := resolveDramaCoverURL(&drama); got != drama.CoverURL {
		t.Fatalf("supplied Station cover = %q", got)
	}
}

// Cached art must stay usable without attempting a second remote cover lookup.
func TestStationDramaCoverCacheOnly(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	location := "flashmusic://drama-cover-cache/42424242"
	if _, _, err := loadArt(location); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing cached cover error = %v", err)
	}
	dir := filepath.Join(root, "FlashMusic", "covers")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, 8, 12))); err != nil {
		t.Fatal(err)
	}
	data.Write(make([]byte, 1024))
	if err := os.WriteFile(filepath.Join(dir, "drama_42424242.jpg"), data.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	if _, img, err := loadArt(location); err != nil || img == nil || img.Bounds().Dy() != 12 {
		t.Fatalf("cached cover did not decode: %v", err)
	}
}
