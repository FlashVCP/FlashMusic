package vcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const stationTheaterPageSize = 30

type TheaterRankingInfo struct {
	Source            string    `json:"source"`
	UpdatedAt         time.Time `json:"updatedAt"`
	OfficialUpdatedAt string    `json:"officialUpdatedAt"`
	Stale             bool      `json:"stale"`
}

type TheaterRankingBoard struct {
	ID, Name string
}

func TheaterRankingBoards(category string) []TheaterRankingBoard {
	boards := []TheaterRankingBoard{
		{"hot", "热播榜"}, {"prestige", "臻果榜"}, {"subscribe", "预约榜"},
		{"new", "新剧榜"}, {"search", "热搜榜"}, {"must", "必看榜"}, {"followed", "收藏榜"},
	}
	switch category {
	case "全部":
		return boards
	case "漫剧":
		return []TheaterRankingBoard{boards[0], boards[3], boards[4]}
	case "真人剧", "AI剧":
		return append(boards[:1:1], boards[3:]...)
	default:
		return nil
	}
}

func IsTheaterRankingBoard(board, category string) bool {
	for _, candidate := range TheaterRankingBoards(category) {
		if candidate.ID == board {
			return true
		}
	}
	return false
}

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
		category := strings.TrimSpace(q.Category)
		if category == "" {
			category = "全部"
		}
		if !IsTheaterRankingBoard(board, category) {
			return nil, stationError("invalid ranking board or category")
		}
		q.Page, q.PageSize = 1, stationTheaterPageSize
		path += "/rankings"
		query = url.Values{"operatorId": {operator}, "board": {board}, "category": {category}, "source": {"hongguo"}}
	}

	// Mobile discovery can add presentation fields independently of the desktop
	// metadata contract. Decode the fields the theater uses from each row.
	var data json.RawMessage
	if err := a.request(ctx, http.MethodGet, path, query, nil, operator, "", "", &data); err != nil {
		return nil, err
	}
	var response struct {
		TheaterRankingInfo
		List []struct {
			Rank            int      `json:"rank"`
			PlaybackEnabled *bool    `json:"playbackEnabled"`
			CloudDramaID    string   `json:"cloudDramaId"`
			Title           string   `json:"title"`
			Intro           string   `json:"intro"`
			Description     string   `json:"description"`
			CoverURL        string   `json:"coverUrl"`
			Category        string   `json:"category"`
			Tags            []string `json:"tags"`
			TotalEpisodes   int      `json:"totalEpisodes"`
			Views           int64    `json:"views"`
			HeatScore       int64    `json:"heatScore"`
			Origin          string   `json:"origin"`
		} `json:"list"`
		Total    *int   `json:"total"`
		Page     int    `json:"page"`
		PageSize int    `json:"pageSize"`
		Board    string `json:"board"`
		Category string `json:"category"`
	}
	if err := json.Unmarshal(data, &response); err != nil || response.List == nil || (board == "" && len(response.List) > q.PageSize) {
		return nil, stationError("invalid theater result")
	}

	total := len(response.List)
	if board == "" {
		if response.Total == nil || *response.Total < total || response.Page != q.Page || response.PageSize != q.PageSize {
			return nil, stationError("invalid theater pagination")
		}
		total = *response.Total
	} else if response.Board != board || response.Category != query.Get("category") || response.Source != "hongguo" || response.UpdatedAt.IsZero() {
		return nil, stationError("mismatched ranking result")
	}
	result := &AudiencePageResult{
		Total: total, Page: q.Page, PageSize: q.PageSize,
		TotalPages: max(1, (max(1, total)-1)/q.PageSize+1),
		Items:      make([]*DramaItem, 0, len(response.List)),
	}
	if board != "" {
		result.PageSize, result.TotalPages = total, 1
		result.Ranking = &response.TheaterRankingInfo
	}
	seen := make(map[string]bool, len(response.List))
	for index, row := range response.List {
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
		title := strings.Trim(row.Title, "[]")
		rank, awaitingRelease := 0, false
		if board != "" {
			if row.Rank != index+1 || row.Title == "" {
				return nil, stationError("invalid official ranking position or title")
			}
			title, rank = row.Title, row.Rank
			awaitingRelease = row.PlaybackEnabled != nil && !*row.PlaybackEnabled
		}
		result.Items = append(result.Items, &DramaItem{
			ID: stableDramaUIID(strings.TrimPrefix(row.CloudDramaID, "drama-")), CloudDramaID: row.CloudDramaID,
			Title: title, CoverURL: strings.TrimSpace(row.CoverURL),
			Category: row.Category, Tags: row.Tags, EpisodeCount: row.TotalEpisodes,
			Description: description, PlayCount: max(row.Views, row.HeatScore),
			Origin: origin, StreamMode: mode, RankingPosition: rank, AwaitingRelease: awaitingRelease,
		})
	}
	return result, nil
}
