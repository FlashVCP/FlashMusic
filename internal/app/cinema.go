package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"netease-music-mygo/internal/vcp"
)

const cinemaPageSize = 60

type cinemaResume struct {
	Episode   int       `json:"episode"`
	Seconds   float64   `json:"seconds"`
	VodID     string    `json:"vodId,omitempty"`
	Title     string    `json:"title,omitempty"`
	Cover     string    `json:"cover,omitempty"`
	Category  string    `json:"category,omitempty"`
	Year         string    `json:"year,omitempty"`
	Remarks      string    `json:"remarks,omitempty"`
	SkipIntroSec int       `json:"skipIntroSec,omitempty"`
	SkipOutroSec int       `json:"skipOutroSec,omitempty"`
	WatchedAt    time.Time `json:"watchedAt,omitempty"`
}

type cinemaState struct {
	endpoint, category, query string
	rankBoard                 string
	subTag                    string
	list                      []vcp.VodItem
	rawPool                   []vcp.VodItem
	liveChannels              []vcp.LiveChannelItem
	filteredLive              []vcp.LiveChannelItem
	selectedLive              *vcp.LiveChannelItem
	page, total               int
	catalogBusy               bool
	catalogErrorPage          int
	cancelCatalog             context.CancelFunc

	selected     *vcp.VodItem
	detail       *vcp.VodItem
	cancelDetail context.CancelFunc
	detailBusy   bool
	web          *mygo.WebView
	fullscreen   bool
	snapshotting bool
	token        string
	playback     cinemaPlaybackBinding
	episode      int
	line         int
	position     float64
	failed       map[int]bool
	latencies    map[int]int
	lineLocked   bool
	slowPrompt   bool
	outroSkipped bool
	status       string

	progressPath    string
	records         map[string]cinemaResume
	dirty           bool
	lastSave        time.Time
	onProgressSaved func()
}

func cinemaScope(endpoint string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(endpoint)))
}

func loadCinemaJSON(path string, dest any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewDecoder(io.LimitReader(f, 8<<20)).Decode(dest)
}

func saveCinemaJSON(path string, src any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "cinema-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	writeErr := json.NewEncoder(tmp).Encode(src)
	closeErr := tmp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}

func (a *app) ensureCinema() {
	s := &a.cinema
	if s.onProgressSaved == nil {
		s.onProgressSaved = a.scheduleCloudAutoSync
	}
	endpoint := vcp.GetStationEndpoint()
	if s.endpoint == endpoint {
		return
	}
	a.leaveCinema()
	s.endpoint, s.category, s.query = endpoint, "全部", ""
	s.list, s.page, s.total = nil, 0, 0
	if s.records == nil {
		s.records = make(map[string]cinemaResume)
		if path, err := settingsPath(); err == nil {
			s.progressPath = filepath.Join(filepath.Dir(path), "cinema-progress.json")
			var records map[string]cinemaResume
			if loadCinemaJSON(s.progressPath, &records) == nil && records != nil {
				s.records = records
			}
		}
	}
	a.loadCinema(1, false)
}

func (a *app) loadCinema(page int, debounce bool) {
	s := &a.cinema
	if s.cancelCatalog != nil {
		s.cancelCatalog()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancelCatalog = cancel
	s.catalogBusy, s.catalogErrorPage = true, 0
	endpoint, category, query := s.endpoint, s.category, strings.TrimSpace(s.query)
	cachePath := ""
	reqCategory := category
	if query != "" {
		reqCategory = ""
	}
	if page == 1 && query == "" {
		if dir, err := mygo.App.Path(mygo.PathCache); err == nil && dir != "" {
			cachePath = filepath.Join(dir, "cinema", cinemaScope(endpoint), cinemaScope(category)+".json")
			var cached vcp.VodPage
			if loadCinemaJSON(cachePath, &cached) == nil && len(cached.List) > 0 {
				cachedList := uniqueCinemaItems(cached.List)
				s.rawPool = cachedList
				s.list = cachedList
				s.page = 1
				s.total = cached.Total
				s.applyFilterAndSort()
				// 已有本地缓存快速秒开，本次请求标记为后台静默刷新
			}
		}
	}
	win := a.win
	if win == nil {
		cancel()
		s.catalogBusy = false
		return
	}
	go func() {
		if debounce {
			timer := time.NewTimer(280 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
		}
		if category == "电视直播" && query == "" {
			channels, err := vcp.FetchVodLive(ctx, endpoint)
			win.Update(func() {
				if ctx.Err() != nil || a.route.page != pageCinema || endpoint != vcp.GetStationEndpoint() {
					return
				}
				s.catalogBusy = false
				if err != nil {
					s.catalogErrorPage = 1
				} else {
					s.liveChannels = channels
					s.applyFilterAndSort()
				}
				a.redraw()
			})
			return
		}
		result, err := vcp.FetchVodPage(ctx, endpoint, reqCategory, query, page, cinemaPageSize)
		win.Update(func() {
			if ctx.Err() != nil || a.route.page != pageCinema || endpoint != vcp.GetStationEndpoint() {
				return
			}
			s.catalogBusy = false
			if err != nil {
				// Stale-While-Revalidate 铁律：如果内存中或本地缓存中已有数据，网络失败时不打断用户，仅在后台静默保留已有片单
				if len(s.list) == 0 && len(s.rawPool) == 0 {
					s.catalogErrorPage = page
				} else {
					log.Printf("FlashMusic: cinema fetch failed in background, keeping stale cache (err: %v)", err)
				}
			} else {
				s.catalogErrorPage = 0
				result.List = uniqueCinemaItems(result.List)
				if page == 1 {
					s.rawPool = result.List
					s.list = result.List
				} else {
					s.rawPool = uniqueCinemaItems(append(s.rawPool, result.List...))
					s.list = s.rawPool
				}
				s.page, s.total = page, result.Total
				if len(result.List) == 0 && page > 1 {
					s.total = len(s.rawPool)
				}
				s.applyFilterAndSort()
				if cachePath != "" {
					if err := saveCinemaJSON(cachePath, result); err != nil {
						log.Printf("FlashMusic: save cinema catalog: %v", err)
					}
				}
			}
			a.redraw()
		})
	}()
}

type RankBoardOption struct {
	ID    string
	Label string
}

func rankBoardsForCategory(category string) []RankBoardOption {
	switch category {
	case "电影":
		return []RankBoardOption{
			{ID: "hot", Label: "🔥 热播飙升榜"},
			{ID: "top_rated", Label: "🏆 影史TOP高分榜"},
			{ID: "chinese", Label: "🇨🇳 华语口碑榜"},
			{ID: "mind_bending", Label: "🧠 烧脑悬疑榜"},
			{ID: "speed_4k", Label: "💎 4K极速专线榜"},
		}
	case "电视剧":
		return []RankBoardOption{
			{ID: "hot", Label: "🔥 全网热播榜"},
			{ID: "top_rated", Label: "👑 9.0+口碑神剧榜"},
			{ID: "chinese", Label: "🐼 国产必看榜"},
			{ID: "overseas", Label: "🌏 美韩日剧王榜"},
			{ID: "speed_4k", Label: "💎 4K极速专线榜"},
		}
	case "动漫":
		return []RankBoardOption{
			{ID: "hot", Label: "🔥 热门番剧榜"},
			{ID: "top_rated", Label: "🏆 殿堂封神榜"},
			{ID: "chinese", Label: "🐉 国漫崛起榜"},
			{ID: "anime_movie", Label: "🎞️ 大师剧场版榜"},
		}
	case "纪录片":
		return []RankBoardOption{
			{ID: "top_rated", Label: "🏆 9.5+殿堂神作榜"},
			{ID: "hot", Label: "🔥 热门探索榜"},
			{ID: "speed_4k", Label: "💎 4K蓝光原画榜"},
		}
	default:
		return nil
	}
}

func subTagsForCategory(category string) []string {
	switch category {
	case "电影":
		return []string{"全部", "剧情", "动作", "科幻", "喜剧", "爱情", "悬疑", "惊悚", "犯罪", "奇幻", "冒险", "战争", "家庭"}
	case "电视剧":
		return []string{"全部", "国产剧", "欧美剧", "韩剧", "日剧", "剧情", "动作冒险", "科幻", "悬疑", "喜剧", "犯罪"}
	case "动漫":
		return []string{"全部", "日本动漫", "国产动漫", "欧美动漫", "动画电影", "动作冒险", "奇幻", "喜剧"}
	case "纪录片":
		return []string{"全部", "历史", "自然", "科技", "社会", "犯罪"}
	case "电视直播":
		return []string{"全部", "央视频道", "省级卫视", "4K超清", "港澳台", "国际新闻", "纪录片", "地方频道"}
	default:
		return nil
	}
}

func (s *cinemaState) applyFilterAndSort() {
	if s.category == "电视直播" {
		query := strings.ToLower(strings.TrimSpace(s.query))
		sub := s.subTag
		var filtered []vcp.LiveChannelItem
		for _, ch := range s.liveChannels {
			matchSub := sub == "" || sub == "全部" || strings.Contains(ch.Category, sub) || strings.Contains(ch.Title, sub)
			matchQuery := query == "" || strings.Contains(strings.ToLower(ch.Title), query) || strings.Contains(strings.ToLower(ch.CurrentProgram), query)
			if matchSub && matchQuery {
				filtered = append(filtered, ch)
			}
		}
		s.filteredLive = filtered
		return
	}

	cat := s.category
	board := s.rankBoard
	subTag := s.subTag
	query := strings.ToLower(strings.TrimSpace(s.query))

	sourceList := s.rawPool
	if len(sourceList) == 0 {
		sourceList = s.list
	}

	filtered := make([]vcp.VodItem, 0, len(sourceList))
	for _, item := range sourceList {
		matchCat := query != "" || cat == "" || cat == "全部" || item.Category == cat
		matchSubTag := query != "" || subTag == "" || subTag == "全部" ||
			cinemaContainsTag(item.Tags, subTag) ||
			strings.Contains(item.Remarks, subTag) ||
			strings.Contains(item.Lang, subTag) ||
			strings.Contains(item.Intro, subTag) ||
			strings.Contains(item.Badge, subTag)
		matchQuery := query == "" ||
			strings.Contains(strings.ToLower(item.Title), query) ||
			strings.Contains(strings.ToLower(item.Intro), query)

		if matchCat && matchSubTag && matchQuery {
			filtered = append(filtered, item)
		}
	}

	switch board {
	case "top_rated":
		sort.SliceStable(filtered, func(i, j int) bool {
			sI := cinemaParseScore(filtered[i].Score, filtered[i].WeightedScore)
			sJ := cinemaParseScore(filtered[j].Score, filtered[j].WeightedScore)
			return sI > sJ
		})
	case "speed_4k":
		sort.SliceStable(filtered, func(i, j int) bool {
			is4kI := cinemaIs4KQuality(filtered[i])
			is4kJ := cinemaIs4KQuality(filtered[j])
			if is4kI != is4kJ {
				return is4kI
			}
			return filtered[i].MaxSpeedKBps > filtered[j].MaxSpeedKBps
		})
	case "chinese":
		sort.SliceStable(filtered, func(i, j int) bool {
			cI := cinemaIsChinese(filtered[i])
			cJ := cinemaIsChinese(filtered[j])
			if cI != cJ {
				return cI
			}
			return filtered[i].HotScore > filtered[j].HotScore
		})
	case "overseas":
		sort.SliceStable(filtered, func(i, j int) bool {
			oI := cinemaIsOverseas(filtered[i])
			oJ := cinemaIsOverseas(filtered[j])
			if oI != oJ {
				return oI
			}
			return filtered[i].HotScore > filtered[j].HotScore
		})
	case "mind_bending":
		sort.SliceStable(filtered, func(i, j int) bool {
			mI := cinemaIsMindBending(filtered[i])
			mJ := cinemaIsMindBending(filtered[j])
			if mI != mJ {
				return mI
			}
			return filtered[i].HotScore > filtered[j].HotScore
		})
	case "anime_movie":
		sort.SliceStable(filtered, func(i, j int) bool {
			aI := strings.Contains(filtered[i].Remarks, "剧场版") || strings.Contains(filtered[i].Title, "剧场版")
			aJ := strings.Contains(filtered[j].Remarks, "剧场版") || strings.Contains(filtered[j].Title, "剧场版")
			if aI != aJ {
				return aI
			}
			return filtered[i].HotScore > filtered[j].HotScore
		})
	default: // "hot"
		sort.SliceStable(filtered, func(i, j int) bool {
			if filtered[i].HotScore != filtered[j].HotScore {
				return filtered[i].HotScore > filtered[j].HotScore
			}
			return filtered[i].Year > filtered[j].Year
		})
	}

	s.list = filtered
}

func cinemaParseScore(score string, weighted float64) float64 {
	if weighted > 0 {
		return weighted
	}
	if v, err := strconv.ParseFloat(score, 64); err == nil && v > 0 {
		return v
	}
	return 0
}

func cinemaContainsTag(tags []string, target string) bool {
	for _, t := range tags {
		if strings.Contains(t, target) || strings.Contains(target, t) {
			return true
		}
	}
	return false
}

func cinemaIs4KQuality(item vcp.VodItem) bool {
	return strings.Contains(item.Badge, "4K") || strings.Contains(item.Remarks, "4K") ||
		strings.Contains(item.Title, "4K") || item.MaxSpeedKBps >= 1000
}

func cinemaIsChinese(item vcp.VodItem) bool {
	return strings.Contains(item.Lang, "华语") || strings.Contains(item.Lang, "国") ||
		cinemaContainsTag(item.Tags, "国产") || cinemaContainsTag(item.Tags, "华语") || cinemaContainsTag(item.Tags, "国漫")
}

func cinemaIsOverseas(item vcp.VodItem) bool {
	return cinemaContainsTag(item.Tags, "欧美") || cinemaContainsTag(item.Tags, "韩") || cinemaContainsTag(item.Tags, "日") ||
		strings.Contains(item.Lang, "英语") || strings.Contains(item.Lang, "韩语") || strings.Contains(item.Lang, "日语")
}

func cinemaIsMindBending(item vcp.VodItem) bool {
	return cinemaContainsTag(item.Tags, "悬疑") || cinemaContainsTag(item.Tags, "惊悚") ||
		cinemaContainsTag(item.Tags, "烧脑") || cinemaContainsTag(item.Tags, "犯罪")
}

func uniqueCinemaItems(list []vcp.VodItem) []vcp.VodItem {
	seen := make(map[string]bool, len(list))
	out := make([]vcp.VodItem, 0, len(list))
	for _, item := range list {
		if item.ID != "" && !seen[item.ID] {
			seen[item.ID] = true
			item.StreamURL, item.Episodes, item.Sources = "", nil, nil
			out = append(out, item)
		}
	}
	return out
}

func (a *app) selectCinemaLive(ch vcp.LiveChannelItem) {
	if !a.closeCinemaDetail() {
		return
	}
	s := &a.cinema
	s.selectedLive = &ch
	title := ch.Title
	if ch.CurrentProgram != "" {
		title = fmt.Sprintf("%s · %s", ch.Title, ch.CurrentProgram)
	}
	sources := []vcp.VodLine{
		{
			Site: "live",
			Name: "高清直播主线",
			Episodes: []vcp.VodEpisode{
				{Number: 1, Title: "实时直播", URL: ch.StreamURL},
			},
		},
	}
	for i, bu := range ch.BackupURLs {
		bu = strings.TrimSpace(bu)
		if bu == "" || bu == ch.StreamURL {
			continue
		}
		sources = append(sources, vcp.VodLine{
			Site: fmt.Sprintf("live-backup-%d", i+1),
			Name: fmt.Sprintf("备用直播线路 %d", i+1),
			Episodes: []vcp.VodEpisode{
				{Number: 1, Title: "实时直播", URL: bu},
			},
		})
	}
	item := vcp.VodItem{
		ID:       "live:" + ch.ChannelID,
		Title:    title,
		Cover:    ch.LogoURL,
		Category: "电视直播",
		Remarks:  ch.Category,
		Sources:  sources,
	}
	s.selected = &item
	s.detail = &item
	s.episode = 1
	a.selectCinemaEpisode(1, 0)
	a.redraw()
}

func (a *app) selectCinema(item vcp.VodItem) {
	if !a.closeCinemaDetail() {
		return
	}
	s := &a.cinema
	s.selectedLive = nil
	s.selected = &item
	s.detailBusy = true
	ctx, cancel := context.WithCancel(context.Background())
	s.cancelDetail = cancel
	win, endpoint := a.win, s.endpoint
	if win == nil {
		cancel()
		s.detailBusy = false
		return
	}
	go func() {
		detail, err := vcp.FetchVodDetail(ctx, endpoint, item.ID)
		win.Update(func() {
			if ctx.Err() != nil || a.route.page != pageCinema || endpoint != vcp.GetStationEndpoint() {
				return
			}
			s.detailBusy = false
			if err != nil {
				s.status = "节目详情暂时不可用"
				a.redraw()
				return
			}
			s.detail = detail
			s.latencies = make(map[int]int)
			s.lineLocked = false
			s.slowPrompt = false
			episodes := s.episodes()
			resumeKey := s.resumeKey()
			resume := s.records[resumeKey]
			if s.lineWithEpisode(resume.Episode, -1) < 0 {
				resume = cinemaResume{}
				if len(episodes) > 0 {
					resume.Episode = episodes[0].Number
				}
			}
			resume.VodID = detail.ID
			resume.Title = detail.Title
			resume.Cover = detail.Cover
			resume.Category = detail.Category
			resume.Year = detail.Year
			resume.Remarks = detail.Remarks
			if resume.WatchedAt.IsZero() {
				resume.WatchedAt = time.Now()
			}
			s.records[resumeKey] = resume
			s.dirty = true
			a.selectCinemaEpisode(resume.Episode, resume.Seconds)
			a.redraw()
			if len(detail.Sources) > 1 {
				go a.probeCinemaSourcesInBackground(ctx, detail, win, endpoint)
			}
		})
	}()
}

func cinemaMediaURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Opaque != "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if ip := net.ParseIP(host); ip != nil && !stationPosterPublicIP(ip) {
		return ""
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return ""
	}
	return u.String()
}

func (s *cinemaState) stream(line, episode int) string {
	if s.detail == nil || line < 0 || line >= len(s.detail.Sources) || episode < 1 {
		return ""
	}
	for _, candidate := range s.detail.Sources[line].Episodes {
		if candidate.Number == episode {
			return cinemaMediaURL(candidate.URL)
		}
	}
	return ""
}

func (s *cinemaState) episodes() []vcp.VodEpisode {
	if s.detail == nil {
		return nil
	}
	titles := make(map[int]string)
	for _, line := range s.detail.Sources {
		for _, episode := range line.Episodes {
			if _, exists := titles[episode.Number]; !exists && episode.Number > 0 && cinemaMediaURL(episode.URL) != "" {
				titles[episode.Number] = episode.Title
			}
		}
	}
	episodes := make([]vcp.VodEpisode, 0, len(titles))
	for number, title := range titles {
		episodes = append(episodes, vcp.VodEpisode{Number: number, Title: title})
	}
	sort.Slice(episodes, func(i, j int) bool { return episodes[i].Number < episodes[j].Number })
	return episodes
}

func (s *cinemaState) lineWithEpisode(ep, preferred int) int {
	if s.stream(preferred, ep) != "" {
		return preferred
	}
	if s.detail != nil {
		for i := range s.detail.Sources {
			if s.stream(i, ep) != "" {
				return i
			}
		}
	}
	return -1
}

func (s *cinemaState) nextLine() int {
	if s.detail == nil {
		return -1
	}
	bestIdx := -1
	bestLatency := 1_000_000
	for i := range s.detail.Sources {
		if i != s.line && !s.failed[i] && s.stream(i, s.episode) != "" {
			lat := 500_000 + i
			if s.latencies != nil {
				if l, ok := s.latencies[i]; ok && l > 0 {
					lat = l
				}
			}
			if bestIdx < 0 || lat < bestLatency {
				bestIdx = i
				bestLatency = lat
			}
		}
	}
	return bestIdx
}

func (s *cinemaState) resumeKey() string {
	return cinemaScope(s.endpoint) + "/" + s.detail.ID
}

func (s *cinemaState) skipConfig() (int, int) {
	if s.detail == nil || s.records == nil {
		return 0, 0
	}
	rec := s.records[s.resumeKey()]
	return max(0, rec.SkipIntroSec), max(0, rec.SkipOutroSec)
}

func (s *cinemaState) setSkipConfig(introSec, outroSec int) {
	if s.detail == nil {
		return
	}
	if s.records == nil {
		s.records = make(map[string]cinemaResume)
	}
	key := s.resumeKey()
	rec := s.records[key]
	rec.VodID = s.detail.ID
	rec.Title = s.detail.Title
	rec.SkipIntroSec = max(0, introSec)
	rec.SkipOutroSec = max(0, outroSec)
	s.records[key] = rec
	s.dirty = true
	s.flushProgress()
}

func (s *cinemaState) updatePosition(seconds float64) {
	if s.detail == nil || s.episode < 1 || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 {
		return
	}
	s.position = seconds
	key := s.resumeKey()
	rec := s.records[key]
	rec.Episode = s.episode
	rec.Seconds = seconds
	if s.detail != nil {
		rec.VodID = s.detail.ID
		rec.Title = s.detail.Title
		rec.Cover = s.detail.Cover
		rec.Category = s.detail.Category
		rec.Year = s.detail.Year
		rec.Remarks = s.detail.Remarks
	}
	rec.WatchedAt = time.Now()
	s.records[key] = rec
	s.dirty = true
}

// historyList returns all watched cinema items sorted by watchedAt descending.
func (s *cinemaState) historyList() []cinemaResume {
	list := make([]cinemaResume, 0, len(s.records))
	for _, rec := range s.records {
		if rec.VodID != "" || rec.Title != "" {
			list = append(list, rec)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].WatchedAt.After(list[j].WatchedAt)
	})
	return list
}

// removeRecord deletes a single cinema record by vodID.
func (s *cinemaState) removeRecord(vodID string) {
	key := cinemaScope(s.endpoint) + "/" + vodID
	delete(s.records, key)
	s.dirty = true
	s.flushProgress()
}

// clearRecords clears all cinema history progress.
func (s *cinemaState) clearRecords() {
	s.records = make(map[string]cinemaResume)
	s.dirty = true
	s.flushProgress()
}

func (s *cinemaState) flushProgress() {
	if !s.dirty || s.progressPath == "" {
		return
	}
	if err := saveCinemaJSON(s.progressPath, s.records); err != nil {
		log.Printf("FlashMusic: save cinema progress: %v", err)
		return
	}
	s.dirty, s.lastSave = false, time.Now()
	if s.onProgressSaved != nil {
		s.onProgressSaved()
	}
}

func (s *cinemaState) canSnapshotProgress() bool {
	return s.detail != nil && !s.playback.failed && !s.playback.ended &&
		s.playback.matches(s.token, s.episode, s.line)
}

func (s *cinemaState) applyPlaybackSnapshot(snapshot cinemaProgressSnapshot) {
	if !s.canSnapshotProgress() || snapshot.Token != s.token || !snapshot.Ready || snapshot.Seeking ||
		!validCinemaPosition(snapshot.Seconds) {
		return
	}
	s.updatePosition(snapshot.Seconds)
	s.playback.paused = !snapshot.Playing
}

func (a *app) closeCinemaDetail() bool {
	if !a.captureCinemaProgress() {
		return false
	}
	a.resetCinemaDetail()
	return true
}

func (a *app) resetCinemaDetail() {
	s := &a.cinema
	if s.cancelDetail != nil {
		s.cancelDetail()
		s.cancelDetail = nil
	}
	s.flushProgress()
	if s.selected != nil && s.position > 0 {
		a.pushSingleCloudProgress("cinema", s.selected.ID, s.selected.Title, s.selected.Cover, s.selected.Category, s.episode, s.position, time.Now())
	}
	s.token, s.playback = "", cinemaPlaybackBinding{}
	if a.cinemaMPV != nil {
		a.cinemaMPV.Stop()
	}
	a.setCinemaFullscreen(false)
	if s.web != nil {
		s.web.Destroy()
		s.web = nil
	}
	s.selected, s.detail, s.detailBusy = nil, nil, false
	s.episode, s.line, s.position, s.status = 0, -1, 0, ""
}

func (a *app) leaveCinema() {
	s := &a.cinema
	a.captureCinemaProgress()
	a.resetCinemaDetail()
	if s.cancelCatalog != nil {
		s.cancelCatalog()
		s.cancelCatalog = nil
	}
	s.catalogBusy = false
}

// probeCinemaSourcesInBackground probes candidate lines without blocking initial playback,
// recording measured latencies into cinemaState.latencies for smart failover / manual switch.
func (a *app) probeCinemaSourcesInBackground(ctx context.Context, detail *vcp.VodItem, win *mygo.Window, endpoint string) {
	if detail == nil || len(detail.Sources) <= 1 || win == nil {
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, 1800*time.Millisecond)
	defer cancel()

	latencies := make(map[int]int)
	var mu sync.Mutex
	client := &http.Client{Timeout: 1800 * time.Millisecond}
	var wg sync.WaitGroup
	for i, src := range detail.Sources {
		var u string
		if len(src.Episodes) > 0 {
			u = strings.TrimSpace(src.Episodes[0].URL)
		}
		if u == "" || (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://")) {
			continue
		}
		wg.Add(1)
		go func(idx int, targetURL string) {
			defer wg.Done()
			start := time.Now()
			req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, targetURL, nil)
			if err != nil {
				return
			}
			req.Header.Set("User-Agent", "Mozilla/5.0")
			req.Header.Set("Range", "bytes=0-1023")
			resp, err := client.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
				return
			}
			buf := make([]byte, 512)
			n, _ := io.ReadAtLeast(resp.Body, buf, 8)
			ms := int(time.Since(start).Milliseconds())
			if n >= 7 {
				mu.Lock()
				latencies[idx] = max(1, ms)
				mu.Unlock()
			}
		}(i, u)
	}
	wg.Wait()
	if ctx.Err() != nil || win.IsDestroyed() || len(latencies) == 0 {
		return
	}
	win.Update(func() {
		cs := &a.cinema
		if a.route.page != pageCinema || cs.detail != detail || cs.endpoint != endpoint {
			return
		}
		if cs.latencies == nil {
			cs.latencies = make(map[int]int)
		}
		for idx, ms := range latencies {
			cs.latencies[idx] = ms
		}
		a.redraw()
	})
}

// probeCinemaSources probes all candidate lines concurrently from the user's own network
// (capped at 1.2s total) and sorts them by local latency without removing any line.
func probeCinemaSources(ctx context.Context, detail *vcp.VodItem) {
	if detail == nil || len(detail.Sources) <= 1 {
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()

	type probeRes struct {
		idx     int
		ok      bool
		latency int
	}
	results := make([]probeRes, len(detail.Sources))
	client := &http.Client{Timeout: 1200 * time.Millisecond}
	var wg sync.WaitGroup
	for i, src := range detail.Sources {
		results[i] = probeRes{idx: i, latency: 99999}
		var u string
		if len(src.Episodes) > 0 {
			u = strings.TrimSpace(src.Episodes[0].URL)
		}
		if u == "" || (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://")) {
			continue
		}
		wg.Add(1)
		go func(idx int, targetURL string) {
			defer wg.Done()
			start := time.Now()
			req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, targetURL, nil)
			if err != nil {
				return
			}
			req.Header.Set("User-Agent", "Mozilla/5.0")
			resp, err := client.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
				return
			}
			buf := make([]byte, 512)
			n, _ := io.ReadAtLeast(resp.Body, buf, 8)
			ms := int(time.Since(start).Milliseconds())
			if n >= 7 {
				results[idx] = probeRes{idx: idx, ok: true, latency: max(1, ms)}
			}
		}(i, u)
	}
	wg.Wait()

	// Strip any server-side speed suffix so we display clean client-measured latency
	cleanName := func(s string) string {
		if idx := strings.Index(s, " ("); idx > 0 {
			return s[:idx]
		}
		return s
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].ok != results[j].ok {
			return results[i].ok
		}
		if results[i].ok && results[i].latency != results[j].latency {
			return results[i].latency < results[j].latency
		}
		return results[i].idx < results[j].idx
	})
	sorted := make([]vcp.VodLine, len(detail.Sources))
	for i, r := range results {
		line := detail.Sources[r.idx]
		base := cleanName(line.Name)
		if r.ok {
			line.Name = fmt.Sprintf("%s (%dms)", base, r.latency)
		} else {
			line.Name = base
		}
		sorted[i] = line
	}
	detail.Sources = sorted
}
