package vcp

import (
	"context"
	"testing"
	"time"
)

func TestAudiobookGatewayReal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	items, _, err := FetchAudiobookFeed(ctx, "listen", "recommend", 0, 5, "", "")
	if err != nil {
		t.Fatalf("FetchAudiobookFeed error: %v", err)
	}
	if len(items) == 0 {
		t.Fatalf("FetchAudiobookFeed returned 0 items")
	}
	t.Logf("Fetched %d audiobook items, first: %s (%s)", len(items), items[0].Title, items[0].BookID)

	chapters, _, err := FetchAudiobookChapters(ctx, items[0].BookID)
	if err != nil {
		t.Fatalf("FetchAudiobookChapters error: %v", err)
	}
	t.Logf("Fetched %d chapters, first: %s (%s)", len(chapters), chapters[0].Title, chapters[0].ItemID)

	intent, err := FetchAudiobookPlayIntent(ctx, items[0].BookID, chapters[0].ItemID, 0)
	if err != nil {
		t.Fatalf("FetchAudiobookPlayIntent error: %v", err)
	}
	t.Logf("Play intent: playURL=%s, keyHex=%s", intent.PlayURL, intent.Encryption.KeyHex)
}
