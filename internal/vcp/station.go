package vcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// ContentOrigin defines where a drama or video asset originated.
type ContentOrigin string

const (
	// OriginStation indicates the resource is physically stored on the Station Master's server/disk.
	// Plays directly via Station Master HTTP 206 partial content with 0 buffering.
	OriginStation ContentOrigin = "station"

	// OriginCloud indicates the resource was aggregated from FlashVCP Cloud via "一键采集".
	// Accelerated and distributed through DePIN L1 Edge Nodes.
	OriginCloud ContentOrigin = "cloud"

	// OriginCrawler indicates the resource was crawled by the Station Master from third-party sources.
	OriginCrawler ContentOrigin = "crawler"
)

// OriginLabel returns the user-facing display badge text.
func (o ContentOrigin) OriginLabel() string {
	switch o {
	case OriginStation:
		return "站长直出"
	case OriginCloud:
		return "云端采集"
	case OriginCrawler:
		return "全网聚合"
	default:
		return "站长直供"
	}
}

// OriginDescription returns a concise explanation of the delivery path.
func (o ContentOrigin) OriginDescription() string {
	switch o {
	case OriginStation:
		return "站长本地存储直接提供 · 0缓冲极速秒播"
	case OriginCloud:
		return "FlashVCP Cloud 官方云端聚合 · DePIN 边缘节点加速"
	case OriginCrawler:
		return "站长自定义程序采集 · 第三方多源聚合通道"
	default:
		return "站长自营内容"
	}
}

// StationStatus captures the health and metadata of the connected Station Master.
type StationStatus struct {
	Endpoint     string    `json:"endpoint"`
	Online       bool      `json:"online"`
	Name         string    `json:"name"`
	LatencyMs    int       `json:"latency_ms"`
	TotalDramas  int       `json:"total_dramas"`
	LocalDramas  int       `json:"local_dramas"`
	CloudDramas  int       `json:"cloud_dramas"`
	StorageDir   string    `json:"storage_dir"`
	LastSyncedAt time.Time `json:"last_synced_at"`
}

var (
	stationMu       sync.RWMutex
	currentEndpoint = "https://open.flashvcp.org"
	stationStatus   = &StationStatus{
		Endpoint:    currentEndpoint,
		Online:      true,
		Name:        "FlashMate 生态示范站长平台 (Hong Kong)",
		LatencyMs:   25,
		TotalDramas: 53,
		LocalDramas: 1,
		CloudDramas: 52,
		StorageDir:  `FlashVCP Cloud Storage`,
	}
	httpClient = &http.Client{
		Timeout: 5000 * time.Millisecond,
	}
)

// GetStationEndpoint returns the currently configured Station Master URL.
func GetStationEndpoint() string {
	stationMu.RLock()
	defer stationMu.RUnlock()
	return currentEndpoint
}

// SetStationEndpoint updates the Station Master URL and triggers a re-fetch.
func SetStationEndpoint(ep string) {
	ep = strings.TrimSpace(ep)
	if ep == "" {
		ep = "https://open.flashvcp.org"
	}
	ep = strings.TrimRight(ep, "/")

	stationMu.Lock()
	currentEndpoint = ep
	stationStatus.Endpoint = ep
	stationMu.Unlock()

	// Invalidate local in-memory drama cache to reload from the new station
	dramasMu.Lock()
	cachedDramas = nil
	dramasMu.Unlock()

	go PingStation(ep)
}

// GetStationStatus returns the cached station health status.
func GetStationStatus() *StationStatus {
	stationMu.RLock()
	defer stationMu.RUnlock()
	return stationStatus
}

// PingStation checks connectivity and queries the station master server.
func PingStation(ep string) (*StationStatus, error) {
	start := time.Now()
	resp, err := httpClient.Get(ep + "/health")
	latency := int(time.Since(start).Milliseconds())

	stationMu.Lock()
	defer stationMu.Unlock()

	if err != nil {
		stationStatus.Online = false
		stationStatus.LatencyMs = latency
		return stationStatus, err
	}
	defer resp.Body.Close()

	stationStatus.Online = resp.StatusCode == http.StatusOK
	stationStatus.LatencyMs = latency
	stationStatus.LastSyncedAt = time.Now()
	return stationStatus, nil
}

// StationDramasResponse models the JSON returned by FlashVCP Open /api/admin/dramas.
type StationDramasResponse struct {
	OK         bool         `json:"ok"`
	Total      int          `json:"total"`
	Items      []*DramaItem `json:"items"`
	StorageDir string       `json:"storageDir"`
	VideosDir  string       `json:"videosDir"`
}

// AudienceDramasResponse models the JSON returned by the Cloud Platform /api/v1/audience/dramas.
type AudienceDramasResponse struct {
	Code      int                  `json:"code"`
	Total     int                  `json:"total"`
	Items     []AudienceDramaItem  `json:"items"`
}

type AudienceDramaItem struct {
	SeriesID             string   `json:"series_id"`
	Title                string   `json:"title"`
	Category             string   `json:"category"`
	FormatType           string   `json:"format_type"`
	CoverURL             string   `json:"cover_url"`
	EpisodeCnt           int      `json:"episode_cnt"`
	AccessibleEpisodeCnt int      `json:"accessible_episode_cnt"`
	Intro                string   `json:"intro"`
	Tags                 []string `json:"tags"`
	HeatScore            int64    `json:"heat_score"`
}

// FetchDramasFromStation queries the Station Master API and merges cloud audience catalog.
func FetchDramasFromStation(ep string) ([]*DramaItem, error) {
	url := fmt.Sprintf("%s/api/admin/dramas", strings.TrimRight(ep, "/"))
	var items []*DramaItem
	seenIDs := make(map[int64]bool)

	// 1. 从当前站长开放端拉取推荐/签约剧目
	resp, err := httpClient.Get(url)
	if err == nil && resp.StatusCode == http.StatusOK {
		var res StationDramasResponse
		if err := json.NewDecoder(resp.Body).Decode(&res); err == nil {
			for _, it := range res.Items {
				if it != nil && it.ID > 0 && !seenIDs[it.ID] {
					seenIDs[it.ID] = true
					items = append(items, it)
				}
			}
			stationMu.Lock()
			stationStatus.Online = true
			stationStatus.TotalDramas = res.Total
			stationStatus.StorageDir = res.StorageDir
			stationMu.Unlock()
		}
		_ = resp.Body.Close()
	}

	// 2. 向云端媒体源站 (/api/v1/audience/dramas) 增量拉取全量红果短剧目录 (前 200 热门剧)
	cloudHost := resolveMediaHost()
	audienceURL := fmt.Sprintf("%s/api/v1/audience/dramas?limit=200", cloudHost)
	aResp, aErr := httpClient.Get(audienceURL)
	if aErr == nil && aResp.StatusCode == http.StatusOK {
		var aRes AudienceDramasResponse
		if err := json.NewDecoder(aResp.Body).Decode(&aRes); err == nil {
			for _, ai := range aRes.Items {
				id, parseErr := strconv.ParseInt(ai.SeriesID, 10, 64)
				if parseErr != nil || id <= 0 {
					continue
				}
				if seenIDs[id] {
					continue
				}
				seenIDs[id] = true
				cleanTitle := strings.Trim(ai.Title, "[]")
				cat := ai.Category
				if cat == "" {
					cat = "红果精选🔥"
				}
				items = append(items, &DramaItem{
					ID:            id,
					Title:         cleanTitle,
					Category:      cat,
					Tags:          ai.Tags,
					PlayCount:     ai.HeatScore,
					EpisodeCount:  ai.EpisodeCnt,
					CoverURL:      ai.CoverURL,
					Description:   ai.Intro,
					Origin:        OriginCloud,
					StreamMode:    "云端平台 L1/L2 门控直出",
				})
			}
			if aRes.Total > 0 {
				stationMu.Lock()
				stationStatus.CloudDramas = aRes.Total
				stationMu.Unlock()
			}
		}
		_ = aResp.Body.Close()
	}

	if len(items) == 0 && err != nil {
		return nil, err
	}

	return items, nil
}

// AudiencePageResult models paginated short dramas from the Cloud Platform Audience API.
type AudiencePageResult struct {
	Total      int          `json:"total"`
	Page       int          `json:"page"`
	PageSize   int          `json:"page_size"`
	TotalPages int          `json:"total_pages"`
	Items      []*DramaItem `json:"items"`
}

// FetchAudienceDramas queries the cloud catalog with pagination, filters, and full-text search.
func FetchAudienceDramas(dramaType, ranking, category, search string, page, pageSize int) (*AudiencePageResult, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 30
	}
	cloudHost := resolveMediaHost()
	reqURL := fmt.Sprintf("%s/api/v1/audience/dramas?page=%d&page_size=%d&type=%s&ranking=%s&category=%s&search=%s",
		cloudHost, page, pageSize, url.QueryEscape(dramaType), url.QueryEscape(ranking), url.QueryEscape(category), url.QueryEscape(search))

	resp, err := httpClient.Get(reqURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("audience api returned status %d", resp.StatusCode)
	}

	var rawRes struct {
		Code       int                 `json:"code"`
		Message    string              `json:"message"`
		Total      int                 `json:"total"`
		Page       int                 `json:"page"`
		PageSize   int                 `json:"page_size"`
		TotalPages int                 `json:"total_pages"`
		Items      []AudienceDramaItem `json:"items"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&rawRes); err != nil {
		return nil, err
	}

	result := &AudiencePageResult{
		Total:      rawRes.Total,
		Page:       rawRes.Page,
		PageSize:   rawRes.PageSize,
		TotalPages: rawRes.TotalPages,
		Items:      make([]*DramaItem, 0, len(rawRes.Items)),
	}

	dramasMu.Lock()
	for _, ai := range rawRes.Items {
		id, err := strconv.ParseInt(ai.SeriesID, 10, 64)
		if err != nil || id <= 0 {
			continue
		}
		cleanTitle := strings.Trim(ai.Title, "[]")
		cat := ai.Category
		if cat == "" {
			cat = "红果精选🔥"
		}
		item := &DramaItem{
			ID:           id,
			Title:        cleanTitle,
			Category:     cat,
			Tags:         ai.Tags,
			PlayCount:    ai.HeatScore,
			EpisodeCount: ai.EpisodeCnt,
			CoverURL:     ai.CoverURL,
			Description:  ai.Intro,
			Origin:       OriginCloud,
			StreamMode:   "云端平台 L1/L2 门控直出",
		}
		result.Items = append(result.Items, item)

		// 存入全局在存映射，保证后续播放/选集能够快速命中
		found := false
		for i, cd := range cachedDramas {
			if cd != nil && cd.ID == id {
				cachedDramas[i] = item
				found = true
				break
			}
		}
		if !found {
			cachedDramas = append(cachedDramas, item)
		}
	}
	dramasMu.Unlock()

	// 同步更新全局 stationStatus.CloudDramas
	if rawRes.Total > 0 {
		stationMu.Lock()
		stationStatus.CloudDramas = rawRes.Total
		stationMu.Unlock()
	}

	return result, nil
}

// GetCloudTotalDramaCount returns the actual global total drama catalog count (e.g. 23546).
func GetCloudTotalDramaCount() int {
	stationMu.RLock()
	defer stationMu.RUnlock()
	if stationStatus.CloudDramas > 0 {
		return stationStatus.CloudDramas
	}
	return 23546
}

func extractEpisodeNumber(name string) int {
	idx := strings.Index(name, "第")
	if idx != -1 {
		rest := name[idx+len("第"):]
		if endIdx := strings.Index(rest, "集"); endIdx != -1 {
			var n int
			if _, err := fmt.Sscanf(rest[:endIdx], "%d", &n); err == nil {
				return n
			}
		}
	}
	return 0
}

var knownHongguoDramas = map[string]int64{
	"一身腱子肉，乱世做谋臣":         7696066629439867966,
	"亲家母带全家来我家过年":         7695360003212856344,
	"分家没我份，破院枯井全是金条":      7698311709634595864,
	"十八岁太奶奶驾到，重整家族荣耀第五部":  7701935931787316286,
	"反向拿捏：和闺蜜穿七零带着婆婆一起离":  7692043430955863102,
	"和离后我带女儿横扫魔域":         7698294694886788121,
	"备用联系人（完）":            7697612795184958489,
	"夕阳红顶流，大爷大妈助我乐坛封神第二季": 7701272618531310617,
	"持械入宋：第一季":            7671966197985856536,
	"持械入宋：第十季":            7697209269287914521,
	"村花错嫁，竟是弟弟替哥哥相亲":      7697983901360196633,
	"满院亲戚全是上古大妖第六季":       7701567939715025944,
	"灵葫仙缘：葫中藏尽世间粮":        7697574151787121726,
	"真千金她真没有背景通天":         7698313218652916798,
	"纨绔下乡-顽郎亦不负流年第三季":     7699123435422632985,
	"聚宝仙盆之杂灵根才是真BOSS第十五季": 7701226234214108185,
	"边军破刀：一路砍到裂土封王第二季":    7700138431145315390,
	"退役归来，这个保镖不好惹":        7697622096326708286,
}

// GetLocalDownloadedDramasMap scans the videos folder to find which dramas have local MP4 files.
func GetLocalDownloadedDramasMap() map[int64][]string {
	result := make(map[int64][]string)
	candidateDirs := []string{
		`J:\FlashMedia\dramas\videos\hongguo`,
		`J:\FlashMedia\dramas\videos`,
		`I:\FlashMedia\dramas\videos\hongguo`,
		`I:\FlashMedia\dramas\videos`,
		`D:\FlashMedia\dramas\videos\hongguo`,
		`D:\FlashMedia\dramas\videos`,
	}

	for _, dir := range candidateDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			var id int64
			if _, err := fmt.Sscanf(name, "[%d]", &id); err == nil && id > 0 {
				// matched by [id]
			} else {
				cleanName := strings.Trim(name, "[]")
				if idFromMap, ok := knownHongguoDramas[cleanName]; ok {
					id = idFromMap
				} else {
					for k, v := range knownHongguoDramas {
						if strings.Contains(cleanName, k) || strings.Contains(k, cleanName) {
							id = v
							break
						}
					}
				}
			}

			if id > 0 && len(result[id]) == 0 {
				subDir := filepath.Join(dir, name)
				files, err := os.ReadDir(subDir)
				if err == nil {
					var mp4s []string
					for _, f := range files {
						if strings.HasSuffix(strings.ToLower(f.Name()), ".mp4") && !strings.Contains(f.Name(), ".part") {
							mp4s = append(mp4s, f.Name())
						}
					}
					sort.Slice(mp4s, func(i, j int) bool {
						ni := extractEpisodeNumber(mp4s[i])
						nj := extractEpisodeNumber(mp4s[j])
						if ni != nj {
							return ni < nj
						}
						return mp4s[i] < mp4s[j]
					})
					if len(mp4s) > 0 {
						result[id] = mp4s
					}
				}
			}
		}
	}
	return result
}

// GetShortVideoPlayURL resolves the stream URL for a short video from Station Master.
func GetShortVideoPlayURL(v *ShortVideoItem) string {
	if v == nil {
		return ""
	}
	ep := GetStationEndpoint()
	if ep == "" {
		ep = "https://open.flashvcp.org"
	}
	ep = strings.TrimRight(ep, "/")

	if v.HlsURL != "" {
		if strings.HasPrefix(v.HlsURL, "http://") || strings.HasPrefix(v.HlsURL, "https://") {
			return v.HlsURL
		}
		return ep + "/" + strings.TrimLeft(v.HlsURL, "/")
	}

	if v.ID != "" {
		return fmt.Sprintf("%s/media/%s/index.m3u8", ep, v.ID)
	}
	return ""
}

// GetShortVideoEmbedURL returns the clean embedded player URL for WebView2 playback.
func GetShortVideoEmbedURL(v *ShortVideoItem) string {
	return GetShortVideoEmbedURLWithNext(v, nil)
}

// GetShortVideoEmbedURLWithNext returns the embedded player URL with next video prefetch.
func GetShortVideoEmbedURLWithNext(v *ShortVideoItem, next *ShortVideoItem) string {
	if v == nil {
		return ""
	}
	playURL := GetShortVideoPlayURL(v)
	if playURL == "" {
		return ""
	}
	ep := GetStationEndpoint()
	if ep == "" {
		ep = "https://open.flashvcp.org"
	}
	ep = strings.TrimRight(ep, "/")

	nextSrc := ""
	if next != nil {
		nextSrc = GetShortVideoPlayURL(next)
	}

	embedURL := fmt.Sprintf("%s/player/embed?src=%s&title=%s&type=hls&autoplay=1",
		ep, url.QueryEscape(playURL), url.QueryEscape(v.Title))
	if nextSrc != "" {
		embedURL += fmt.Sprintf("&next_src=%s", url.QueryEscape(nextSrc))
	}
	return embedURL
}

// --- Task 4: Station Drama Source Adapter Contract ---

type StationCatalogDramaItem struct {
	CloudDramaID    string   `json:"cloudDramaId"`
	Title           string   `json:"title"`
	Description     string   `json:"description"`
	CoverURL        string   `json:"coverUrl"`
	Category        string   `json:"category"`
	Tags            []string `json:"tags"`
	TotalEpisodes   int      `json:"totalEpisodes"`
	FreeEpisodes    int      `json:"freeEpisodes"`
	PricePerEpisode float64  `json:"pricePerEpisode"`
	Origin          string   `json:"origin"`
	Status          string   `json:"status"`
	Availability    string   `json:"availability"`
	PlaybackEnabled bool     `json:"playbackEnabled"`
}

type StationCatalogEpisodesResponse struct {
	CloudDramaID string                      `json:"cloudDramaId"`
	OperatorID   string                      `json:"operatorId"`
	Episodes     []StationCatalogEpisodeItem `json:"episodes"`
}

type StationCatalogEpisodeItem struct {
	EpisodeID       string `json:"episodeId"`
	EpisodeNumber   int    `json:"episodeNumber"`
	Title           string `json:"title"`
	DurationSeconds int    `json:"durationSeconds"`
	PriceCoins      int    `json:"priceCoins"`
	IsFree          bool   `json:"isFree"`
	State           string `json:"state"`
}

type StationPlayIntentResult struct {
	OperatorID         string `json:"operatorId"`
	IntentID           string `json:"intentId"`
	CloudDramaID       string `json:"cloudDramaId"`
	EpisodeID          string `json:"episodeId"`
	EpisodeNumber      int    `json:"episodeNumber"`
	State              string `json:"state"`
	SelectedCodec      string `json:"selectedCodec"`
	IsAuthorized       bool   `json:"isAuthorized"`
	PlaybackTicket     string `json:"playbackTicket,omitempty"`
	PlaybackGatewayURL string `json:"playbackGatewayUrl,omitempty"`
}

// FetchStationCatalogDramas queries the Station Master /api/v1/station/dramas endpoint.
const stationResponseLimit = 512 * 1024
const stationRequestTimeout = 5 * time.Second

// ErrStationContractUnavailable means no trusted playback contract has been integrated.
// In particular, a successful ready response is NOT proof that a gateway is trusted.
var ErrStationContractUnavailable = errors.New("station playback contract unavailable")

// StationAdapterOptions separates the configured endpoint from the caller's trusted
// origin. Trust must come from application configuration, never a response/redirect.
// The legacy entrypoints trust only https://open.flashvcp.org.
type StationAdapterOptions struct {
	BaseURL       string
	TrustedOrigin string
	HTTPClient    *http.Client
	Timeout       time.Duration
	// AllowInsecureLocalhostForTests requires an explicitly injected client and
	// a matching trusted loopback origin. It is never enabled by legacy callers.
	AllowInsecureLocalhostForTests bool
}

type StationAdapter struct {
	baseURL string
	client  http.Client
	timeout time.Duration
}

func stationError(reason string) error { return errors.New("station request rejected: " + reason) }

func stationOrigin(value string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(value))
	if err != nil || u == nil || u.Opaque != "" || u.Host == "" || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || strings.HasSuffix(u.Host, ":") {
		return nil, stationError("invalid origin")
	}
	u.Path = ""
	return u, nil
}

// NewStationAdapter validates trust before a credential-bearing request can be made.
func NewStationAdapter(options StationAdapterOptions) (*StationAdapter, error) {
	base, err := stationOrigin(options.BaseURL)
	if err != nil {
		return nil, err
	}
	trusted, err := stationOrigin(options.TrustedOrigin)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(base.Scheme, trusted.Scheme) || !strings.EqualFold(base.Host, trusted.Host) {
		return nil, stationError("untrusted origin")
	}
	if base.Scheme != "https" {
		ip := net.ParseIP(base.Hostname())
		loopback := base.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())
		if base.Scheme != "http" || !options.AllowInsecureLocalhostForTests || options.HTTPClient == nil || !loopback {
			return nil, stationError("HTTPS required")
		}
	}
	client := http.Client{}
	if options.HTTPClient != nil {
		client = *options.HTTPClient
	}
	timeout := options.Timeout
	if timeout <= 0 || timeout > stationRequestTimeout {
		timeout = stationRequestTimeout
	}
	if client.Timeout > 0 && client.Timeout < timeout {
		timeout = client.Timeout
	}
	client.Timeout = timeout
	// Always override even an injected client's redirect policy without mutating it.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &StationAdapter{baseURL: base.String(), client: client, timeout: timeout}, nil
}

func legacyStationAdapter() (*StationAdapter, error) {
	stationMu.RLock()
	base, client := currentEndpoint, httpClient
	stationMu.RUnlock()
	return NewStationAdapter(StationAdapterOptions{BaseURL: base, TrustedOrigin: "https://open.flashvcp.org", HTTPClient: client})
}

func normalizeStationField(value string, limit int) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > limit {
		return "", stationError("invalid request field")
	}
	for _, c := range value {
		if c <= 32 || c >= 127 {
			return "", stationError("invalid request field")
		}
	}
	return value, nil
}

func stationIdentity(value string) bool {
	normalized, err := normalizeStationField(value, 128)
	return err == nil && normalized == value && value != "." && value != ".." && !strings.ContainsAny(value, "/\\%?#")
}

func normalizeStationIdentity(value string) (string, error) {
	value = strings.TrimSpace(value)
	if !stationIdentity(value) {
		return "", stationError("invalid identity")
	}
	return value, nil
}

// stationJSONFields derives exact wire names from DTO tags, never encoding/json's
// case-insensitive field aliases. These DTOs use explicit tags, not embedded fields.
func stationJSONFields(target reflect.Type) map[string]reflect.Type {
	for target != nil && target.Kind() == reflect.Pointer {
		target = target.Elem()
	}
	if target == nil || target.Kind() != reflect.Struct {
		return nil
	}
	fields := make(map[string]reflect.Type)
	for i := 0; i < target.NumField(); i++ {
		field := target.Field(i)
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		if field.IsExported() && name != "" && name != "-" {
			fields[name] = field.Type
		}
	}
	return fields
}

// stationJSONFold uses the smallest rune in each Unicode SimpleFold cycle so
// generic duplicate checks have the same alias classes as encoding/json.
func stationJSONFold(key string) string {
	var folded strings.Builder
	for _, r := range key {
		minimum := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			if next < minimum {
				minimum = next
			}
		}
		folded.WriteRune(minimum)
	}
	return folded.String()
}

// stationJSONValue checks every object before DTO decoding can overwrite a key.
// Keys are unescaped by Token and must exactly match canonical tags when typed.
// Each object owns its set; RawMessage envelope data is traversed generically,
// then checked against the concrete DTO when strictStationJSON decodes data.
func stationJSONValue(dec *json.Decoder, target reflect.Type) error {
	token, err := dec.Token()
	if err != nil {
		return stationError("malformed response")
	}
	delim, container := token.(json.Delim)
	if !container {
		return nil
	}
	switch delim {
	case '{':
		fields := stationJSONFields(target)
		seen := make(map[string]bool)
		for dec.More() {
			token, err := dec.Token()
			if err != nil {
				return stationError("malformed response")
			}
			key, ok := token.(string)
			if !ok {
				return stationError("malformed response")
			}
			field, canonical := fields[key]
			if fields != nil && !canonical {
				return stationError("noncanonical JSON field")
			}
			folded := stationJSONFold(key)
			if seen[folded] {
				return stationError("duplicate JSON key")
			}
			seen[folded] = true
			if err := stationJSONValue(dec, field); err != nil {
				return err
			}
		}
	case '[':
		for target != nil && target.Kind() == reflect.Pointer {
			target = target.Elem()
		}
		var element reflect.Type
		if target != nil && (target.Kind() == reflect.Slice || target.Kind() == reflect.Array) && target != reflect.TypeOf(json.RawMessage{}) {
			element = target.Elem()
		}
		for dec.More() {
			if err := stationJSONValue(dec, element); err != nil {
				return err
			}
		}
	default:
		return stationError("malformed response")
	}
	closing, err := dec.Token()
	if err != nil || (delim == '{' && closing != json.Delim('}')) || (delim == '[' && closing != json.Delim(']')) {
		return stationError("malformed response")
	}
	return nil
}

func strictStationJSON(data []byte, target any) error {
	tokens := json.NewDecoder(bytes.NewReader(data))
	tokens.UseNumber()
	if err := stationJSONValue(tokens, reflect.TypeOf(target)); err != nil {
		return err
	}
	if _, err := tokens.Token(); err != io.EOF {
		return stationError("trailing response data")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return stationError("malformed response")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return stationError("trailing response data")
	}
	return nil
}

// request keeps its deadline alive through body decoding and never includes remote
// bodies, URLs, supplied identities or credentials in errors. No retries/fallback.
func (a *StationAdapter) request(ctx context.Context, method, path string, query url.Values, payload []byte, operator, token, key string, target any) error {
	if ctx == nil {
		return stationError("missing context")
	}
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, a.baseURL+path+"?"+query.Encode(), bytes.NewReader(payload))
	if err != nil {
		return stationError("invalid request")
	}
	req.Header.Set("X-VCP-Operator-ID", operator)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return stationError("transport failure")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("station request rejected: HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, stationResponseLimit+1))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || len(data) > stationResponseLimit {
		return stationError("invalid response body")
	}
	var envelope struct {
		Code    *int            `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := strictStationJSON(data, &envelope); err != nil {
		return err
	}
	if envelope.Code == nil || *envelope.Code != 0 || len(envelope.Data) == 0 || bytes.Equal(bytes.TrimSpace(envelope.Data), []byte("null")) {
		return stationError("invalid response envelope")
	}
	return strictStationJSON(envelope.Data, target)
}

func FetchStationCatalogDramas(operatorID string, page, pageSize int, category string) ([]StationCatalogDramaItem, int64, error) {
	a, err := legacyStationAdapter()
	if err != nil {
		return nil, 0, err
	}
	return a.FetchStationCatalogDramas(context.Background(), operatorID, page, pageSize, category)
}

// FetchStationCatalogDramas returns metadata only, never playback capability.
func (a *StationAdapter) FetchStationCatalogDramas(ctx context.Context, operatorID string, page, pageSize int, category string) ([]StationCatalogDramaItem, int64, error) {
	return a.FetchStationCatalogQuery(ctx, operatorID, StationCatalogQuery{Page: page, PageSize: pageSize, Category: category})
}

func (a *StationAdapter) FetchStationCatalogQuery(ctx context.Context, operatorID string, filter StationCatalogQuery) ([]StationCatalogDramaItem, int64, error) {
	operator, err := normalizeStationIdentity(operatorID)
	if err != nil {
		return nil, 0, err
	}
	if err := filter.validate(); err != nil {
		return nil, 0, err
	}
	page, pageSize := filter.Page, filter.PageSize
	query := url.Values{"operatorId": {operator}, "page": {fmt.Sprint(page)}, "pageSize": {fmt.Sprint(pageSize)}, "sort": {filter.Sort}}
	for key, value := range map[string]string{"category": filter.Category, "tag": filter.Tag, "search": filter.Search} {
		if value != "" {
			query.Set(key, value)
		}
	}
	var data struct {
		List     []StationCatalogDramaItem `json:"list"`
		Total    *int64                    `json:"total"`
		Page     int                       `json:"page"`
		PageSize int                       `json:"pageSize"`
	}
	if err := a.request(ctx, http.MethodGet, "/api/v1/station/dramas", query, nil, operator, "", "", &data); err != nil {
		return nil, 0, err
	}
	if data.List == nil || data.Total == nil || *data.Total < 0 || data.Page != page || data.PageSize != pageSize || len(data.List) > pageSize {
		return nil, 0, stationError("invalid catalog pagination")
	}
	offset := int64(page-1) * int64(pageSize)
	remaining := *data.Total - offset
	if remaining < 0 {
		remaining = 0
	}
	if remaining > int64(pageSize) {
		remaining = int64(pageSize)
	}
	if int64(len(data.List)) != remaining {
		return nil, 0, stationError("inconsistent catalog total")
	}
	seen := make(map[string]bool)
	for _, item := range data.List {
		if !stationIdentity(item.CloudDramaID) || seen[item.CloudDramaID] || item.TotalEpisodes < 0 || item.FreeEpisodes < 0 || item.FreeEpisodes > item.TotalEpisodes || item.PricePerEpisode < 0 || item.PlaybackEnabled || item.Availability != "metadata_only" || item.Origin != "cloud_catalog" {
			return nil, 0, stationError("invalid catalog metadata")
		}
		seen[item.CloudDramaID] = true
	}
	return data.List, *data.Total, nil
}

// FetchStationDramaEpisodes queries the Station Master /api/v1/station/dramas/:cloudDramaID/episodes endpoint.
func FetchStationDramaEpisodes(operatorID, cloudDramaID string) ([]StationCatalogEpisodeItem, error) {
	a, err := legacyStationAdapter()
	if err != nil {
		return nil, err
	}
	return a.FetchStationDramaEpisodes(context.Background(), operatorID, cloudDramaID)
}

// FetchStationDramaEpisodes checks both tenant and drama before exposing metadata.
func (a *StationAdapter) FetchStationDramaEpisodes(ctx context.Context, operatorID, cloudDramaID string) ([]StationCatalogEpisodeItem, error) {
	operator, err := normalizeStationIdentity(operatorID)
	if err != nil {
		return nil, err
	}
	drama, err := normalizeStationIdentity(cloudDramaID)
	if err != nil {
		return nil, err
	}
	var data StationCatalogEpisodesResponse
	if err := a.request(ctx, http.MethodGet, "/api/v1/station/dramas/"+url.PathEscape(drama)+"/episodes", url.Values{"operatorId": {operator}}, nil, operator, "", "", &data); err != nil {
		return nil, err
	}
	if data.OperatorID != operator || data.CloudDramaID != drama || data.Episodes == nil {
		return nil, stationError("episode identity mismatch")
	}
	ids, numbers := make(map[string]bool), make(map[int]bool)
	for _, item := range data.Episodes {
		if !stationIdentity(item.EpisodeID) || item.EpisodeNumber <= 0 || ids[item.EpisodeID] || numbers[item.EpisodeNumber] || item.DurationSeconds < 0 || item.PriceCoins < 0 || item.State != "metadata_only" {
			return nil, stationError("invalid episode metadata")
		}
		ids[item.EpisodeID], numbers[item.EpisodeNumber] = true, true
	}
	return data.Episodes, nil
}

// RequestStationPlayIntent requires caller-supplied auth and a stable per-action
// idempotency key. It cannot return ready playback until a trusted contract exists.
func RequestStationPlayIntent(operatorID, authToken, cloudDramaID, episodeID string, supportsHevc bool, idempotencyKey string) (*StationPlayIntentResult, error) {
	a, err := legacyStationAdapter()
	if err != nil {
		return nil, err
	}
	return a.RequestStationPlayIntent(context.Background(), operatorID, authToken, cloudDramaID, episodeID, supportsHevc, idempotencyKey)
}

func (a *StationAdapter) RequestStationPlayIntent(ctx context.Context, operatorID, authToken, cloudDramaID, episodeID string, supportsHevc bool, idempotencyKey string) (*StationPlayIntentResult, error) {
	operator, err := normalizeStationIdentity(operatorID)
	if err != nil {
		return nil, err
	}
	drama, err := normalizeStationIdentity(cloudDramaID)
	if err != nil {
		return nil, err
	}
	episode, err := normalizeStationIdentity(episodeID)
	if err != nil {
		return nil, err
	}
	token, err := normalizeStationField(authToken, 4096)
	if err != nil {
		return nil, err
	}
	key, err := normalizeStationField(idempotencyKey, 256)
	if err != nil {
		return nil, err
	}
	preferredCodec := "h264"
	if supportsHevc {
		preferredCodec = "hevc"
	}
	payload, _ := json.Marshal(map[string]any{"clientDevice": map[string]any{"platform": "windows_desktop", "supportsHevc": supportsHevc, "preferredCodec": preferredCodec}})
	var data StationPlayIntentResult
	path := "/api/v1/station/dramas/" + url.PathEscape(drama) + "/episodes/" + url.PathEscape(episode) + "/play-intent"
	if err := a.request(ctx, http.MethodPost, path, url.Values{"operatorId": {operator}}, payload, operator, token, key, &data); err != nil {
		return nil, err
	}
	if data.OperatorID != operator || data.CloudDramaID != drama || data.EpisodeID != episode || !stationIdentity(data.IntentID) || data.EpisodeNumber <= 0 {
		return nil, stationError("intent identity mismatch")
	}
	if data.SelectedCodec != "h264" && data.SelectedCodec != "hevc" {
		return nil, stationError("unsupported codec")
	}
	if data.SelectedCodec == "hevc" && !supportsHevc {
		return nil, stationError("unsupported client codec")
	}
	// No fake version/gate/ticket can override this until official providers and
	// their gateway authentication/HLS contract are integrated and verified.
	if data.State == "ready" {
		return nil, ErrStationContractUnavailable
	}
	if data.State != "preparing" {
		return nil, stationError("unsupported intent state")
	}
	if !data.IsAuthorized || data.PlaybackTicket != "" || data.PlaybackGatewayURL != "" {
		return nil, stationError("unsafe nonready intent")
	}
	return &data, nil
}
