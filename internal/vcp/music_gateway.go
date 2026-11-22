package vcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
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

// cleanMusicTitle strips bracketed subtitles like (影视剧《...》插曲) to improve search accuracy.
func cleanMusicTitle(title string) string {
	t := title
	for {
		start := strings.IndexAny(t, "(（[【")
		if start == -1 {
			break
		}
		end := strings.IndexAny(t[start:], ")）]】")
		if end == -1 {
			break
		}
		t = strings.TrimSpace(t[:start] + t[start+end+len(")")-1:])
	}
	t = strings.TrimSpace(t)
	if t == "" {
		return title
	}
	return t
}

func queryDirectPlayIntent(trackID, quality string) (*MusicPlayIntentResult, error) {
	if quality == "" {
		quality = "lossless"
	}
	payload := map[string]any{
		"trackId":        trackID,
		"clientRegion":   "CN",
		"quality":        quality,
		"excludeSources": []string{"youtube-audio"},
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

// ResolvePlayIntent requests the server dedicated line routing for a track.
// Handles both 64-bit server track IDs and legacy third-party IDs seamlessly.
func ResolvePlayIntent(trackID, title, artist, quality string) (*MusicPlayIntentResult, error) {
	// 1. 若 trackID 是服务端标准 64 位数字 ID (长度通常 >= 18)，优先直接请求
	if len(trackID) >= 18 {
		if res, err := queryDirectPlayIntent(trackID, quality); err == nil && res != nil && res.URL != "" {
			return res, nil
		}
	}

	// 2. 若 trackID 缺失、或者为较短的第三方老 ID、或者直接查 404，通过全网统一倒排引擎智能匹配
	var searchQueries []string
	cleanT := cleanMusicTitle(title)
	if title != "" && artist != "" {
		searchQueries = append(searchQueries, title+" "+artist)
		if cleanT != title {
			searchQueries = append(searchQueries, cleanT+" "+artist)
		}
	} else if title != "" {
		searchQueries = append(searchQueries, title)
		if cleanT != title {
			searchQueries = append(searchQueries, cleanT)
		}
	}

	for _, q := range searchQueries {
		tracks, err := SearchMusic(q, 1, 3)
		if err == nil && len(tracks) > 0 {
			for _, tr := range tracks {
				if tr.TrackID != "" {
					if res, err := queryDirectPlayIntent(tr.TrackID, quality); err == nil && res != nil && res.URL != "" {
						return res, nil
					}
				}
			}
		}
	}

	// 3. 兜底尝试原始 trackID
	if trackID != "" {
		return queryDirectPlayIntent(trackID, quality)
	}

	return nil, fmt.Errorf("no matching stream found for title=%q artist=%q", title, artist)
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
