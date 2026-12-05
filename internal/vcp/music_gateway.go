package vcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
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

var musicHttpClient = &http.Client{Timeout: 6 * time.Second}

// CleanMusicTitle strips bracketed subtitles and extraneous prefixes/suffixes
// like (影视剧《...》插曲), [Live], (伴奏), 【高音质】 to normalize queries.
func CleanMusicTitle(title string) string {
	openPairs := map[rune]rune{
		'(': ')',
		'（': '）',
		'[': ']',
		'【': '】',
		'{': '}',
		'《': '》',
	}

	var sb strings.Builder
	runes := []rune(title)
	n := len(runes)
	i := 0

	for i < n {
		r := runes[i]
		if closer, isOpener := openPairs[r]; isOpener {
			depth := 1
			j := i + 1
			for j < n {
				if runes[j] == r {
					depth++
				} else if runes[j] == closer {
					depth--
					if depth == 0 {
						break
					}
				}
				j++
			}
			if j < n && runes[j] == closer {
				i = j + 1
				continue
			} else {
				break
			}
		}
		sb.WriteRune(r)
		i++
	}

	cleaned := strings.TrimSpace(sb.String())
	if cleaned == "" {
		return title
	}
	return cleaned
}

func cleanMusicTitle(title string) string {
	return CleanMusicTitle(title)
}

// RankAndDeduplicateMusicTracks scores and sorts tracks according to match relevance to query,
// favoring official/studio originals over unofficial covers or low-quality clips,
// and de-duplicates identical songs while preserving the best quality entry.
func RankAndDeduplicateMusicTracks(tracks []MusicTrack, query string) []MusicTrack {
	if len(tracks) == 0 {
		return tracks
	}

	qTrim := strings.ToLower(strings.TrimSpace(query))
	qClean := strings.ToLower(CleanMusicTitle(query))
	tokens := strings.Fields(qTrim)

	isSeekingNoise := false
	for _, noise := range []string{"伴奏", "纯音乐", "翻唱", "铃声", "live", "现场"} {
		if strings.Contains(qTrim, noise) {
			isSeekingNoise = true
			break
		}
	}

	type scoredTrack struct {
		track   MusicTrack
		score   int
		origIdx int
	}

	scored := make([]scoredTrack, len(tracks))
	for i, tr := range tracks {
		score := 0
		tLower := strings.ToLower(strings.TrimSpace(tr.Title))
		tClean := strings.ToLower(CleanMusicTitle(tr.Title))
		aLower := strings.ToLower(strings.TrimSpace(tr.Artist))
		alLower := strings.ToLower(strings.TrimSpace(tr.Album))

		// 1. 完全匹配权威得分
		if tLower == qTrim || tClean == qClean {
			score += 120
		} else if strings.HasPrefix(tLower, qTrim) || strings.HasPrefix(tClean, qClean) {
			score += 70
		} else if strings.Contains(tLower, qTrim) || strings.Contains(tClean, qClean) {
			score += 45
		}

		if aLower == qTrim {
			score += 90
		} else if strings.Contains(aLower, qTrim) {
			score += 40
		}

		// 2. Token 交叉命中
		for _, tok := range tokens {
			if tok == "" {
				continue
			}
			if strings.Contains(tLower, tok) {
				score += 30
			}
			if strings.Contains(aLower, tok) {
				score += 25
			}
			if strings.Contains(alLower, tok) {
				score += 10
			}
		}

		// 3. 伴奏/翻唱/铃声过滤与原版加权
		if !isSeekingNoise {
			for _, noise := range []string{"伴奏", "铃声", "纯音乐", "翻唱", "变奏", "片段", "加快版", "慢摇"} {
				if strings.Contains(tLower, noise) || strings.Contains(aLower, noise) {
					score -= 35
					break
				}
			}
			if strings.Contains(tLower, "live") || strings.Contains(tLower, "现场") {
				score -= 15
			}
		}

		// 4. 元数据完整度与时长合理性加分
		if tr.Album != "" {
			score += 15
		}
		if tr.CoverURL != "" {
			score += 15
		}
		if tr.DurationMs >= 90000 && tr.DurationMs <= 420000 {
			score += 15
		} else if tr.DurationMs > 0 && tr.DurationMs < 60000 {
			score -= 40 // 短片段剪辑
		}

		// 5. 64 位大曲库源 (TME/网易/咪咕无损池) 优先加权
		if len(tr.TrackID) >= 18 {
			score += 20
		}

		scored[i] = scoredTrack{track: tr, score: score, origIdx: i}
	}

	// 稳定排序（分数降序，相同分数保持原序）
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].origIdx < scored[j].origIdx
	})

	// 去重：同一首歌名 + 歌手去重，保留最高评分者
	seen := make(map[string]bool)
	var deduped []MusicTrack
	for _, st := range scored {
		key := strings.ToLower(CleanMusicTitle(st.track.Title)) + "||" + strings.ToLower(strings.TrimSpace(st.track.Artist))
		if seen[key] {
			continue
		}
		seen[key] = true
		deduped = append(deduped, st.track)
	}

	return deduped
}

func queryDirectPlayIntent(ctx context.Context, trackID, title, artist, quality string) (*MusicPlayIntentResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if quality == "" {
		quality = "lossless"
	}
	payload := map[string]any{
		"trackId":        trackID,
		"clientRegion":   "CN",
		"quality":        quality,
		"excludeSources": []string{"youtube-audio"},
	}
	if strings.TrimSpace(title) != "" {
		payload["title"] = strings.TrimSpace(title)
	}
	if strings.TrimSpace(artist) != "" {
		payload["artist"] = strings.TrimSpace(artist)
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 4500*time.Millisecond)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, "POST", ServerMusicBaseURL+"/play-intent", bytes.NewReader(bodyBytes))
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
	return ResolvePlayIntentContext(context.Background(), trackID, title, artist, quality)
}

// ResolvePlayIntentContext resolves a playable stream URL with cancellation support
// and bounded concurrent candidate probing to minimize track-switch latency.
func ResolvePlayIntentContext(ctx context.Context, trackID, title, artist, quality string) (*MusicPlayIntentResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var mu sync.Mutex
	triedIDs := make(map[string]bool)
	tryDirect := func(c context.Context, id, candTitle, candArtist, q string) (*MusicPlayIntentResult, error) {
		if c.Err() != nil {
			return nil, c.Err()
		}
		mu.Lock()
		key := id + ":" + q
		if id == "" || triedIDs[key] {
			mu.Unlock()
			return nil, fmt.Errorf("skipped")
		}
		triedIDs[key] = true
		mu.Unlock()
		return queryDirectPlayIntent(c, id, candTitle, candArtist, q)
	}

	// 1. 若 trackID 是服务端标准 64 位数字 ID (长度通常 >= 18)，优先直接请求
	if len(trackID) >= 18 {
		if res, err := tryDirect(ctx, trackID, title, artist, quality); err == nil && res != nil && res.URL != "" {
			return res, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}

	// 2. 若 trackID 缺失、或者为较短的第三方老 ID、或者直接查失败，通过全网统一倒排引擎匹配候选并并发竞速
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

	raceTracks := func(tracks []MusicTrack, q string) *MusicPlayIntentResult {
		if len(tracks) == 0 || ctx.Err() != nil {
			return nil
		}
		limit := min(len(tracks), 3)
		raceCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		type result struct {
			idx int
			res *MusicPlayIntentResult
		}
		ch := make(chan result, limit)
		var wg sync.WaitGroup
		for i := 0; i < limit; i++ {
			tr := tracks[i]
			if tr.TrackID == "" {
				continue
			}
			wg.Add(1)
			go func(idx int, cand MusicTrack) {
				defer wg.Done()
				if res, err := tryDirect(raceCtx, cand.TrackID, cand.Title, cand.Artist, q); err == nil && res != nil && res.URL != "" {
					select {
					case ch <- result{idx: idx, res: res}:
					default:
					}
				}
			}(i, tr)
		}
		go func() {
			wg.Wait()
			close(ch)
		}()

		for item := range ch {
			if item.res != nil && item.res.URL != "" {
				cancel()
				return item.res
			}
		}
		return nil
	}

	for _, q := range searchQueries {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		tracks, err := SearchMusicContext(ctx, q, 1, 5)
		if err == nil && len(tracks) > 0 {
			if res := raceTracks(tracks, quality); res != nil {
				return res, nil
			}
			if quality != "standard" && ctx.Err() == nil {
				if res := raceTracks(tracks, "standard"); res != nil {
					return res, nil
				}
			}
		}
	}

	// 3. 兜底尝试原始 trackID
	if trackID != "" && ctx.Err() == nil {
		return tryDirect(ctx, trackID, title, artist, quality)
	}

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, fmt.Errorf("no matching stream found for title=%q artist=%q", title, artist)
}

// SearchMusic queries the server 40M+ cold catalog and VIP lines.
func SearchMusic(query string, page, limit int) ([]MusicTrack, error) {
	return SearchMusicContext(context.Background(), query, page, limit)
}

// SearchMusicContext queries the server catalog with context cancellation support.
func SearchMusicContext(ctx context.Context, query string, page, limit int) ([]MusicTrack, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 30
	}
	reqCtx, cancel := context.WithTimeout(ctx, 4500*time.Millisecond)
	defer cancel()

	apiURL := fmt.Sprintf("%s/search?q=%s&page=%d&limit=%d", ServerMusicBaseURL, url.QueryEscape(query), page, limit)
	req, err := http.NewRequestWithContext(reqCtx, "GET", apiURL, nil)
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
	return RankAndDeduplicateMusicTracks(res.Data.Tracks, query), nil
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

// ListeningMode describes a curated music channel served by /api/music/modes.
type ListeningMode struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Subtitle   string `json:"subtitle"`
	Kind       string `json:"kind"`
	Category   string `json:"category"`
	CoverURL   string `json:"coverUrl"`
	TrackCount int    `json:"trackCount"`
}

// FetchRecommendFeed retrieves personalized active tracks keyed by DID nodeAddress.
func FetchRecommendFeed(nodeAddress string, limit int) (string, []MusicTrack, error) {
	if limit <= 0 {
		limit = 30
	}
	apiURL := fmt.Sprintf("%s/recommend/feed?limit=%d", ServerMusicBaseURL, limit)
	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")
	if addr := strings.TrimSpace(nodeAddress); addr != "" {
		req.Header.Set("X-Node-Address", addr)
	}
	resp, err := musicHttpClient.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()

	var res struct {
		Code int `json:"code"`
		Data struct {
			TimeSlot string       `json:"timeSlot"`
			Tracks   []MusicTrack `json:"tracks"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return "", nil, err
	}
	return res.Data.TimeSlot, res.Data.Tracks, nil
}

// FetchListeningModes retrieves all 32 listening channels from the gateway.
func FetchListeningModes() ([]ListeningMode, error) {
	req, err := http.NewRequest("GET", ServerMusicBaseURL+"/modes", nil)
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
			Modes []ListeningMode `json:"modes"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	return res.Data.Modes, nil
}

// FetchModeTracks retrieves tracks belonging to a listening mode channel.
func FetchModeTracks(modeID string, shuffle bool, limit int) ([]MusicTrack, error) {
	if limit <= 0 {
		limit = 40
	}
	shuf := "0"
	if shuffle {
		shuf = "1"
	}
	apiURL := fmt.Sprintf("%s/mode/%s/tracks?shuffle=%s&limit=%d", ServerMusicBaseURL, url.PathEscape(modeID), shuf, limit)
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

// ReportMusicFeedback sends DID-scoped playback feedback (like/unlike/complete/skip_early).
func ReportMusicFeedback(nodeAddress, trackID, title, artist, modeID, action string) {
	addr := strings.TrimSpace(nodeAddress)
	if addr == "" || strings.TrimSpace(action) == "" {
		return
	}
	payload := map[string]string{
		"nodeAddress": addr,
		"trackId":     trackID,
		"title":       title,
		"artist":      artist,
		"modeId":      modeID,
		"action":      action,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	req, err := http.NewRequest("POST", ServerMusicBaseURL+"/feedback", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "FlashVCP-Desktop/1.0")
	req.Header.Set("X-Node-Address", addr)
	resp, err := musicHttpClient.Do(req)
	if err == nil && resp != nil {
		resp.Body.Close()
	}
}
