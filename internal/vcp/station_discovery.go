package vcp

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

type StationCatalogQuery struct {
	Page, PageSize              int
	Category, Tag, Search, Sort string
}

type StationCatalogSort struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}
type StationCatalogFacets struct {
	Categories           []string             `json:"categories"`
	Tags                 []string             `json:"tags"`
	Sorts                []StationCatalogSort `json:"sorts"`
	HeatRankingAvailable bool                 `json:"heatRankingAvailable"`
}

func stationDiscoveryText(value string, limit int) bool {
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > limit {
		return false
	}
	for _, c := range value {
		if unicode.IsControl(c) {
			return false
		}
	}
	return true
}

func (q *StationCatalogQuery) validate() error {
	if q.Page < 1 || q.Page > 1000000 || q.PageSize < 1 || q.PageSize > 100 || !stationDiscoveryText(q.Category, 128) || !stationDiscoveryText(q.Tag, 128) || !stationDiscoveryText(q.Search, 200) {
		return stationError("invalid catalog query")
	}
	q.Category, q.Tag, q.Search = strings.TrimSpace(q.Category), strings.TrimSpace(q.Tag), strings.TrimSpace(q.Search)
	if q.Sort == "" {
		q.Sort = "recent"
	}
	if q.Sort != "recent" && q.Sort != "featured" && q.Sort != "title" {
		return stationError("invalid catalog sort")
	}
	return nil
}

func (q StationCatalogQuery) params(operator string) url.Values {
	query := url.Values{"operatorId": {operator}, "page": {fmt.Sprint(q.Page)}, "pageSize": {fmt.Sprint(q.PageSize)}, "sort": {q.Sort}}
	for key, value := range map[string]string{"category": q.Category, "tag": q.Tag, "search": q.Search} {
		if value != "" {
			query.Set(key, value)
		}
	}
	return query
}

func FetchStationCatalogQuery(operatorID string, q StationCatalogQuery) ([]StationCatalogDramaItem, int64, error) {
	a, err := legacyStationAdapter()
	if err != nil {
		return nil, 0, err
	}
	return a.FetchStationCatalogQuery(context.Background(), operatorID, q)
}

func FetchStationCatalogFacets(operatorID string) (StationCatalogFacets, error) {
	a, err := legacyStationAdapter()
	if err != nil {
		return StationCatalogFacets{}, err
	}
	return a.FetchStationCatalogFacets(context.Background(), operatorID)
}

func (a *StationAdapter) FetchStationCatalogFacets(ctx context.Context, operatorID string) (StationCatalogFacets, error) {
	var empty StationCatalogFacets
	operator, err := normalizeStationIdentity(operatorID)
	if err != nil {
		return empty, err
	}
	// A pointer distinguishes a missing boolean from the required explicit false.
	var data struct {
		Categories           []string             `json:"categories"`
		Tags                 []string             `json:"tags"`
		Sorts                []StationCatalogSort `json:"sorts"`
		HeatRankingAvailable *bool                `json:"heatRankingAvailable"`
	}
	if err := a.request(ctx, http.MethodGet, "/api/v1/station/dramas/facets", url.Values{"operatorId": {operator}}, nil, operator, "", "", &data); err != nil {
		return empty, err
	}
	if data.Categories == nil || data.Tags == nil || len(data.Sorts) != 3 || data.HeatRankingAvailable == nil || *data.HeatRankingAvailable {
		return empty, stationError("invalid discovery facets")
	}
	for _, values := range [][]string{data.Categories, data.Tags} {
		seen := map[string]bool{}
		for _, value := range values {
			if value == "" || strings.TrimSpace(value) != value || !stationDiscoveryText(value, 128) || seen[value] {
				return empty, stationError("invalid facet value")
			}
			seen[value] = true
		}
	}
	expected := []StationCatalogSort{{"recent", "最近收录"}, {"featured", "运营精选榜"}, {"title", "剧名排序"}}
	for i, sort := range data.Sorts {
		if sort != expected[i] {
			return empty, stationError("invalid discovery sorts")
		}
	}
	return StationCatalogFacets{Categories: data.Categories, Tags: data.Tags, Sorts: data.Sorts}, nil
}
