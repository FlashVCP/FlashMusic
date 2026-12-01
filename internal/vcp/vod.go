package vcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const vodResponseLimit = 8 << 20

type VodEpisode struct {
	Number int    `json:"episodeNumber"`
	Title  string `json:"title"`
	URL    string `json:"streamUrl"`
}

type VodLine struct {
	Site     string       `json:"site"`
	Name     string       `json:"siteName"`
	Episodes []VodEpisode `json:"episodes"`
}

type VodItem struct {
	ID              string       `json:"vodId"`
	Title           string       `json:"title"`
	Cover           string       `json:"coverUrl"`
	Category        string       `json:"category"`
	Year            string       `json:"year"`
	Remarks         string       `json:"remarks"`
	Intro           string       `json:"intro"`
	Badge           string       `json:"badge,omitempty"`
	Score           string       `json:"score,omitempty"`
	WeightedScore   float64      `json:"weightedScore,omitempty"`
	HotScore        float64      `json:"hotScore,omitempty"`
	Tags            []string     `json:"tags,omitempty"`
	Lang            string       `json:"lang,omitempty"`
	MaxSpeedKBps    int          `json:"maxSpeedKBps,omitempty"`
	IsTrendingToday bool         `json:"isTrendingToday,omitempty"`
	IsTheatricalCN  bool         `json:"isTheatricalCN,omitempty"`
	ReleaseDate     string       `json:"releaseDate,omitempty"`
	StreamURL       string       `json:"streamUrl,omitempty"`
	Episodes        []VodEpisode `json:"episodes,omitempty"`
	Sources         []VodLine    `json:"sources,omitempty"`
}

type LiveChannelItem struct {
	ChannelID      string   `json:"id"`
	ChannelNumber  int      `json:"channelNumber,omitempty"`
	Title          string   `json:"name"`
	LogoURL        string   `json:"logo"`
	Category       string   `json:"category"`
	Badge          string   `json:"badge,omitempty"`
	CurrentProgram string   `json:"currentProgram,omitempty"`
	StreamURL      string   `json:"streamUrl"`
	BackupURLs     []string `json:"backupUrls,omitempty"`
}

// UnmarshalJSON accepts both canonical gateway fields (id/name/logo) and legacy aliases (channelId/title/logoUrl).
func (c *LiveChannelItem) UnmarshalJSON(data []byte) error {
	type rawLive struct {
		ID             string   `json:"id"`
		ChannelID      string   `json:"channelId"`
		ChannelNumber  int      `json:"channelNumber"`
		Name           string   `json:"name"`
		Title          string   `json:"title"`
		Logo           string   `json:"logo"`
		LogoURL        string   `json:"logoUrl"`
		Category       string   `json:"category"`
		Badge          string   `json:"badge"`
		CurrentProgram string   `json:"currentProgram"`
		StreamURL      string   `json:"streamUrl"`
		BackupURLs     []string `json:"backupUrls"`
	}
	var raw rawLive
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	c.ChannelID = raw.ID
	if c.ChannelID == "" {
		c.ChannelID = raw.ChannelID
	}
	c.ChannelNumber = raw.ChannelNumber
	c.Title = raw.Name
	if c.Title == "" {
		c.Title = raw.Title
	}
	c.LogoURL = raw.Logo
	if c.LogoURL == "" {
		c.LogoURL = raw.LogoURL
	}
	c.Category = raw.Category
	c.Badge = raw.Badge
	c.CurrentProgram = raw.CurrentProgram
	c.StreamURL = raw.StreamURL
	c.BackupURLs = raw.BackupURLs
	return nil
}

type VodPage struct {
	List       []VodItem         `json:"list"`
	Total      int               `json:"total"`
	Categories []string          `json:"categories,omitempty"`
	Channels   []LiveChannelItem `json:"channels,omitempty"`
}

// FetchVodPage reads a lightweight, paginated catalog from the selected Station.
func FetchVodPage(ctx context.Context, endpoint, category, search string, page, limit int) (VodPage, error) {
	if page < 1 || limit < 1 {
		return VodPage{}, errors.New("invalid VOD pagination")
	}
	query := url.Values{
		"lite": {"1"}, "page": {strconv.Itoa(page)}, "limit": {strconv.Itoa(limit)},
	}
	if category = strings.TrimSpace(category); category != "" && category != "全部" {
		query.Set("category", category)
	}
	if search = strings.TrimSpace(search); search != "" {
		query.Set("search", search)
	}
	result, err := fetchVod[VodPage](ctx, endpoint, "/api/v1/vod/home", query)
	if err != nil {
		return VodPage{}, err
	}
	if result.List == nil || result.Total < len(result.List) {
		return VodPage{}, errors.New("invalid VOD catalog")
	}
	return *result, nil
}

// FetchVodDetail retrieves playback lines for the exact requested title.
func FetchVodDetail(ctx context.Context, endpoint, id string) (*VodItem, error) {
	if id = strings.TrimSpace(id); id == "" {
		return nil, errors.New("missing VOD ID")
	}
	item, err := fetchVod[VodItem](ctx, endpoint, "/api/v1/vod/detail", url.Values{"vodId": {id}})
	if err != nil {
		return nil, err
	}
	if item.ID != id {
		return nil, errors.New("VOD detail does not match the requested title")
	}
	if len(item.Sources) == 0 {
		episodes := item.Episodes
		if len(episodes) == 0 && item.StreamURL != "" {
			episodes = []VodEpisode{{Number: 1, Title: "正片", URL: item.StreamURL}}
		}
		if len(episodes) > 0 {
			item.Sources = []VodLine{{Site: "default", Name: "默认线路", Episodes: episodes}}
		}
	}
	return item, nil
}

func fetchVod[T any](ctx context.Context, endpoint, path string, query url.Values) (*T, error) {
	base, err := stationOrigin(endpoint)
	if err != nil {
		return nil, err
	}
	if base.Scheme != "https" && !(base.Scheme == "http" &&
		(base.Hostname() == "127.0.0.1" || base.Hostname() == "::1" || base.Hostname() == "localhost")) {
		return nil, errors.New("VOD station requires HTTPS")
	}
	address := base.ResolveReference(&url.URL{Path: path, RawQuery: query.Encode()})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")
	client := http.Client{
		Timeout: 12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("VOD station returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, vodResponseLimit+1))
	if err != nil {
		return nil, err
	}
	if len(body) > vodResponseLimit {
		return nil, errors.New("VOD station response is too large")
	}
	var result struct {
		Code *int `json:"code"`
		Data *T   `json:"data"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}
	if result.Code == nil || *result.Code != 0 || result.Data == nil {
		return nil, errors.New("VOD station returned no data")
	}
	return result.Data, nil
}

type VodLiveData struct {
	Channels []LiveChannelItem `json:"channels"`
}

// FetchVodLive fetches TV live channels from the Station.
func FetchVodLive(ctx context.Context, endpoint string) ([]LiveChannelItem, error) {
	result, err := fetchVod[VodLiveData](ctx, endpoint, "/api/v1/vod/live", nil)
	if err != nil {
		return nil, err
	}
	return result.Channels, nil
}
