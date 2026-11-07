package app

import (
	"testing"

	"netease-music-mygo/internal/vcp"
)

// Transparent letterboxes exposed the old native theater after maximizing the playback window.
func TestStationOriginWebViewStartsOpaqueBlack(t *testing.T) {
	opts := stationOriginWebViewOptions()
	if opts.Transparent {
		t.Error("playback WebView leaves transparent letterboxes")
	}
	if opts.BackgroundColor != "#000000" {
		t.Errorf("playback WebView background = %q, want opaque black", opts.BackgroundColor)
	}
}

// Every mount keeps the exact media origin and owns its trust slice independently.
func TestStationOriginWebViewOptionsKeepFreshExactTrust(t *testing.T) {
	first := stationOriginWebViewOptions()
	if len(first.Page.TrustedOrigins) != 1 || first.Page.TrustedOrigins[0] != vcp.OriginMediaOrigin {
		t.Fatal("playback WebView trust escaped the exact media origin")
	}
	first.Page.TrustedOrigins[0] = "https://other.invalid"
	next := stationOriginWebViewOptions()
	if len(next.Page.TrustedOrigins) != 1 || next.Page.TrustedOrigins[0] != vcp.OriginMediaOrigin {
		t.Fatal("one mount changed another mount's media origin trust")
	}
}
