package vcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// AudiobookItem models an audiobook or novel returned by the Station Master.
type AudiobookItem struct {
	BookID      string   `json:"bookId"`
	Title       string   `json:"title"`
	Author      string   `json:"author"`
	Category    string   `json:"category"`
	Score       string   `json:"score"`
	Abstract    string   `json:"abstract"`
	CoverURL    string   `json:"coverUrl"`
	ReadCount   int64    `json:"readCount"`
	ListenCount int64    `json:"listenCount"`
	WordCount   int64    `json:"wordCount"`
	IsFinished  bool     `json:"isFinished"`
	Tags        []string `json:"tags"`
	Kind        string   `json:"kind"` // "listen" or "novel"
}

// AudiobookChapter models an episode or chapter item.
type AudiobookChapter struct {
	ItemID          string  `json:"itemId"`
	ChapterNumber   int     `json:"chapterNumber"`
	Title           string  `json:"title"`
	DurationSeconds float64 `json:"durationSeconds"`
}

// AudiobookTone models an AI reading tone.
type AudiobookTone struct {
	ID      int    `json:"id"`
	Title   string `json:"title"`
	IconURL string `json:"iconUrl"`
}

// AudiobookPlayIntentResult models the resolved playback stream and text.
type AudiobookPlayIntentResult struct {
	BookID         string            `json:"bookId"`
	ItemID         string            `json:"itemId"`
	PlayURL        string            `json:"playUrl"`
	CdnFallbackURL string            `json:"cdnFallbackUrl"`
	CandidateURLs  []string          `json:"candidateUrls"`
	L1Headers      map[string]string `json:"l1Headers"`
	TTLSeconds     int               `json:"ttlSeconds"`
	Content        string            `json:"content"`
	Paragraphs     []string          `json:"paragraphs"`
	Encryption     struct {
		Scheme string `json:"scheme"`
		KeyHex string `json:"keyHex"`
		KID    string `json:"kid"`
	} `json:"encryption"`
}

var audiobookHTTPClient = &http.Client{
	Timeout: 10 * time.Second,
}

func getCandidateStationEndpoints() []string {
	primary := strings.TrimRight(GetStationEndpoint(), "/")
	candidates := []string{primary}
	fallbacks := []string{"https://open.flashvcp.org", "https://origin.flashvcp.org"}
	for _, fb := range fallbacks {
		if fb != primary {
			candidates = append(candidates, fb)
		}
	}
	return candidates
}

// FetchAudiobookFeed queries the Station Master /api/v1/station/audiobooks endpoint.
func FetchAudiobookFeed(ctx context.Context, kind, board string, offset, limit int, query, category string) ([]AudiobookItem, bool, error) {
	if kind != "novel" {
		kind = "listen"
	}
	if board == "" {
		board = "recommend"
	}
	if limit <= 0 {
		limit = 24
	}

	params := url.Values{}
	params.Set("kind", kind)
	params.Set("offset", fmt.Sprintf("%d", offset))
	params.Set("limit", fmt.Sprintf("%d", limit))
	if board != "" {
		params.Set("board", board)
	}
	if strings.TrimSpace(category) != "" && category != "全部" && !strings.HasPrefix(category, "📚") {
		params.Set("category", strings.TrimSpace(category))
	}
	if strings.TrimSpace(query) != "" {
		params.Set("q", strings.TrimSpace(query))
	}

	var lastErr error
	for _, base := range getCandidateStationEndpoints() {
		reqURL := fmt.Sprintf("%s/api/v1/station/audiobooks?%s", base, params.Encode())
		req, err := http.NewRequestWithContext(ctx, "GET", reqURL, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "FlashMusic-Desktop/0.2.0")
		req.Header.Set("X-VCP-Client", "desktop")

		resp, err := audiobookHTTPClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}

		var res struct {
			Code int `json:"code"`
			Data struct {
				Ok      bool            `json:"ok"`
				HasMore bool            `json:"hasMore"`
				Items   []AudiobookItem `json:"items"`
			} `json:"data"`
		}
		err = json.NewDecoder(resp.Body).Decode(&res)
		_ = resp.Body.Close()

		if err == nil && len(res.Data.Items) > 0 {
			return res.Data.Items, res.Data.HasMore, nil
		}
		if err != nil {
			lastErr = err
		}
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("empty response from all station endpoints")
	}
	return nil, false, lastErr
}

// FetchAudiobookChapters queries the Station Master /api/v1/station/audiobooks/:bookId/chapters endpoint.
func FetchAudiobookChapters(ctx context.Context, bookID string) ([]AudiobookChapter, []AudiobookTone, error) {
	bookID = strings.TrimSpace(bookID)
	if bookID == "" {
		return nil, nil, fmt.Errorf("invalid book id")
	}

	var lastErr error
	for _, base := range getCandidateStationEndpoints() {
		reqURL := fmt.Sprintf("%s/api/v1/station/audiobooks/%s/chapters", base, url.PathEscape(bookID))
		req, err := http.NewRequestWithContext(ctx, "GET", reqURL, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "FlashMusic-Desktop/0.2.0")
		req.Header.Set("X-VCP-Client", "desktop")

		resp, err := audiobookHTTPClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}

		var res struct {
			Code int `json:"code"`
			Data struct {
				Ok       bool               `json:"ok"`
				Chapters []AudiobookChapter `json:"chapters"`
				Tones    []AudiobookTone    `json:"tones"`
			} `json:"data"`
		}
		err = json.NewDecoder(resp.Body).Decode(&res)
		_ = resp.Body.Close()

		if err == nil && len(res.Data.Chapters) > 0 {
			return res.Data.Chapters, res.Data.Tones, nil
		}
		if err != nil {
			lastErr = err
		}
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("no chapters found for book %s", bookID)
	}
	return nil, nil, lastErr
}

// FetchAudiobookPlayIntent requests playback stream, decryption keys and text content.
func FetchAudiobookPlayIntent(ctx context.Context, bookID, itemID string, toneID int) (*AudiobookPlayIntentResult, error) {
	bookID = strings.TrimSpace(bookID)
	itemID = strings.TrimSpace(itemID)
	if bookID == "" || itemID == "" {
		return nil, fmt.Errorf("invalid bookId or itemId")
	}

	bodyData, _ := json.Marshal(map[string]any{"toneId": toneID})
	var lastErr error

	for _, base := range getCandidateStationEndpoints() {
		reqURL := fmt.Sprintf("%s/api/v1/station/audiobooks/%s/chapters/%s/play-intent", base, url.PathEscape(bookID), url.PathEscape(itemID))
		req, err := http.NewRequestWithContext(ctx, "POST", reqURL, bytes.NewReader(bodyData))
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "FlashMusic-Desktop/0.2.0")
		req.Header.Set("X-VCP-Client", "desktop")

		resp, err := audiobookHTTPClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}

		var res struct {
			Code int                       `json:"code"`
			Data AudiobookPlayIntentResult `json:"data"`
		}
		err = json.NewDecoder(resp.Body).Decode(&res)
		_ = resp.Body.Close()

		if err == nil && res.Data.PlayURL != "" {
			// Extract paragraphs if not structured
			if len(res.Data.Paragraphs) == 0 && res.Data.Content != "" {
				for _, line := range strings.Split(res.Data.Content, "\n") {
					trimmed := strings.TrimSpace(line)
					if trimmed != "" {
						res.Data.Paragraphs = append(res.Data.Paragraphs, trimmed)
					}
				}
			}
			return &res.Data, nil
		}
		if err != nil {
			lastErr = err
		}
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("failed to resolve audio play-intent")
	}
	return nil, lastErr
}
