package vcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DramaSeasonItem represents a season or related drama returned by GET /api/v1/station/dramas/:cloudDramaId/seasons.
type DramaSeasonItem struct {
	CloudDramaID   string `json:"cloudDramaId"`
	SourceSeriesID string `json:"sourceSeriesId"`
	Title          string `json:"title"`
	CoverURL       string `json:"coverUrl"`
	Intro          string `json:"intro"`
	TotalEpisodes  int    `json:"totalEpisodes"`
	SeasonNumber   int    `json:"seasonNumber"`
	SeasonLabel    string `json:"seasonLabel"`
	HeatText       string `json:"heatText"`
	IsCurrent      bool   `json:"isCurrent"`
}

func (s DramaSeasonItem) ToDramaItem() *DramaItem {
	sid := strings.TrimPrefix(strings.TrimSpace(s.SourceSeriesID), "drama-")
	if sid == "" {
		sid = strings.TrimPrefix(strings.TrimSpace(s.CloudDramaID), "drama-")
	}
	idNum, _ := strconv.ParseInt(sid, 10, 64)
	return &DramaItem{
		ID:           idNum,
		CloudDramaID: s.CloudDramaID,
		Title:        s.Title,
		CoverURL:     s.CoverURL,
		Description:  s.Intro,
		EpisodeCount: s.TotalEpisodes,
		StationURL:   GetStationEndpoint(),
	}
}

// FetchDramaSeasons queries /api/v1/station/dramas/:cloudDramaId/seasons on the station gateway.
func FetchDramaSeasons(ctx context.Context, cloudDramaID, title string) ([]DramaSeasonItem, []DramaSeasonItem, error) {
	cleanID := strings.TrimSpace(cloudDramaID)
	if cleanID == "" {
		return nil, nil, fmt.Errorf("empty cloudDramaId")
	}
	base := strings.TrimRight(GetStationEndpoint(), "/")
	u := fmt.Sprintf("%s/api/v1/station/dramas/%s/seasons", base, url.PathEscape(cleanID))
	if strings.TrimSpace(title) != "" {
		u += "?title=" + url.QueryEscape(strings.TrimSpace(title))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, err
	}
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	var parsed struct {
		Code int `json:"code"`
		Data struct {
			Seasons       []DramaSeasonItem `json:"seasons"`
			RelatedDramas []DramaSeasonItem `json:"relatedDramas"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, nil, err
	}
	if parsed.Code != 0 {
		return nil, nil, fmt.Errorf("seasons api code=%d", parsed.Code)
	}
	return parsed.Data.Seasons, parsed.Data.RelatedDramas, nil
}
