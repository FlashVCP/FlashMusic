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
		operator = "op-admin-root"
	}
	adapter, err := NewStationAdapter(StationAdapterOptions{
		BaseURL:       "https://open.flashvcp.org",
		TrustedOrigin: "https://open.flashvcp.org",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// 1. Facets verification
	facets, err := adapter.FetchStationCatalogFacets(ctx, operator)
	if err != nil {
		t.Fatalf("FetchStationCatalogFacets failed: %v", err)
	}
	hasAI, hasMJ, hasZR, hasFunny := false, false, false, false
	for _, c := range facets.Categories {
		if c == "AI 剧" {
			hasAI = true
		}
		if c == "漫剧" {
			hasMJ = true
		}
		if c == "真人剧" {
			hasZR = true
		}
	}
	for _, tag := range facets.Tags {
		if tag == "搞笑" {
			hasFunny = true
		}
	}
	if !hasAI || !hasMJ || !hasZR || !hasFunny {
		t.Fatalf("categories or tags missing expected items: AI=%v, MJ=%v, ZR=%v, Funny=%v, facets=%+v", hasAI, hasMJ, hasZR, hasFunny, facets)
	}
	t.Logf("Facets check passed: categories=%v, tag_count=%d", facets.Categories, len(facets.Tags))

	// 2. Total and category count checks
	items, total, err := adapter.FetchStationCatalogDramas(ctx, operator, 1, 20, "")
	if err != nil {
		t.Fatalf("FetchStationCatalogDramas page 1 failed: %v", err)
	}
	if total < 25000 {
		t.Fatalf("got total=%d, want >= 25000", total)
	}
	if len(items) != 20 {
		t.Fatalf("page 1 count=%d, want 20", len(items))
	}
	t.Logf("Total %d catalog verified! Page 1 loaded %d items.", total, len(items))

	// Deep page check across newly imported catalog rows
	deepItems, _, err := adapter.FetchStationCatalogDramas(ctx, operator, 500, 20, "")
	if err != nil || len(deepItems) != 20 {
		t.Fatalf("page 500 fetch failed: len=%d, err=%v", len(deepItems), err)
	}

	// Category breakdowns
	_, totalAI, err := adapter.FetchStationCatalogDramas(ctx, operator, 1, 10, "AI 剧")
	if err != nil || totalAI < 6900 {
		t.Fatalf("AI 剧 count=%d (err: %v), want >= 6900", totalAI, err)
	}
	_, totalMJ, err := adapter.FetchStationCatalogDramas(ctx, operator, 1, 10, "漫剧")
	if err != nil || totalMJ < 7600 {
		t.Fatalf("漫剧 count=%d (err: %v), want >= 7600", totalMJ, err)
	}
	_, totalZR, err := adapter.FetchStationCatalogDramas(ctx, operator, 1, 10, "真人剧")
	if err != nil || totalZR < 10900 {
		t.Fatalf("真人剧 count=%d (err: %v), want >= 10900", totalZR, err)
	}
	t.Logf("Category breakdowns verified: AI 剧=%d, 漫剧=%d, 真人剧=%d", totalAI, totalMJ, totalZR)

	// 3. Tag filtering: 搞笑
	funnyItems, totalFunny, err := adapter.FetchStationCatalogQuery(ctx, operator, StationCatalogQuery{
		Page:     1,
		PageSize: 20,
		Tag:      "搞笑",
	})
	if err != nil || totalFunny <= 0 || len(funnyItems) == 0 {
		t.Fatalf("搞笑 tag total=%d (err: %v), want > 0", totalFunny, err)
	}
	t.Logf("Funny tag verified: %d dramas returned.", totalFunny)
	for i, it := range funnyItems {
		if i >= 5 {
			break
		}
		t.Logf("  - 《%s》[%s] tags=%v", it.Title, it.Category, it.Tags)
	}
}
