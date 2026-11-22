package vcp

import (
	"context"
	"io"
	"net/http"
	"testing"
)

// Station boards keep the server order and playback identifiers when shown on desktop.
func TestStationTheaterRankings(t *testing.T) {
	stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/api/v1/station/dramas/rankings" || q.Get("operatorId") != "op-1" || q.Get("board") != "hot" || q.Get("category") != "漫剧" || q.Get("limit") != "30" || q.Has("sort") {
			t.Errorf("wrong ranking request: %s", r.URL)
		}
		io.WriteString(w, `{"code":0,"message":"ok","data":{"board":"hot","category":"漫剧","list":[{"rank":1,"cloudDramaId":"drama-z","title":"第一名","description":"内容","totalEpisodes":11,"heatScore":900,"badge":"爆剧"},{"rank":2,"cloudDramaId":"drama-a","title":"第二名","totalEpisodes":4}]}}`)
	})
	got, err := FetchStationTheaterPage(context.Background(), GetStationEndpoint(), "op-1", StationCatalogQuery{Category: "漫剧"}, "hot")
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 2 || got.TotalPages != 1 || len(got.Items) != 2 || got.Items[0].CloudDramaID != "drama-z" || got.Items[1].CloudDramaID != "drama-a" || got.Items[0].Description != "内容" || got.Items[0].EpisodeCount != 11 {
		t.Fatalf("unexpected ranking projection: %+v", got)
	}
}

// Station search uses the catalog query and decodes the fields shipped to mobile clients.
func TestStationTheaterSearch(t *testing.T) {
	stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/api/v1/station/dramas" || q.Get("operatorId") != "op-1" || q.Get("category") != "AI 剧" || q.Get("tag") != "都市" || q.Get("search") != "剧 名&一" || q.Get("sort") != "recent" || q.Get("page") != "2" || q.Get("pageSize") != "30" || q.Has("board") {
			t.Errorf("wrong catalog request: %s", r.URL)
		}
		io.WriteString(w, `{"code":0,"message":"ok","data":{"total":31,"page":2,"pageSize":30,"list":[{"cloudDramaId":"cloud-1","title":"站内剧","intro":"剧目简介","sourceSeriesId":"748","category":"AI 剧","totalEpisodes":56,"views":395,"supportsEpisodeSelection":true,"availability":"metadata_only"}]}}`)
	})
	q := StationCatalogQuery{Page: 2, PageSize: 30, Category: "AI 剧", Tag: "都市", Search: "剧 名&一"}
	got, err := FetchStationTheaterPage(context.Background(), GetStationEndpoint(), "op-1", q, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 31 || got.Page != 2 || got.TotalPages != 2 || len(got.Items) != 1 || got.Items[0].CloudDramaID != "cloud-1" || got.Items[0].Description != "剧目简介" {
		t.Fatalf("unexpected catalog projection: %+v", got)
	}
}
