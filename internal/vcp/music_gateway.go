package vcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// ServerMusicBaseURL points to the official FlashVCP Music Gateway.
const ServerMusicBaseURL = "https://open.flashvcp.org/api/music"

// MusicTrack represents a universal unified track from the server.
type MusicTrack struct {
	TrackID    string `json:"trackId"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	Album      string `json:"album"`
	DurationMs int64  `json:"durationMs"`
	Region     string `json:"region"`
	CoverURL   string `json:"coverUrl"`
}

// MusicPlayIntentResult is the response from /api/music/play-intent.
type MusicPlayIntentResult struct {
	OK            bool              `json:"ok"`
	URL           string            `json:"url"`
	Headers       map[string]string `json:"headers"`
	Bitrate       int               `json:"br"`
	Format        string            `json:"format"`
	Source        string            `json:"source"`        // "go-netease", "go-qq", "go-migu", "cold", "edge-cache"
	Quality       string            `json:"quality"`       // "lossless", "hq"
	ResolverRoute string            `json:"resolverRoute"` // e.g. "tigerwise-cn"
}

// MusicChart represents a chart metadata entry from /api/music/charts.
type MusicChart struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Region     string `json:"region"`
	CoverURL   string `json:"coverUrl"`
	UpdatedAt  string `json:"updatedAt"`
	TrackCount int    `json:"trackCount"`
}

var musicHttpClient = &http.Client{Timeout: 10 * time.Second}

// ResolvePlayIntent requests the server dedicated line routing for a track.
func ResolvePlayIntent(trackID, title, artist, quality string) (*MusicPlayIntentResult, error) {
	if quality == "" {
		quality = "lossless"
	}

	payload := map[string]any{
		"quality": quality,
	}
	if trackID != "" {
		payload["trackId"] = trackID
	}
	if title != "" {
		payload["title"] = title
	}
	if artist != "" {
		payload["artist"] = artist
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest("POST", ServerMusicBaseURL+"/play-intent", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")

	resp, err := musicHttpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("server play-intent HTTP %d", resp.StatusCode)
	}

	var res struct {
		Code int                   `json:"code"`
		Data MusicPlayIntentResult `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	if res.Code != 0 || res.Data.URL == "" {
		return nil, fmt.Errorf("server play-intent unavailable: code %d", res.Code)
	}
	return &res.Data, nil
}

// SearchMusic queries the server 40M+ cold catalog and VIP lines.
func SearchMusic(query string, page, limit int) ([]MusicTrack, error) {
	if limit <= 0 {
		limit = 30
	}
	apiURL := fmt.Sprintf("%s/search?q=%s&limit=%d", ServerMusicBaseURL, url.QueryEscape(query), limit)
	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")

	resp, err := musicHttpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var res struct {
		Code int `json:"code"`
		Data struct {
			Tracks []MusicTrack `json:"tracks"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	return res.Data.Tracks, nil
}

// FetchCharts retrieves official charts from the server.
func FetchCharts() ([]MusicChart, error) {
	req, err := http.NewRequest("GET", ServerMusicBaseURL+"/charts", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")

	resp, err := musicHttpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var res struct {
		Code int          `json:"code"`
		Data []MusicChart `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	return res.Data, nil
}

// FetchChartTracks retrieves tracks belonging to a chart.
func FetchChartTracks(chartID string, page, limit int) ([]MusicTrack, error) {
	if limit <= 0 {
		limit = 50
	}
	apiURL := fmt.Sprintf("%s/charts/%s?page=%d&limit=%d", ServerMusicBaseURL, url.PathEscape(chartID), page, limit)
	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")

	resp, err := musicHttpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var res struct {
		Code int `json:"code"`
		Data struct {
			Tracks []MusicTrack `json:"tracks"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	return res.Data.Tracks, nil
}

// FetchLyrics fetches synced lyrics for a track from the server.
func FetchLyrics(trackID string) (string, error) {
	apiURL := fmt.Sprintf("%s/lyric?trackId=%s", ServerMusicBaseURL, url.QueryEscape(trackID))
	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")

	resp, err := musicHttpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var res struct {
		Code int `json:"code"`
		Data struct {
			LrcText string `json:"lrcText"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return "", err
	}
	return res.Data.LrcText, nil
}
