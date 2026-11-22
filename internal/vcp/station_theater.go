package vcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const stationTheaterPageSize = 30

// StationOperatorID is the configured operator for desktop discovery.
func StationOperatorID() string {
	operator := strings.TrimSpace(os.Getenv("FLASHMUSIC_STATION_OPERATOR_ID"))
	if operator == "" {
		return "op-admin-root"
	}
	return operator
}

// FetchStationTheaterPage reads the public theater projection used by the mobile apps.
// It shares the Station transport with the desktop metadata and playback adapters.
func FetchStationTheaterPage(ctx context.Context, endpoint, operatorID string, q StationCatalogQuery, board string) (*AudiencePageResult, error) {
	stationMu.RLock()
	client := httpClient
	stationMu.RUnlock()
	a, err := NewStationAdapter(StationAdapterOptions{
		BaseURL: endpoint, TrustedOrigin: "https://open.flashvcp.org", HTTPClient: client,
	})
	if err != nil {
		return nil, err
	}
	operator, err := normalizeStationIdentity(operatorID)
	if err != nil {
		return nil, err
	}

	path := "/api/v1/station/dramas"
	var query url.Values
	if board == "" {
		if err := q.validate(); err != nil {
			return nil, err
		}
		query = q.params(operator)
	} else {
		if board != "recommend" && board != "hot" && board != "new" {
			return nil, stationError("invalid ranking board")
		}
		if !stationDiscoveryText(q.Category, 128) {
			return nil, stationError("invalid ranking category")
		}
		category := strings.TrimSpace(q.Category)
		if category == "" {
			category = "全部"
		}
		q.Page, q.PageSize = 1, stationTheaterPageSize
		path += "/rankings"
		query = url.Values{"operatorId": {operator}, "board": {board}, "category": {category}, "limit": {strconv.Itoa(q.PageSize)}}
	}

	// Mobile discovery can add presentation fields independently of the desktop
	// metadata contract. Decode the fields the theater uses from each row.
	var data json.RawMessage
	if err := a.request(ctx, http.MethodGet, path, query, nil, operator, "", "", &data); err != nil {
		return nil, err
	}
	var response struct {
		List []struct {
			CloudDramaID  string   `json:"cloudDramaId"`
			Title         string   `json:"title"`
			Intro         string   `json:"intro"`
			Description   string   `json:"description"`
			CoverURL      string   `json:"coverUrl"`
			Category      string   `json:"category"`
			Tags          []string `json:"tags"`
			TotalEpisodes int      `json:"totalEpisodes"`
			Views         int64    `json:"views"`
			HeatScore     int64    `json:"heatScore"`
			Origin        string   `json:"origin"`
		} `json:"list"`
		Total    *int   `json:"total"`
		Page     int    `json:"page"`
		PageSize int    `json:"pageSize"`
		Board    string `json:"board"`
		Category string `json:"category"`
	}
	if err := json.Unmarshal(data, &response); err != nil || response.List == nil || len(response.List) > q.PageSize {
		return nil, stationError("invalid theater result")
	}

	total := len(response.List)
	if board == "" {
		if response.Total == nil || *response.Total < total || response.Page != q.Page || response.PageSize != q.PageSize {
			return nil, stationError("invalid theater pagination")
		}
		total = *response.Total
	} else if response.Board != board || response.Category != query.Get("category") {
		return nil, stationError("mismatched ranking result")
	}
	result := &AudiencePageResult{
		Total: total, Page: q.Page, PageSize: q.PageSize,
		TotalPages: max(1, (max(1, total)-1)/q.PageSize+1),
		Items:      make([]*DramaItem, 0, len(response.List)),
	}
	seen := make(map[string]bool, len(response.List))
	for _, row := range response.List {
		if !stationIdentity(row.CloudDramaID) || seen[row.CloudDramaID] || row.TotalEpisodes < 0 {
			return nil, stationError("invalid theater drama metadata")
		}
		seen[row.CloudDramaID] = true
		description := row.Intro
		if description == "" {
			description = row.Description
		}
		origin, mode := OriginCloud, "FlashVCP 站长聚合 · 方案 A 直拉"
		if row.Origin == "station" {
			origin, mode = OriginStation, "站长直供 · 方案 A 直拉"
		}
		result.Items = append(result.Items, &DramaItem{
			ID: stableDramaUIID(strings.TrimPrefix(row.CloudDramaID, "drama-")), CloudDramaID: row.CloudDramaID,
			Title: strings.Trim(row.Title, "[]"), CoverURL: strings.TrimSpace(row.CoverURL),
			Category: row.Category, Tags: row.Tags, EpisodeCount: row.TotalEpisodes,
			Description: description, PlayCount: max(row.Views, row.HeatScore),
			Origin: origin, StreamMode: mode,
		})
	}
	return result, nil
}
