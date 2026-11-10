package vcp

import (
	"strings"
	"testing"
)

func TestDramaEmbedAndFetch(t *testing.T) {
	item := &DramaItem{
		ID:    7701935931787316286,
		Title: "十八岁太奶奶驾到，重整家族荣耀第五部",
	}
	url := GetDramaEpisodeEmbedURL(item, 0)
	t.Logf("Generated Embed URL: %s", url)
	if !strings.Contains(url, "drama_id=7701935931787316286") || !strings.Contains(url, "ep=1") {
		t.Fatalf("Embed URL does not match state gate signature: %s", url)
	}

	// Test station fetching
	items, err := FetchDramasFromStation("https://open.flashvcp.org")
	if err != nil {
		t.Logf("Station fetch error (acceptable if offline): %v", err)
	} else {
		t.Logf("Fetched total dramas: %d", len(items))
		if len(items) > 0 {
			t.Logf("First drama: ID=%d, Title=%s, Mode=%s", items[0].ID, items[0].Title, items[0].StreamMode)
		}
	}
}
