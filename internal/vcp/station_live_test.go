package vcp

import (
	"context"
	"os"
	"testing"
	"time"
)

// The live probe catches deployed catalog responses that the real desktop adapter cannot consume.
func TestStationLiveCatalog(t *testing.T) {
	if os.Getenv("FLASHMUSIC_STATION_LIVE") != "1" {
		t.Skip("set FLASHMUSIC_STATION_LIVE=1 for the read-only Hong Kong catalog probe")
	}
	operator := os.Getenv("FLASHMUSIC_STATION_OPERATOR_ID")
	if operator == "" {
		t.Fatal("an explicit Station operator is required; no Cloud tenant fallback")
	}
	adapter, err := NewStationAdapter(StationAdapterOptions{
		BaseURL:       "https://open.flashvcp.org",
		TrustedOrigin: "https://open.flashvcp.org",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	seen := make(map[string]bool)
	for page, wantCount := range []int{20, 16} {
		items, total, err := adapter.FetchStationCatalogDramas(ctx, operator, page+1, 20, "")
		if err != nil {
			t.Fatalf("page %d: public Station catalog unavailable to the desktop adapter: %v", page+1, err)
		}
		if total != 36 || len(items) != wantCount {
			t.Fatalf("page %d: got total=%d count=%d; want total=36 count=%d", page+1, total, len(items), wantCount)
		}
		for _, item := range items {
			if seen[item.CloudDramaID] {
				t.Fatalf("duplicate drama across pages: %q", item.CloudDramaID)
			}
			seen[item.CloudDramaID] = true
		}
		t.Logf("page=%d total=%d items=%d metadata_only=true playback_enabled=false", page+1, total, len(items))
	}
}
