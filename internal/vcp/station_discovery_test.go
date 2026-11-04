package vcp

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// Discovery sends every filter to the server, never just filtering a returned page.
func TestStationDiscoveryQuery(t *testing.T) {
	stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/api/v1/station/dramas" || q.Get("operatorId") != "op-1" || q.Get("category") != "都市" || q.Get("tag") != "逆袭" || q.Get("search") != "剧 名&一" || q.Get("sort") != "title" {
			t.Errorf("wrong discovery query: %s", r.URL)
		}
		io.WriteString(w, stationBackendCatalogJSON)
	})
	items, total, err := FetchStationCatalogQuery("op-1", StationCatalogQuery{Page: 1, PageSize: 20, Category: "都市", Tag: "逆袭", Search: "剧 名&一", Sort: "title"})
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("query rejected: %v", err)
	}
}

// Facets must be canonical, complete, metadata-only and never accept heat rankings.
func TestStationDiscoveryFacetsStrict(t *testing.T) {
	valid := `{"code":0,"message":"ok","data":{"categories":["都市"],"tags":["逆袭"],"sorts":[{"id":"recent","label":"最近收录"},{"id":"featured","label":"运营精选榜"},{"id":"title","label":"剧名排序"}],"heatRankingAvailable":false}}`
	body := valid
	stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/station/dramas/facets" || r.URL.Query().Get("operatorId") != "op-1" {
			t.Errorf("wrong facets scope")
		}
		io.WriteString(w, body)
	})
	facets, err := FetchStationCatalogFacets("op-1")
	if err != nil || len(facets.Categories) != 1 || len(facets.Tags) != 1 || len(facets.Sorts) != 3 {
		t.Fatalf("valid facets rejected: %v", err)
	}
	for _, invalid := range []string{
		strings.Replace(valid, `"categories":["都市"]`, `"categories":null`, 1),
		strings.Replace(valid, `"heatRankingAvailable":false`, `"heatRankingAvailable":true`, 1),
		strings.Replace(valid, `"heatRankingAvailable":false`, `"unknown":false`, 1),
		strings.Replace(valid, `"tags":["逆袭"]`, `"tags":["逆袭"],"Tags":[]`, 1),
		strings.Replace(valid, `"id":"recent"`, `"id":"heat"`, 1),
	} {
		body = invalid
		if _, err := FetchStationCatalogFacets("op-1"); err == nil {
			t.Errorf("accepted unsafe facets")
		}
	}
}

// Unsupported filters are rejected before a network request.
func TestStationDiscoveryRejectQuery(t *testing.T) {
	calls := 0
	stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) { calls++; io.WriteString(w, stationBackendCatalogJSON) })
	for _, q := range []StationCatalogQuery{{Page: 1, PageSize: 20, Sort: "heat"}, {Page: 1, PageSize: 20, Tag: "x\n"}, {Page: 1, PageSize: 20, Search: strings.Repeat("x", 513)}} {
		if _, _, err := FetchStationCatalogQuery("op-1", q); err == nil {
			t.Fatal("accepted invalid query")
		}
	}
	if calls != 0 {
		t.Fatal("invalid query reached server")
	}
}

// Backend limits count Unicode runes, so Chinese and emoji are not rejected by byte length.
func TestStationDiscoveryRuneLimits(t *testing.T) {
	for _, q := range []StationCatalogQuery{{Page: 1, PageSize: 20, Category: strings.Repeat("剧", 128), Tag: strings.Repeat("签", 128), Search: strings.Repeat("剧", 200)}, {Page: 1, PageSize: 20, Category: strings.Repeat("😀", 128), Search: strings.Repeat("😀", 200)}} {
		if err := q.validate(); err != nil {
			t.Fatalf("valid rune lengths rejected: %v", err)
		}
	}
	for _, q := range []StationCatalogQuery{{Page: 1, PageSize: 20, Category: strings.Repeat("剧", 129)}, {Page: 1, PageSize: 20, Tag: strings.Repeat("签", 129)}, {Page: 1, PageSize: 20, Search: strings.Repeat("a", 201)}} {
		if err := q.validate(); err == nil {
			t.Fatal("oversize rune query accepted")
		}
	}
	if !stationDiscoveryText(strings.Repeat("签", 128), 128) || stationDiscoveryText(strings.Repeat("签", 129), 128) {
		t.Fatal("facet rune boundary mismatch")
	}
}
