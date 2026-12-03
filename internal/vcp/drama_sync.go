package vcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type DramaSyncResult struct {
	Mode         string
	TotalActive  int
	Items        []*DramaItem
	RemovedUIIDs []int64
	NextCursor   int
	HasMore      bool
	ServerTimeMs int64
}

type syncDramaRow struct {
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
	Origin         string   `json:"origin"`
	SourcePlatform string   `json:"sourcePlatform"`
	SourceLabel    string   `json:"sourceLabel"`
}

// FetchStationDramaSync 从网关拉取短剧全量分片或增量同步数据（含已下架 RemovedUIIDs）
func FetchStationDramaSync(ctx context.Context, endpoint, operatorID string, sinceMs int64, cursor, limit int) (*DramaSyncResult, error) {
	stationMu.RLock()
	client := httpClient
	stationMu.RUnlock()
	return FetchStationDramaSyncWithOptions(ctx, endpoint, "https://open.flashvcp.org", client, operatorID, sinceMs, cursor, limit)
}

// FetchStationDramaSyncWithOptions 允许测试传入 mock TLS server 与 client
func FetchStationDramaSyncWithOptions(ctx context.Context, endpoint, trustedOrigin string, customClient *http.Client, operatorID string, sinceMs int64, cursor, limit int) (*DramaSyncResult, error) {
	if limit <= 0 {
		limit = 1000
	}
	if customClient == nil {
		stationMu.RLock()
		customClient = httpClient
		stationMu.RUnlock()
	}
	a, err := NewStationAdapter(StationAdapterOptions{
		BaseURL: endpoint, TrustedOrigin: trustedOrigin, HTTPClient: customClient,
	})
	if err != nil {
		return nil, err
	}
	operator, err := normalizeStationIdentity(operatorID)
	if err != nil {
		return nil, err
	}

	query := url.Values{}
	query.Set("since", strconv.FormatInt(sinceMs, 10))
	query.Set("cursor", strconv.Itoa(cursor))
	query.Set("limit", strconv.Itoa(limit))

	var rawData json.RawMessage
	if err := a.request(ctx, http.MethodGet, "/api/v1/station/dramas/sync", query, nil, operator, "", "", &rawData); err != nil {
		return nil, err
	}

	var payload struct {
		Mode         string         `json:"mode"`
		TotalActive  int            `json:"totalActive"`
		Items        []syncDramaRow `json:"items"`
		RemovedIds   []string       `json:"removedIds"`
		NextCursor   int            `json:"nextCursor"`
		HasMore      bool           `json:"hasMore"`
		ServerTimeMs int64          `json:"serverTimeMs"`
	}
	if err := json.Unmarshal(rawData, &payload); err != nil {
		return nil, stationError("invalid drama sync payload")
	}

	items := make([]*DramaItem, 0, len(payload.Items))
	for _, row := range payload.Items {
		if !stationIdentity(row.CloudDramaID) {
			continue
		}
		desc := row.Intro
		if desc == "" {
			desc = row.Description
		}
		origin, mode := OriginCloud, "FlashVCP 站长聚合 · 本地极速库"
		if row.Origin == "station" {
			origin, mode = OriginStation, "站长直供 · 本地极速库"
		}
		sid := strings.TrimPrefix(row.CloudDramaID, "drama-")
		items = append(items, &DramaItem{
			ID:           stableDramaUIID(sid),
			CloudDramaID: row.CloudDramaID,
			Title:        strings.Trim(row.Title, "[]"),
			CoverURL:     strings.TrimSpace(row.CoverURL),
			Category:     row.Category,
			Tags:         row.Tags,
			EpisodeCount: row.TotalEpisodes,
			Description:  desc,
			PlayCount:    max(row.Views, row.HeatScore),
			Origin:         origin,
			SourcePlatform: strings.TrimSpace(row.SourcePlatform),
			SourceLabel:    strings.TrimSpace(row.SourceLabel),
			StreamMode:     mode,
		})
	}

	removedUIIDs := make([]int64, 0, len(payload.RemovedIds))
	for _, rawSid := range payload.RemovedIds {
		sid := strings.TrimPrefix(strings.TrimSpace(rawSid), "drama-")
		if sid == "" {
			continue
		}
		if id := stableDramaUIID(sid); id > 0 {
			removedUIIDs = append(removedUIIDs, id)
		}
	}

	return &DramaSyncResult{
		Mode:         payload.Mode,
		TotalActive:  payload.TotalActive,
		Items:        items,
		RemovedUIIDs: removedUIIDs,
		NextCursor:   payload.NextCursor,
		HasMore:      payload.HasMore,
		ServerTimeMs: payload.ServerTimeMs,
	}, nil
}
