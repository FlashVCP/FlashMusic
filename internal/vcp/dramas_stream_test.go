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

	// Test cloud audience paginated fetching & search
	pageRes, err := FetchAudienceDramas("全部", "推荐榜", "全部", "", 1, 30)
	if err != nil {
		t.Fatalf("FetchAudienceDramas failed: %v", err)
	}
	t.Logf("Cloud Audience Total: %d, Page: %d, Items: %d", pageRes.Total, pageRes.Page, len(pageRes.Items))
	if pageRes.Total < len(pageRes.Items) {
		t.Errorf("Catalog total %d is smaller than the returned page", pageRes.Total)
	}
	if len(pageRes.Items) != 30 {
		t.Errorf("Expected 30 items per page, got %d", len(pageRes.Items))
	}

	// Test Search
	searchRes, err := FetchAudienceDramas("全部", "推荐榜", "全部", "典狱长", 1, 30)
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if searchRes.Total == 0 || len(searchRes.Items) == 0 {
		t.Fatal("Expected to find '典狱长' in the Station catalog")
	}
	t.Logf("Search '典狱长' Total: %d, First: %s", searchRes.Total, searchRes.Items[0].Title)
}
