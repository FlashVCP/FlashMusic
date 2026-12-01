package vcp

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed assets/*
var playerAssets embed.FS

type vidFlight struct {
	wg   sync.WaitGroup
	vids []string
	err  error
}

var (
	vidListCache   = make(map[string][]string)
	vidListCacheMu sync.RWMutex
	vidFlights     = make(map[string]*vidFlight)
	vidFlightMu    sync.Mutex
	vidListRegex   = regexp.MustCompile(`"vid_list":\s*\[([^\]]+)\]`)
	numericIDRegex = regexp.MustCompile(`^[0-9]{5,30}$`)

	directApiTransport = &http.Transport{
		Proxy: nil, // 直连官方接口与网页，避免系统失效代理引入额外握手或超时
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
	}
	directApiClient = &http.Client{
		Timeout:   15 * time.Second,
		Transport: NewResilientCDNTransport(directApiTransport),
	}
)

// FetchDramaEpisodeVIDs queries official site and extracts all episode VIDs with local caching and in-flight deduplication.
func FetchDramaEpisodeVIDs(dramaID string) ([]string, error) {
	return FetchDramaEpisodeVIDsContext(context.Background(), dramaID)
}

// fetchOfficialEpisodeVIDs requests the official novel/player/multi_video_detail/v1/ API
// to extract real episode video IDs with high reliability.
func fetchOfficialEpisodeVIDs(ctx context.Context, seriesID string) ([]string, error) {
	payload := map[string]interface{}{
		"biz_param": map[string]interface{}{
			"detail_page_version":       0,
			"disable_digg_stat":         false,
			"disable_video_relate_book": false,
			"need_all_video_definition": false,
			"need_mp4_align":            false,
			"source":                    7,
			"use_os_player":             false,
			"use_server_dns":            false,
		},
		"series_id": seriesID,
	}
	payloadBytes, _ := json.Marshal(payload)

	for _, host := range []string{"api5-normal-sinfonlinea.fqnovel.com", "api5-normal-sinfonlineb.fqnovel.com"} {
		reqURL := fmt.Sprintf("https://%s/novel/player/multi_video_detail/v1/?aid=8662&app_name=novelread&version_code=74532", host)
		req, err := http.NewRequestWithContext(ctx, "POST", reqURL, bytes.NewReader(payloadBytes))
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "com.phoenix.read/74532 (Linux; U; Android 12; zh_CN_#Hans; PGT-AN10; Build/V417IR;tt-ok/3.12.13.20)")
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		req.Header.Set("Accept", "application/json")

		resp, err := directApiClient.Do(req)
		if err != nil {
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
		resp.Body.Close()
		if err != nil || len(body) == 0 || resp.StatusCode != http.StatusOK {
			continue
		}

		var root struct {
			Data map[string]struct {
				VideoData struct {
					VideoList []struct {
						Vid      string `json:"vid"`
						VidIndex int    `json:"vid_index"`
					} `json:"video_list"`
				} `json:"video_data"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &root); err != nil {
			continue
		}
		entry, ok := root.Data[seriesID]
		if !ok || len(entry.VideoData.VideoList) == 0 {
			continue
		}
		sort.Slice(entry.VideoData.VideoList, func(i, j int) bool {
			return entry.VideoData.VideoList[i].VidIndex < entry.VideoData.VideoList[j].VidIndex
		})
		var vids []string
		for _, v := range entry.VideoData.VideoList {
			vid := strings.TrimSpace(v.Vid)
			if vid != "" {
				vids = append(vids, vid)
			}
		}
		if len(vids) > 0 {
			return vids, nil
		}
	}
	return nil, fmt.Errorf("official multi_video_detail failed for %s", seriesID)
}

func fetchStationGatewayEpisodeVIDs(ctx context.Context, dramaID string) ([]string, error) {
	gw := GetStationEndpoint()
	if gw == "" {
		gw = "https://open.flashvcp.org"
	}
	gw = strings.TrimRight(gw, "/")
	operator := StationOperatorID()
	if operator == "" {
		operator = "op-admin-root"
	}
	reqURL := fmt.Sprintf("%s/api/v1/station/dramas/drama-%s/episodes?operatorId=%s", gw, url.PathEscape(dramaID), url.QueryEscape(operator))
	req, err := http.NewRequestWithContext(ctx, "GET", reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "FlashMusic/1.0")
	req.Header.Set("X-VCP-Operator-ID", operator)
	resp, err := directApiClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("station gateway returned status %d", resp.StatusCode)
	}
	var res struct {
		Code int `json:"code"`
		Data struct {
			Episodes []struct {
				EpisodeNumber int    `json:"episodeNumber"`
				SourceVideoID string `json:"sourceVideoId"`
			} `json:"episodes"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil || res.Code != 0 || len(res.Data.Episodes) == 0 {
		return nil, fmt.Errorf("no episodes from station gateway")
	}
	maxEp := len(res.Data.Episodes)
	for _, ep := range res.Data.Episodes {
		if ep.EpisodeNumber > maxEp {
			maxEp = ep.EpisodeNumber
		}
	}
	vids := make([]string, maxEp)
	hasAny := false
	for _, ep := range res.Data.Episodes {
		if ep.EpisodeNumber >= 1 && ep.EpisodeNumber <= len(vids) && strings.TrimSpace(ep.SourceVideoID) != "" {
			vids[ep.EpisodeNumber-1] = strings.TrimSpace(ep.SourceVideoID)
			hasAny = true
		}
	}
	if !hasAny {
		return nil, fmt.Errorf("empty vids from gateway episodes")
	}
	return vids, nil
}

// FetchDramaEpisodeVIDsContext queries official site with cancellation support and singleflight deduplication.
func FetchDramaEpisodeVIDsContext(ctx context.Context, dramaID string) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	dramaID = strings.TrimSpace(dramaID)
	if !numericIDRegex.MatchString(dramaID) {
		return nil, fmt.Errorf("non_numeric_series_id: %s", dramaID)
	}

	vidListCacheMu.RLock()
	if vids, ok := vidListCache[dramaID]; ok && len(vids) > 0 {
		vidListCacheMu.RUnlock()
		return vids, nil
	}
	vidListCacheMu.RUnlock()

	vidFlightMu.Lock()
	if fl, inFlight := vidFlights[dramaID]; inFlight && fl != nil {
		vidFlightMu.Unlock()
		done := make(chan struct{})
		go func() {
			fl.wg.Wait()
			close(done)
		}()
		select {
		case <-done:
			return fl.vids, fl.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	fl := &vidFlight{}
	fl.wg.Add(1)
	vidFlights[dramaID] = fl
	vidFlightMu.Unlock()

	defer func() {
		fl.wg.Done()
		vidFlightMu.Lock()
		delete(vidFlights, dramaID)
		vidFlightMu.Unlock()
	}()

	// 1. Primary pipeline: official multi_video_detail API
	reqCtx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	if vids, err := fetchOfficialEpisodeVIDs(reqCtx, dramaID); err == nil && len(vids) > 0 {
		vidListCacheMu.Lock()
		vidListCache[dramaID] = vids
		vidListCacheMu.Unlock()
		fl.vids = vids
		return vids, nil
	}

	// 2. Secondary fallback: web scraping
	reqURL := fmt.Sprintf("https://hongguoduanju.com/player/%s", dramaID)
	// Use an independent bounded request context so cancelling one caller does not poison other shared waiters
	reqCtx2, cancel2 := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel2()
	req, err := http.NewRequestWithContext(reqCtx2, "GET", reqURL, nil)
	if err != nil {
		fl.err = err
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")

	resp, err := directApiClient.Do(req)
	if err != nil {
		fl.err = err
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		fl.err = fmt.Errorf("status %d", resp.StatusCode)
		return nil, fl.err
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		fl.err = err
		return nil, err
	}

	var webVids []string
	m := vidListRegex.FindSubmatch(body)
	if len(m) >= 2 {
		raw := string(m[1])
		parts := strings.Split(raw, ",")
		for _, p := range parts {
			cleaned := strings.Trim(strings.TrimSpace(p), `"`)
			if cleaned != "" {
				webVids = append(webVids, cleaned)
			}
		}
	}

	// 3. Tertiary fallback: Station Gateway episodes directory (第 3 层云端算力/缓存兜底，包含全量分集)
	reqCtx3, cancel3 := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel3()
	if gwVids, gwErr := fetchStationGatewayEpisodeVIDs(reqCtx3, dramaID); gwErr == nil && len(gwVids) > 0 {
		if len(gwVids) >= len(webVids) {
			vidListCacheMu.Lock()
			vidListCache[dramaID] = gwVids
			vidListCacheMu.Unlock()
			fl.vids = gwVids
			return gwVids, nil
		}
	}

	if len(webVids) > 0 {
		vidListCacheMu.Lock()
		vidListCache[dramaID] = webVids
		vidListCacheMu.Unlock()
		fl.vids = webVids
		return webVids, nil
	}

	fl.err = fmt.Errorf("vid_list not found in page or gateway")
	return nil, fl.err
}

// GetEpisodeVID returns the target episode's VID (1-based index).
func GetEpisodeVID(dramaID string, epNum int) string {
	vids, err := FetchDramaEpisodeVIDs(dramaID)
	if err == nil && epNum >= 1 && epNum <= len(vids) && vids[epNum-1] != "" {
		return vids[epNum-1]
	}
	// 如果本地缓存的分集不足以覆盖目标集数（例如官方页面只包含前5集试看），主动向 Station Gateway 刷新全量分集元数据
	if epNum > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if gwVids, gwErr := fetchStationGatewayEpisodeVIDs(ctx, dramaID); gwErr == nil && len(gwVids) >= epNum && gwVids[epNum-1] != "" {
			vidListCacheMu.Lock()
			vidListCache[dramaID] = gwVids
			vidListCacheMu.Unlock()
			return gwVids[epNum-1]
		}
	}
	return ""
}

type cachedHeadChunk struct {
	data      []byte
	totalSize int64
}

type preparedMetaEntry struct {
	prep      *PreparedCenc
	totalSize int64
}

type metaFlight struct {
	wg        sync.WaitGroup
	prep      *PreparedCenc
	totalSize int64
	err       error
}

const (
	maxHeadCacheChunkBytes = 4 << 20 // 4 MiB pre-decrypted memory buffer per episode
	maxHeadCacheEntries    = 12
)

// PrewarmTask describes a silent background pre-resolution & head preload request.
type PrewarmTask struct {
	DramaID     string `json:"drama_id"`
	SeriesTitle string `json:"series_title"`
	Episode     int    `json:"episode"`
	Seq         uint64 `json:"seq"`
}

// LocalStreamServer provides the local in-process loopback streaming and decryption hub.
type LocalStreamServer struct {
	mu                sync.RWMutex
	listener          net.Listener
	port              int
	preparedMeta      map[string]*preparedMetaEntry // CDN URL -> PreparedCenc + totalSize
	metaMu            sync.RWMutex
	metaFlights       map[string]*metaFlight
	metaFlightMu      sync.Mutex
	headCache         map[string]cachedHeadChunk
	headCacheOrder    []string
	headCacheMu       sync.RWMutex
	seriesMap         map[string]string
	seriesMapMu       sync.RWMutex
	pendingSearches   map[string]chan UpstreamSearchResult
	pendingSearchesMu sync.Mutex
	playbackMu        sync.Mutex
	playbackSeq       uint64
	playbackCtx       context.Context
	playbackCancel    context.CancelFunc
	theaterGateway    *theaterGatewayAttempt
	theaterGateways   map[string]*theaterGatewayAttempt
	prewarmMu         sync.Mutex
	prewarmSeq        uint64
	prewarmCtx        context.Context
	prewarmCancel     context.CancelFunc
	pendingPrewarm    *PrewarmTask
	prewarmedAt       map[string]time.Time
	httpClient        *http.Client
	cdnClient         *http.Client
}

var globalStreamServer *LocalStreamServer
var streamServerOnce sync.Once

// GetLocalStreamServer initializes and returns the in-process loopback stream server.
func GetLocalStreamServer() *LocalStreamServer {
	streamServerOnce.Do(func() {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			log.Fatalf("Fatal: failed to start in-process stream server: %v", err)
		}
		port := ln.Addr().(*net.TCPAddr).Port

		cdnTransport := &http.Transport{
			Proxy: nil, // 直连官方 CDN，避免本机失效系统代理导致连接超时或 502
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 8 * time.Second,
			MaxIdleConns:          32,
			MaxIdleConnsPerHost:   8,
			IdleConnTimeout:       60 * time.Second,
		}

		pbCtx, pbCancel := context.WithCancel(context.Background())
		pwCtx, pwCancel := context.WithCancel(context.Background())
		s := &LocalStreamServer{
			listener:        ln,
			port:            port,
			preparedMeta:    make(map[string]*preparedMetaEntry),
			metaFlights:     make(map[string]*metaFlight),
			headCache:       make(map[string]cachedHeadChunk),
			seriesMap:       loadSeriesMapFromDisk(),
			pendingSearches: make(map[string]chan UpstreamSearchResult),
			playbackSeq:     1,
			playbackCtx:     pbCtx,
			playbackCancel:  pbCancel,
			prewarmSeq:      1,
			prewarmCtx:      pwCtx,
			prewarmCancel:   pwCancel,
			prewarmedAt:     make(map[string]time.Time),
			httpClient:      directApiClient,
			cdnClient: &http.Client{
				Timeout:   15 * time.Second,
				Transport: NewResilientCDNTransport(cdnTransport),
			},
		}

		mux := http.NewServeMux()
		mux.HandleFunc("/rules/engine-rules.js", s.handleRulesScript)
		mux.HandleFunc("/rules/version.json", s.handleRulesVersion)
		mux.HandleFunc("/player/assets/", s.handlePlayerAssets)
		mux.HandleFunc("/api/v1/client/proxy_official", s.handleProxyOfficial)
		mux.HandleFunc("/api/v1/client/episode_vids", s.handleEpisodeVIDs)
		mux.HandleFunc("/api/v1/client/device_identity", s.handleDeviceIdentity)
		mux.HandleFunc("/api/v1/client/series_map", s.handleSeriesMap)
		mux.HandleFunc("/api/v1/client/search_commit", s.handleSearchCommit)
		mux.HandleFunc("/api/v1/client/prewarm_task", s.handlePrewarmTask)
		mux.HandleFunc("/client/search-worker", s.handleSearchWorkerPage)
		mux.HandleFunc("/client/prewarm", s.handlePrewarmPage)
		mux.HandleFunc("/stream/resolve", s.handleResolveStream)
		mux.HandleFunc("/stream/cache_set", s.handleStreamCacheSet)
		mux.HandleFunc("/stream/preload", s.handleStreamPreload)
		mux.HandleFunc("/stream/cenc", s.handleCencStream)
		mux.HandleFunc("/stream/whitenoise", s.handleWhiteNoiseStream)
		mux.HandleFunc("/stream/station-playback", s.handleTheaterGatewayPlayback)
		mux.HandleFunc("/stream/station-ticket", s.handleTheaterGatewayTicket)
		mux.HandleFunc("/stream/station-media", s.handleTheaterGatewayMedia)
		mux.HandleFunc("/player/theater", s.handleTheaterPage)
		mux.HandleFunc("/player/mtv", s.handleMtvPlayerPage)
		mux.HandleFunc("/player/audiobook", s.handleAudiobookPlayerPage)

		srv := &http.Server{
			Handler:           s.onlyLocalPlayerRequests(mux),
			ReadHeaderTimeout: 5 * time.Second,
		}

		go func() {
			if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
				log.Printf("Stream server closed: %v", err)
			}
		}()

		globalStreamServer = s
		log.Printf("⚡ [Scheme-A] In-process local media loopback server active at http://127.0.0.1:%d", port)
		EnsureRegisteredDeviceNativeBackground()
	})
	return globalStreamServer
}

// BeginPlaybackSession advances the monotonic playback sequence and cancels all
// in-flight HTTP / preload requests belonging to the previous playback session.
func (s *LocalStreamServer) BeginPlaybackSession() uint64 {
	if s == nil {
		return 0
	}
	s.playbackMu.Lock()
	defer s.playbackMu.Unlock()
	if s.playbackCancel != nil {
		s.playbackCancel()
	}
	s.playbackSeq++
	s.theaterGateway = nil
	s.theaterGateways = nil
	s.playbackCtx, s.playbackCancel = context.WithCancel(context.Background())
	return s.playbackSeq
}

// CancelPlaybackSession cancels the active playback/preload context when closing or switching out.
func (s *LocalStreamServer) CancelPlaybackSession() {
	if s == nil {
		return
	}
	s.playbackMu.Lock()
	defer s.playbackMu.Unlock()
	if s.playbackCancel != nil {
		s.playbackCancel()
	}
	s.playbackSeq++
	s.theaterGateway = nil
	s.theaterGateways = nil
	s.playbackCtx, s.playbackCancel = context.WithCancel(context.Background())
}

// PlaybackContext returns the current session sequence and cancellable context.
func (s *LocalStreamServer) PlaybackContext() (uint64, context.Context) {
	if s == nil {
		return 0, context.Background()
	}
	s.playbackMu.Lock()
	defer s.playbackMu.Unlock()
	if s.playbackCtx == nil {
		s.playbackCtx, s.playbackCancel = context.WithCancel(context.Background())
	}
	return s.playbackSeq, s.playbackCtx
}

// PrewarmContext returns the isolated background prewarm context (never cancels active playback).
func (s *LocalStreamServer) PrewarmContext() context.Context {
	if s == nil {
		return context.Background()
	}
	s.prewarmMu.Lock()
	defer s.prewarmMu.Unlock()
	if s.prewarmCtx == nil {
		s.prewarmCtx, s.prewarmCancel = context.WithCancel(context.Background())
	}
	return s.prewarmCtx
}

// RequestDramaPrewarm schedules silent background VID + stream + 2 MiB head preload
// for an upcoming drama (hover / hero banner) without disturbing any active playback.
func (s *LocalStreamServer) RequestDramaPrewarm(dramaID, seriesTitle string, epNum int) bool {
	if s == nil {
		return false
	}
	cleanID := strings.TrimSpace(dramaID)
	if cleanID == "" {
		return false
	}
	if epNum <= 0 {
		epNum = 1
	}
	key := fmt.Sprintf("%s|%d", cleanID, epNum)
	now := time.Now()

	s.prewarmMu.Lock()
	if s.prewarmedAt == nil {
		s.prewarmedAt = make(map[string]time.Time)
	}
	if last, ok := s.prewarmedAt[key]; ok && now.Sub(last) < 2*time.Minute {
		s.prewarmMu.Unlock()
		return false
	}
	s.prewarmedAt[key] = now
	if len(s.prewarmedAt) > 64 {
		for k, ts := range s.prewarmedAt {
			if now.Sub(ts) >= 2*time.Minute {
				delete(s.prewarmedAt, k)
			}
		}
	}
	if s.prewarmCancel != nil {
		s.prewarmCancel()
	}
	s.prewarmSeq++
	seq := s.prewarmSeq
	pwCtx, pwCancel := context.WithCancel(context.Background())
	s.prewarmCtx = pwCtx
	s.prewarmCancel = pwCancel
	s.pendingPrewarm = &PrewarmTask{
		DramaID:     cleanID,
		SeriesTitle: strings.TrimSpace(seriesTitle),
		Episode:     epNum,
		Seq:         seq,
	}
	s.prewarmMu.Unlock()

	sid := strings.TrimPrefix(cleanID, "drama-")
	if numericIDRegex.MatchString(sid) {
		go func(ctx context.Context, targetSID string) {
			_, _ = FetchDramaEpisodeVIDsContext(ctx, targetSID)
		}(pwCtx, sid)
	}
	return true
}

func (s *LocalStreamServer) handlePrewarmTask(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	s.prewarmMu.Lock()
	task := s.pendingPrewarm
	s.pendingPrewarm = nil
	s.prewarmMu.Unlock()
	if task == nil {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"has_task": false,
		})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"has_task":     true,
		"drama_id":     task.DramaID,
		"series_title": task.SeriesTitle,
		"episode":      task.Episode,
		"seq":          task.Seq,
	})
}

// GetBaseURL returns the loopback URL root, e.g. "http://127.0.0.1:54321".
func (s *LocalStreamServer) GetBaseURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", s.port)
}

func (s *LocalStreamServer) onlyLocalPlayerRequests(next http.Handler) http.Handler {
	base := s.GetBaseURL()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin, site := r.Header.Get("Origin"), r.Header.Get("Sec-Fetch-Site")
		if "http://"+r.Host != base || origin != "" && origin != base ||
			site != "" && site != "same-origin" && site != "none" {
			http.Error(w, "local player requests only", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *LocalStreamServer) handleRulesScript(w http.ResponseWriter, r *http.Request) {
	script := GetRuleManager().GetActiveScript()
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(script)
}

func (s *LocalStreamServer) handleRulesVersion(w http.ResponseWriter, r *http.Request) {
	ver := GetRuleManager().GetVersion()
	res := map[string]interface{}{
		"version": ver,
		"status":  "verified_active",
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	_ = json.NewEncoder(w).Encode(res)
}

func (s *LocalStreamServer) handlePlayerAssets(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/player/assets/")
	rel = path.Clean("/" + rel)
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" || strings.Contains(rel, "..") {
		http.NotFound(w, r)
		return
	}
	data, err := playerAssets.ReadFile("assets/" + rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ext := strings.ToLower(path.Ext(rel))
	var ctype string
	switch ext {
	case ".wasm":
		ctype = "application/wasm"
	case ".mjs", ".js":
		ctype = "application/javascript; charset=utf-8"
	default:
		ctype = mime.TypeByExtension(ext)
		if ctype == "" {
			ctype = "application/octet-stream"
		}
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(data)
}

type ProxyRequestPayload struct {
	URL        string            `json:"url"`
	Method     string            `json:"method"`
	Headers    map[string]string `json:"headers"`
	Body       string            `json:"body"`
	BodyBase64 string            `json:"body_base64"`
}

func (s *LocalStreamServer) handleProxyOfficial(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "*")
	if r.Method == "OPTIONS" {
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var payload ProxyRequestPayload
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&payload); err != nil {
		http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(payload.URL) == "" {
		http.Error(w, "Missing target URL", http.StatusBadRequest)
		return
	}

	reqMethod := strings.ToUpper(payload.Method)
	if reqMethod == "" {
		reqMethod = "GET"
	}
	if reqMethod != http.MethodGet && reqMethod != http.MethodPost {
		http.Error(w, "unsupported upstream method", http.StatusBadRequest)
		return
	}

	var bodyReader io.Reader
	if payload.BodyBase64 != "" {
		rawBody, err := base64.StdEncoding.DecodeString(payload.BodyBase64)
		if err != nil {
			http.Error(w, "Invalid body_base64", http.StatusBadRequest)
			return
		}
		bodyReader = bytes.NewReader(rawBody)
	} else if payload.Body != "" {
		bodyReader = strings.NewReader(payload.Body)
	}

	req, err := http.NewRequestWithContext(r.Context(), reqMethod, payload.URL, bodyReader)
	if err != nil || !allowedOfficialProxyURL(req.URL) {
		http.Error(w, "unsupported upstream URL", http.StatusBadRequest)
		return
	}

	for k, v := range payload.Headers {
		if strings.EqualFold(k, "Host") || strings.EqualFold(k, "Content-Length") || strings.EqualFold(k, "Accept-Encoding") {
			continue
		}
		req.Header.Set(k, v)
	}

	client := *s.httpClient
	client.CheckRedirect = func(next *http.Request, previous []*http.Request) error {
		if len(previous) >= 5 || !allowedOfficialProxyURL(next.URL) {
			return http.ErrUseLastResponse
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	for _, header := range []string{"Content-Type", "Retry-After"} {
		if value := resp.Header.Get(header); value != "" {
			w.Header().Set(header, value)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func allowedOfficialProxyURL(target *url.URL) bool {
	if target == nil || target.Scheme != "https" || target.User != nil || target.Opaque != "" ||
		(target.Port() != "" && target.Port() != "443") {
		return false
	}
	host := strings.ToLower(target.Hostname())
	return strings.HasSuffix(host, ".fqnovel.com") || host == "hongguoduanju.com"
}

func (s *LocalStreamServer) handleDeviceIdentity(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	switch r.Method {
	case "GET":
		forceNew := r.URL.Query().Get("force") == "1"
		if !forceNew {
			if id := GetRegisteredDeviceIdentity(); id != nil {
				_ = json.NewEncoder(w).Encode(id)
				return
			}
		}
		if id, err := EnsureRegisteredDevice(r.Context(), forceNew); err == nil && id != nil {
			_ = json.NewEncoder(w).Encode(id)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"registered": false,
		})
	case "POST":
		var id ClientDeviceIdentity
		if err := json.NewDecoder(r.Body).Decode(&id); err != nil {
			http.Error(w, "invalid identity JSON", http.StatusBadRequest)
			return
		}
		if err := SaveRegisteredDeviceIdentity(&id); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ok":         true,
			"registered": true,
			"device_id":  id.DeviceID,
		})
	case "DELETE":
		ClearRegisteredDeviceIdentity()
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ok": true,
		})
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func seriesMapFilePath() string {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		cfgDir = "."
	}
	baseDir := filepath.Join(cfgDir, "FlashMusic")
	_ = os.MkdirAll(baseDir, 0755)
	return filepath.Join(baseDir, "series_map.json")
}

func loadSeriesMapFromDisk() map[string]string {
	m := make(map[string]string)
	data, err := os.ReadFile(seriesMapFilePath())
	if err == nil {
		_ = json.Unmarshal(data, &m)
	}
	return m
}

func (s *LocalStreamServer) saveSeriesMapAsync() {
	s.seriesMapMu.RLock()
	cp := make(map[string]string, len(s.seriesMap))
	for k, v := range s.seriesMap {
		cp[k] = v
	}
	s.seriesMapMu.RUnlock()
	go func() {
		if b, err := json.Marshal(cp); err == nil {
			_ = os.WriteFile(seriesMapFilePath(), b, 0644)
		}
	}()
}

func (s *LocalStreamServer) handleSeriesMap(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	switch r.Method {
	case "GET":
		dramaID := strings.TrimSpace(r.URL.Query().Get("drama_id"))
		if dramaID == "" {
			http.Error(w, "missing drama_id", http.StatusBadRequest)
			return
		}
		s.seriesMapMu.RLock()
		seriesID := s.seriesMap[dramaID]
		s.seriesMapMu.RUnlock()
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code":      0,
			"drama_id":  dramaID,
			"series_id": seriesID,
		})
	case "POST":
		var body struct {
			DramaID  string `json:"drama_id"`
			SeriesID string `json:"series_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "invalid series_map JSON", http.StatusBadRequest)
			return
		}
		dramaID := strings.TrimSpace(body.DramaID)
		seriesID := strings.TrimSpace(body.SeriesID)
		if dramaID == "" || !numericIDRegex.MatchString(seriesID) {
			http.Error(w, "invalid drama_id or series_id", http.StatusBadRequest)
			return
		}
		s.seriesMapMu.Lock()
		changed := s.seriesMap[dramaID] != seriesID
		s.seriesMap[dramaID] = seriesID
		s.seriesMapMu.Unlock()
		if changed {
			s.saveSeriesMapAsync()
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ok":        true,
			"drama_id":  dramaID,
			"series_id": seriesID,
		})
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *LocalStreamServer) handleEpisodeVIDs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	dramaID := strings.TrimSpace(r.URL.Query().Get("series_id"))
	if dramaID == "" {
		dramaID = strings.TrimSpace(r.URL.Query().Get("drama_id"))
	}
	if dramaID == "" {
		http.Error(w, "missing drama_id", http.StatusBadRequest)
		return
	}

	if trimmed := strings.TrimPrefix(dramaID, "drama-"); trimmed != dramaID && numericIDRegex.MatchString(trimmed) {
		dramaID = trimmed
	} else if !numericIDRegex.MatchString(dramaID) {
		s.seriesMapMu.RLock()
		mapped := s.seriesMap[dramaID]
		s.seriesMapMu.RUnlock()
		if mapped != "" {
			dramaID = mapped
		}
	}

	if r.URL.Query().Get("cache_only") == "1" {
		vidListCacheMu.RLock()
		vids := vidListCache[dramaID]
		vidListCacheMu.RUnlock()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code":  0,
			"total": len(vids),
			"vids":  vids,
		})
		return
	}

	vids, err := FetchDramaEpisodeVIDs(dramaID)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code":  500,
			"error": err.Error(),
		})
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"code":  0,
		"total": len(vids),
		"vids":  vids,
	})
}

func (s *LocalStreamServer) handleResolveStream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	dramaIDStr := r.URL.Query().Get("drama_id")
	epStr := r.URL.Query().Get("ep")
	vid := r.URL.Query().Get("vid")
	cacheOnly := r.URL.Query().Get("cache_only") == "1"

	cleanDramaID := strings.TrimSpace(dramaIDStr)
	if trimmed := strings.TrimPrefix(cleanDramaID, "drama-"); trimmed != cleanDramaID && numericIDRegex.MatchString(trimmed) {
		cleanDramaID = trimmed
	} else if !numericIDRegex.MatchString(cleanDramaID) {
		s.seriesMapMu.RLock()
		mapped := s.seriesMap[cleanDramaID]
		s.seriesMapMu.RUnlock()
		if mapped != "" {
			cleanDramaID = mapped
		}
	}
	epNum, _ := strconv.Atoi(epStr)
	if epNum <= 0 {
		epNum = 1
	}

	var streamRes *StreamResult
	var err error
	rawKeyID := strings.TrimSpace(dramaIDStr)
	if rawKeyID != "" {
		if cached, ok := globalTTLCache.Get(rawKeyID, epNum); ok && cached != nil {
			streamRes = cached
		}
	}
	if streamRes == nil && cleanDramaID != "" && cleanDramaID != rawKeyID {
		if cached, ok := globalTTLCache.Get(cleanDramaID, epNum); ok && cached != nil {
			streamRes = cached
		}
	}
	if streamRes == nil {
		if cacheOnly {
			err = fmt.Errorf("cache_miss")
		} else {
			dramaID, parseErr := strconv.ParseInt(cleanDramaID, 10, 64)
			if parseErr == nil && dramaID > 0 {
				streamRes, err = ResolveLocalDramaStream(dramaID, epNum, vid)
			} else {
				err = fmt.Errorf("cache_miss")
			}
		}
	}

	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code":        1,
			"error":       err.Error(),
			"unavailable": errors.Is(err, ErrDramaUnavailable),
		})
		return
	}

	// ⚡ 核心解密对齐 (client-tv MediaCrypto)：若流存在 CENC/SpadeA 内容密钥，自动转换为本地 /stream/cenc 透明解密流
	if streamRes.ContentKeyHex != "" && len(streamRes.Streams) > 0 {
		wrapped := make(map[string]string, len(streamRes.Streams))
		for q, rawU := range streamRes.Streams {
			if strings.HasPrefix(rawU, "http://") || strings.HasPrefix(rawU, "https://") {
				cencU := fmt.Sprintf("/stream/cenc?url=%s&key=%s", url.QueryEscape(rawU), url.QueryEscape(streamRes.ContentKeyHex))
				if bus, ok := streamRes.BackupURLs[q]; ok {
					for _, b := range bus {
						if b != "" && b != rawU {
							cencU += "&bu=" + url.QueryEscape(b)
						}
					}
				}
				wrapped[q] = cencU
			} else {
				wrapped[q] = rawU
			}
		}
		streamRes.Streams = wrapped
	}

	playURL := streamRes.Streams["1080P"]
	if playURL == "" {
		playURL = streamRes.Streams["1080p"]
	}
	if playURL == "" {
		playURL = streamRes.Streams["720P"]
	}
	if playURL == "" {
		playURL = streamRes.Streams["720p"]
	}
	if playURL == "" {
		for _, u := range streamRes.Streams {
			playURL = u
			break
		}
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"code":            0,
		"series_id":       streamRes.SeriesID,
		"episode":         streamRes.Episode,
		"playUrl":         playURL,
		"streams":         streamRes.Streams,
		"codecs":          streamRes.Codecs,
		"backup_urls":     streamRes.BackupURLs,
		"content_key_hex": streamRes.ContentKeyHex,
		"default_quality": streamRes.DefaultQuality,
		"cached":          streamRes.Cached,
	})
}

func (s *LocalStreamServer) handleStreamCacheSet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var payload struct {
		SeriesID      string              `json:"series_id"`
		Episode       int                 `json:"episode"`
		Streams       map[string]string   `json:"streams"`
		Codecs        map[string]string   `json:"codecs"`
		BackupURLs    map[string][]string `json:"backup_urls"`
		ContentKeyHex string              `json:"content_key_hex"`
		TTLSeconds    int                 `json:"ttl_seconds"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&payload); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if payload.SeriesID == "" || len(payload.Streams) == 0 {
		http.Error(w, "missing series_id or streams", http.StatusBadRequest)
		return
	}
	if payload.Episode <= 0 {
		payload.Episode = 1
	}
	ttl := time.Duration(payload.TTLSeconds) * time.Second
	if ttl <= 0 {
		ttl = 2 * time.Hour
	}
	globalTTLCache.SetWithMetadata(payload.SeriesID, payload.Episode, payload.Streams, payload.Codecs, payload.BackupURLs, payload.ContentKeyHex, ttl)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"ok": true,
	})
}

func (s *LocalStreamServer) storeHeadCache(headKey string, decryptedBytes []byte, totalSize int64) {
	if headKey == "" || len(decryptedBytes) == 0 || len(decryptedBytes) > maxHeadCacheChunkBytes {
		return
	}
	cachedCopy := make([]byte, len(decryptedBytes))
	copy(cachedCopy, decryptedBytes)
	s.headCacheMu.Lock()
	defer s.headCacheMu.Unlock()
	if existing, exists := s.headCache[headKey]; exists {
		// Never shrink a larger preloaded 4 MiB buffer with a smaller range read.
		if len(existing.data) >= len(cachedCopy) {
			if existing.totalSize <= 0 && totalSize > 0 {
				existing.totalSize = totalSize
				s.headCache[headKey] = existing
			}
			return
		}
	} else {
		s.headCacheOrder = append(s.headCacheOrder, headKey)
		for len(s.headCacheOrder) > maxHeadCacheEntries {
			oldest := s.headCacheOrder[0]
			s.headCacheOrder = s.headCacheOrder[1:]
			delete(s.headCache, oldest)
		}
	}
	s.headCache[headKey] = cachedHeadChunk{data: cachedCopy, totalSize: totalSize}
}

func (s *LocalStreamServer) fetchCDNRange(targetURL string, start, end int64) ([]byte, int64, error) {
	return s.fetchCDNRangeContext(context.Background(), targetURL, start, end)
}

func (s *LocalStreamServer) fetchCDNRangeContext(ctx context.Context, targetURL string, start, end int64) ([]byte, int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, 0, ctx.Err()
			case <-time.After(120 * time.Millisecond):
			}
		}
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		req, err := http.NewRequestWithContext(ctx, "GET", targetURL, nil)
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")
		if strings.Contains(targetURL, "novelvod.com") || strings.Contains(targetURL, "snssdk.com") {
			req.Header.Set("Referer", "https://novel.snssdk.com/")
		}

		client := s.cdnClient
		policy, station := ctx.Value(theaterCDNPolicyKey{}).(theaterCDNPolicy)
		if station {
			client = policy.client
			if policy.userAgent != "" {
				req.Header.Set("User-Agent", policy.userAgent)
			}
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				return nil, 0, ctx.Err()
			}
			continue
		}
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("CDN returned HTTP %d", resp.StatusCode)
			continue
		}

		var totalSize int64 = -1
		if cr := resp.Header.Get("Content-Range"); cr != "" {
			parts := strings.Split(cr, "/")
			if len(parts) == 2 {
				if t, parseErr := strconv.ParseInt(parts[1], 10, 64); parseErr == nil {
					totalSize = t
				}
			}
		}
		if totalSize == -1 && resp.ContentLength > 0 && resp.StatusCode == http.StatusOK {
			totalSize = resp.ContentLength
		}

		var body io.Reader = resp.Body
		if station {
			body = io.LimitReader(body, end-start+2)
		}
		bodyBytes, readErr := io.ReadAll(body)
		_ = resp.Body.Close()
		if station && !validTheaterCDNRange(resp, start, end, int64(len(bodyBytes))) {
			lastErr = fmt.Errorf("station CDN returned an invalid byte range")
			continue
		}
		if readErr != nil || len(bodyBytes) == 0 {
			if ctx.Err() != nil {
				return nil, 0, ctx.Err()
			}
			if readErr != nil {
				lastErr = readErr
			} else {
				lastErr = fmt.Errorf("CDN returned empty body")
			}
			continue
		}
		return bodyBytes, totalSize, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("CDN fetch failed")
	}
	return nil, 0, lastErr
}

func (s *LocalStreamServer) getOrFetchPreparedMeta(targetURL string, keyBytes []byte, keyHex string) (*PreparedCenc, int64, error) {
	return s.getOrFetchPreparedMetaContext(context.Background(), targetURL, keyBytes, keyHex)
}

func (s *LocalStreamServer) getOrFetchPreparedMetaContext(ctx context.Context, targetURL string, keyBytes []byte, keyHex string) (*PreparedCenc, int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.metaMu.RLock()
	entry, exists := s.preparedMeta[targetURL]
	s.metaMu.RUnlock()
	if exists && entry != nil && entry.prep != nil {
		return entry.prep, entry.totalSize, nil
	}

	s.metaFlightMu.Lock()
	if fl, inFlight := s.metaFlights[targetURL]; inFlight && fl != nil {
		s.metaFlightMu.Unlock()
		fl.wg.Wait()
		return fl.prep, fl.totalSize, fl.err
	}
	fl := &metaFlight{}
	fl.wg.Add(1)
	s.metaFlights[targetURL] = fl
	s.metaFlightMu.Unlock()

	defer func() {
		fl.wg.Done()
		s.metaFlightMu.Lock()
		delete(s.metaFlights, targetURL)
		s.metaFlightMu.Unlock()
	}()

	// 首包只拉 512KB（实测所有 CENC 片源 moov 均在 165KB~287KB 内），足够解出 moov 且可就地填满 headCache
	data, totalSize, err := s.fetchCDNRangeContext(ctx, targetURL, 0, 524287)
	if err != nil || len(data) < 16 {
		if err == nil {
			err = fmt.Errorf("failed reading media header bytes")
		}
		fl.err = err
		return nil, 0, err
	}

	headerEnd, err := FindHeaderEnd(data, totalSize)
	if err != nil {
		fl.err = fmt.Errorf("FindHeaderEnd error: %v", err)
		return nil, 0, fl.err
	}
	if headerEnd > len(data) {
		extraData, extraTotal, hErr := s.fetchCDNRangeContext(ctx, targetURL, 0, int64(headerEnd-1))
		if hErr != nil || len(extraData) < headerEnd {
			if hErr == nil {
				hErr = fmt.Errorf("incomplete moov fetch (%d < %d)", len(extraData), headerEnd)
			}
			fl.err = hErr
			return nil, 0, fl.err
		}
		data = extraData
		if totalSize <= 0 && extraTotal > 0 {
			totalSize = extraTotal
		}
	}

	newPrep, err := PrepareCenc(data[:headerEnd], "")
	if err != nil {
		fl.err = fmt.Errorf("PrepareCenc error: %v", err)
		return nil, 0, fl.err
	}

	s.metaMu.Lock()
	s.preparedMeta[targetURL] = &preparedMetaEntry{prep: newPrep, totalSize: totalSize}
	s.metaMu.Unlock()

	// 就地解密已拿到的首包（<= maxHeadCacheChunkBytes）写入 headCache，紧随其后的首包播放直接 0ms 内存命中
	if len(keyBytes) == 16 && len(data) > 0 {
		headLen := len(data)
		if headLen > maxHeadCacheChunkBytes {
			headLen = maxHeadCacheChunkBytes
		}
		if decHead, decErr := DecryptCencChunk(data[:headLen], 0, keyBytes, newPrep); decErr == nil && len(decHead) > 0 {
			headKey := targetURL + "|" + strings.ToLower(strings.TrimSpace(keyHex))
			s.storeHeadCache(headKey, decHead, totalSize)
		}
	}

	fl.prep = newPrep
	fl.totalSize = totalSize
	return newPrep, totalSize, nil
}

// PreloadCencHead fetches and decrypts up to limitBytes (up to 4 MiB) of a CENC stream into headCache
// so episode switching serves initial playback directly from loopback RAM.
func (s *LocalStreamServer) PreloadCencHead(ctx context.Context, candidates []string, keyHex string, limitBytes int64) (int, error) {
	if s == nil {
		return 0, fmt.Errorf("stream server not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cleanKeyHex := strings.ToLower(strings.TrimSpace(keyHex))
	keyBytes, _ := hex.DecodeString(cleanKeyHex)
	if len(keyBytes) != 16 {
		return 0, fmt.Errorf("invalid 16-byte key parameter")
	}
	if limitBytes <= 0 || limitBytes > maxHeadCacheChunkBytes {
		limitBytes = maxHeadCacheChunkBytes
	}

	var lastErr error
	for _, candURL := range candidates {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		candURL = strings.TrimSpace(candURL)
		if candURL == "" || (!strings.HasPrefix(candURL, "http://") && !strings.HasPrefix(candURL, "https://")) {
			continue
		}
		headKey := candURL + "|" + cleanKeyHex
		s.headCacheMu.RLock()
		hc, ok := s.headCache[headKey]
		s.headCacheMu.RUnlock()
		if ok && len(hc.data) > 0 {
			if int64(len(hc.data)) >= limitBytes || (hc.totalSize > 0 && int64(len(hc.data)) >= hc.totalSize) {
				return len(hc.data), nil
			}
		}

		prep, totalSize, err := s.getOrFetchPreparedMetaContext(ctx, candURL, keyBytes, cleanKeyHex)
		if err != nil {
			lastErr = err
			continue
		}

		targetEnd := limitBytes - 1
		if totalSize > 0 && totalSize-1 < targetEnd {
			targetEnd = totalSize - 1
		}
		wantLen := targetEnd + 1
		s.headCacheMu.RLock()
		hc, ok = s.headCache[headKey]
		s.headCacheMu.RUnlock()
		if ok && int64(len(hc.data)) >= wantLen {
			return len(hc.data), nil
		}

		rawBytes, fetchedTotal, err := s.fetchCDNRangeContext(ctx, candURL, 0, targetEnd)
		if err != nil || len(rawBytes) == 0 {
			if err == nil {
				err = fmt.Errorf("empty range preload")
			}
			lastErr = err
			continue
		}
		if totalSize <= 0 && fetchedTotal > 0 {
			totalSize = fetchedTotal
		}
		decBytes, decErr := DecryptCencChunk(rawBytes, 0, keyBytes, prep)
		if decErr != nil || len(decBytes) == 0 {
			if decErr == nil {
				decErr = fmt.Errorf("empty decrypted preload")
			}
			lastErr = decErr
			continue
		}
		if len(decBytes) > maxHeadCacheChunkBytes {
			decBytes = decBytes[:maxHeadCacheChunkBytes]
		}
		s.storeHeadCache(headKey, decBytes, totalSize)
		return len(decBytes), nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no valid cdn candidate for preload")
	}
	return 0, lastErr
}

func (s *LocalStreamServer) handleStreamPreload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	var payload struct {
		URL   string `json:"url"`
		Bytes int64  `json:"bytes"`
	}
	if r.Method == http.MethodPost && r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&payload)
	}
	if payload.URL == "" {
		payload.URL = r.URL.Query().Get("url")
	}
	if payload.Bytes <= 0 {
		if bs := r.URL.Query().Get("bytes"); bs != "" {
			if n, err := strconv.ParseInt(bs, 10, 64); err == nil && n > 0 {
				payload.Bytes = n
			}
		}
	}
	if payload.Bytes <= 0 || payload.Bytes > maxHeadCacheChunkBytes {
		payload.Bytes = maxHeadCacheChunkBytes
	}

	parsed, err := url.Parse(strings.TrimSpace(payload.URL))
	if err != nil {
		http.Error(w, "invalid url", http.StatusBadRequest)
		return
	}
	q := parsed.Query()
	targetURL := q.Get("url")
	keyHex := q.Get("key")
	if targetURL == "" || keyHex == "" {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ok":     false,
			"reason": "not a cenc stream url",
		})
		return
	}

	candidates := append([]string{targetURL}, q["bu"]...)
	_, pbCtx := s.PlaybackContext()
	preloadCtx, cancel := context.WithTimeout(pbCtx, 12*time.Second)
	defer cancel()

	// Cancel cleanly if client disconnects too.
	go func() {
		select {
		case <-r.Context().Done():
			cancel()
		case <-preloadCtx.Done():
		}
	}()

	cachedBytes, preloadErr := s.PreloadCencHead(preloadCtx, candidates, keyHex, payload.Bytes)
	if preloadErr != nil {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ok":    false,
			"error": preloadErr.Error(),
		})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"ok":    true,
		"bytes": cachedBytes,
	})
}

func parseCencRangeHeader(rangeHeader string, totalSize int64) (int64, int64, bool) {
	trimmed := strings.TrimSpace(rangeHeader)
	if trimmed == "" {
		return 0, func() int64 {
			if totalSize > 0 && 1024*1024-1 >= totalSize {
				return totalSize - 1
			}
			return 1024*1024 - 1
		}(), true
	}
	var start, end int64
	var hasRange bool
	isOpenEnded := false
	if strings.HasPrefix(trimmed, "bytes=") {
		parts := strings.Split(strings.TrimPrefix(trimmed, "bytes="), "-")
		if len(parts) == 2 {
			sv, err1 := strconv.ParseInt(parts[0], 10, 64)
			if err1 == nil {
				start = sv
				hasRange = true
				if parts[1] != "" {
					if ev, err2 := strconv.ParseInt(parts[1], 10, 64); err2 == nil {
						end = ev
					}
				} else {
					end = start + 1024*1024 - 1
					isOpenEnded = true
				}
			}
		}
	}
	if !hasRange || end < start {
		start = 0
		end = 1024*1024 - 1
		isOpenEnded = true
	}
	if totalSize > 0 && end >= totalSize {
		end = totalSize - 1
	}
	return start, end, isOpenEnded
}

func (s *LocalStreamServer) handleCencStream(w http.ResponseWriter, r *http.Request) {
	targetURL := r.URL.Query().Get("url")
	keyHex := r.URL.Query().Get("key")
	if targetURL == "" {
		http.Error(w, "missing url param", http.StatusBadRequest)
		return
	}

	cleanKeyHex := strings.ToLower(strings.TrimSpace(keyHex))
	keyBytes, _ := hex.DecodeString(cleanKeyHex)
	if len(keyBytes) != 16 {
		http.Error(w, "invalid or missing 16-byte key parameter", http.StatusBadRequest)
		return
	}

	rawCandidates := append([]string{targetURL}, r.URL.Query()["bu"]...)
	candidates := make([]string, 0, len(rawCandidates))
	seenCand := make(map[string]struct{}, len(rawCandidates))
	for _, u := range rawCandidates {
		u = strings.TrimSpace(u)
		if u == "" || (!strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://")) {
			continue
		}
		if _, dup := seenCand[u]; dup {
			continue
		}
		seenCand[u] = struct{}{}
		candidates = append(candidates, u)
	}
	if len(candidates) == 0 {
		http.Error(w, "no valid cdn url", http.StatusBadRequest)
		return
	}

	s.serveCencStream(w, r, candidates, keyBytes, cleanKeyHex)
}

func (s *LocalStreamServer) serveCencStream(w http.ResponseWriter, r *http.Request, candidates []string, keyBytes []byte, cleanKeyHex string) {
	rangeHeader := r.Header.Get("Range")
	_, station := r.Context().Value(theaterCDNPolicyKey{}).(theaterCDNPolicy)
	var lastErr error

	for idx, candURL := range candidates {
		prep, totalSize, err := s.getOrFetchPreparedMetaContext(r.Context(), candURL, keyBytes, cleanKeyHex)
		if err != nil {
			if r.Context().Err() != nil {
				return
			}
			lastErr = err
			if !station {
				log.Printf("⚠️ [CENC Stream] candidate %d/%d prepare failed: %v", idx+1, len(candidates), err)
			}
			continue
		}

		start, end, isOpenEnded := parseCencRangeHeader(rangeHeader, totalSize)
		if station && (start < 0 || end < start || end-start >= 8<<20) {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		headKey := candURL + "|" + cleanKeyHex
		if !station && start >= 0 && start < maxHeadCacheChunkBytes {
			s.headCacheMu.RLock()
			hc, ok := s.headCache[headKey]
			s.headCacheMu.RUnlock()
			if ok && start < int64(len(hc.data)) && (isOpenEnded || int64(len(hc.data)) > end) {
				sliceEnd := end + 1
				if isOpenEnded || sliceEnd > int64(len(hc.data)) {
					sliceEnd = int64(len(hc.data))
				}
				part := hc.data[start:sliceEnd]
				actualEnd := start + int64(len(part)) - 1
				w.Header().Set("Content-Type", "video/mp4")
				w.Header().Set("Accept-Ranges", "bytes")
				w.Header().Set("Access-Control-Allow-Origin", "*")
				if hc.totalSize > 0 {
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, actualEnd, hc.totalSize))
				} else {
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/*", start, actualEnd))
				}
				w.Header().Set("Content-Length", strconv.Itoa(len(part)))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(part)
				return
			}
		}

		rawBytes, fetchedTotal, err := s.fetchCDNRangeContext(r.Context(), candURL, start, end)
		if err != nil {
			if r.Context().Err() != nil {
				return
			}
			lastErr = err
			if !station {
				log.Printf("⚠️ [CENC Stream] candidate %d/%d fetch range failed: %v", idx+1, len(candidates), err)
			}
			continue
		}
		if totalSize <= 0 && fetchedTotal > 0 {
			totalSize = fetchedTotal
		}

		decryptedBytes, err := DecryptCencChunk(rawBytes, start, keyBytes, prep)
		if err != nil {
			lastErr = err
			if !station {
				log.Printf("⚠️ [CENC Stream] candidate %d/%d DecryptCencChunk error: %v", idx+1, len(candidates), err)
			}
			continue
		}

		if !station && start == 0 {
			s.storeHeadCache(headKey, decryptedBytes, totalSize)
		}

		actualEnd := start + int64(len(decryptedBytes)) - 1
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Accept-Ranges", "bytes")
		if !station {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		if totalSize > 0 {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, actualEnd, totalSize))
		} else {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/*", start, actualEnd))
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(decryptedBytes)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.Copy(w, bytes.NewReader(decryptedBytes))
		return
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("all CDN candidates failed")
	}
	if station {
		http.Error(w, "station media unavailable", http.StatusBadGateway)
		return
	}
	log.Printf("❌ [CENC Stream] all %d candidates failed: %v", len(candidates), lastErr)
	http.Error(w, lastErr.Error(), http.StatusBadGateway)
}

const theaterHTMLTemplate = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width,initial-scale=1" />
  <title>__TITLE__ - 闪播影视</title>
  <script src="/rules/engine-rules.js"></script>
  <style>
    * { margin: 0; padding: 0; box-sizing: border-box; }
    html, body { width: 100%; height: 100%; background: #070709; overflow: hidden; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif; user-select: none; }
    .player-container { position: relative; width: 100%; height: 100%; display: flex; align-items: center; justify-content: center; background: #000; overflow: hidden; }
    .ambient-backdrop { position: absolute; inset: -15%; width: 130%; height: 130%; object-fit: cover; filter: blur(52px) saturate(1.8) brightness(0.62); transform: translateZ(0); opacity: 0; transition: opacity 0.8s ease; pointer-events: none; z-index: 0; }
    .ambient-backdrop.active { opacity: 0.88; }
    video { position: relative; width: 100%; height: 100%; object-fit: contain; outline: none; z-index: 1; }
    #hevc-canvas { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: contain; pointer-events: none; z-index: 3; display: none; }
    .unmute-chip { position: absolute; top: 12px; right: 14px; background: rgba(234,179,8,0.92); color: #111; font-size: 12px; font-weight: 600; padding: 5px 12px; border-radius: 999px; z-index: 15; cursor: pointer; display: none; border: none; box-shadow: 0 4px 14px rgba(234,179,8,0.35); }
    .loading-overlay { position: absolute; inset: 0; display: none; flex-direction: column; align-items: center; justify-content: center; background: rgba(7,7,9,0.45); color: #cbd5e1; font-size: 13px; z-index: 20; opacity: 0; transition: opacity 0.2s; padding: 24px; text-align: center; pointer-events: none; }
    .loading-spinner { width: 28px; height: 28px; border: 2.5px solid rgba(255,255,255,0.16); border-top-color: #22c55e; border-radius: 50%; animation: spin 0.75s linear infinite; }
    .loading-text { margin-top: 10px; }
    .loading-text:empty { display: none; }
    @keyframes spin { to { transform: rotate(360deg); } }

    .feedback-badge { position: absolute; top: 50%; left: 50%; transform: translate(-50%, -50%) scale(0.68); background: rgba(15,18,25,0.85); border: 1px solid rgba(255,255,255,0.18); color: #fff; font-size: 28px; font-weight: 700; width: 68px; height: 68px; border-radius: 50%; display: flex; align-items: center; justify-content: center; box-shadow: 0 10px 32px rgba(0,0,0,0.6); backdrop-filter: blur(16px); -webkit-backdrop-filter: blur(16px); pointer-events: none; opacity: 0; z-index: 25; transition: opacity 0.22s cubic-bezier(0.16,1,0.3,1), transform 0.22s cubic-bezier(0.16,1,0.3,1); }
    .feedback-badge.active { opacity: 1; transform: translate(-50%, -50%) scale(1); }
    .feedback-badge.text-mode { width: auto; height: auto; border-radius: 12px; padding: 9px 18px; font-size: 14px; letter-spacing: 0.3px; }
    .boost-indicator { position: absolute; top: 18px; left: 50%; transform: translateX(-50%) translateY(-10px); background: linear-gradient(135deg, rgba(34,197,94,0.92), rgba(22,163,74,0.92)); color: #fff; font-size: 12px; font-weight: 700; padding: 5px 14px; border-radius: 999px; box-shadow: 0 4px 18px rgba(34,197,94,0.45); backdrop-filter: blur(10px); -webkit-backdrop-filter: blur(10px); pointer-events: none; opacity: 0; z-index: 25; transition: opacity 0.2s, transform 0.2s cubic-bezier(0.16,1,0.3,1); letter-spacing: 0.6px; }
    .boost-indicator.active { opacity: 1; transform: translateX(-50%) translateY(0); }

    .player-controls { position: absolute; left: 14px; right: 14px; bottom: 14px; padding: 8px 14px 10px; background: rgba(15,18,25,0.78); backdrop-filter: blur(20px) saturate(1.4); -webkit-backdrop-filter: blur(20px) saturate(1.4); border: 1px solid rgba(255,255,255,0.12); border-radius: 14px; box-shadow: 0 10px 30px rgba(0,0,0,0.5), inset 0 1px 0 rgba(255,255,255,0.1); display: flex; flex-direction: column; gap: 6px; z-index: 14; opacity: 1; transform: translateY(0); transition: opacity 0.26s cubic-bezier(0.16,1,0.3,1), transform 0.26s cubic-bezier(0.16,1,0.3,1); color: #f8fafc; }
    .player-container.controls-hidden .player-controls { opacity: 0; transform: translateY(10px); pointer-events: none; }
    .progress-row { width: 100%; display: flex; align-items: center; padding: 4px 0; position: relative; }
    .progress-bar-wrapper { position: relative; width: 100%; height: 5px; border-radius: 999px; background: rgba(255,255,255,0.16); cursor: pointer; transition: height 0.14s ease; display: flex; align-items: center; }
    .progress-row:hover .progress-bar-wrapper { height: 7px; }
    .progress-buffer { position: absolute; left: 0; top: 0; bottom: 0; width: 0%; background: rgba(255,255,255,0.32); border-radius: 999px; pointer-events: none; transition: width 0.2s ease; }
    .progress-played { position: absolute; left: 0; top: 0; bottom: 0; width: 0%; background: linear-gradient(90deg, #22c55e, #4ade80); border-radius: 999px; pointer-events: none; }
    .seek-slider { position: absolute; inset: 0; width: 100%; height: 100%; opacity: 0; cursor: pointer; margin: 0; z-index: 2; }
    .seek-tooltip { position: absolute; bottom: calc(100% + 8px); left: 0; transform: translateX(-50%); background: rgba(18,20,26,0.92); color: #fff; font-size: 11px; font-variant-numeric: tabular-nums; padding: 2px 7px; border-radius: 4px; border: 1px solid rgba(255,255,255,0.15); pointer-events: none; opacity: 0; transition: opacity 0.15s; white-space: nowrap; z-index: 20; box-shadow: 0 4px 12px rgba(0,0,0,0.4); }
    .progress-row:hover .seek-tooltip.active { opacity: 1; }

    .ctrl-bar-row { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
    .ctrl-group { display: flex; align-items: center; gap: 6px; }
    .ctrl-btn { background: rgba(255,255,255,0.08); color: #f1f5f9; border: 1px solid rgba(255,255,255,0.12); border-radius: 7px; padding: 5px 10px; font-size: 12px; font-weight: 500; cursor: pointer; line-height: 1.25; white-space: nowrap; transition: background 0.16s, border-color 0.16s, color 0.16s, transform 0.1s; }
    .ctrl-btn:hover { background: rgba(255,255,255,0.18); border-color: rgba(255,255,255,0.22); color: #fff; }
    .ctrl-btn:active { transform: scale(0.96); }
    .ctrl-btn.primary { background: linear-gradient(135deg, #22c55e, #16a34a); border-color: rgba(34,197,94,0.6); color: #fff; font-weight: 600; min-width: 36px; box-shadow: 0 2px 10px rgba(34,197,94,0.35); }
    .ctrl-btn.primary:hover { background: linear-gradient(135deg, #4ade80, #16a34a); box-shadow: 0 4px 14px rgba(34,197,94,0.5); }
    .ctrl-btn.icon-only { padding: 4px 7px; min-width: 28px; text-align: center; }
    .ctrl-btn.active-pill { border-color: rgba(34,197,94,0.7); color: #4ade80; }
    .time-label { font-size: 11.5px; font-variant-numeric: tabular-nums; color: #cbd5e1; white-space: nowrap; margin-left: 2px; }

    .menu-anchor { position: relative; }
    .ctrl-menu { position: absolute; bottom: calc(100% + 8px); right: 0; min-width: 94px; background: rgba(18,20,26,0.95); border: 1px solid rgba(255,255,255,0.16); border-radius: 8px; padding: 5px; display: none; flex-direction: column; gap: 2px; box-shadow: 0 8px 24px rgba(0,0,0,0.6); backdrop-filter: blur(12px); -webkit-backdrop-filter: blur(12px); z-index: 30; }
    .ctrl-menu.open { display: flex; }
    .ctrl-menu-item { background: transparent; color: #e2e8f0; border: none; border-radius: 5px; padding: 5px 10px; font-size: 12px; text-align: center; cursor: pointer; white-space: nowrap; display: flex; align-items: center; justify-content: space-between; gap: 8px; }
    .ctrl-menu-item:hover { background: rgba(255,255,255,0.12); color: #fff; }
    .ctrl-menu-item.active { color: #22c55e; font-weight: 700; background: rgba(34,197,94,0.14); }
    .ctrl-menu-note { padding: 4px 8px 2px; font-size: 10.5px; line-height: 1.35; color: #94a3b8; white-space: nowrap; border-top: 1px solid rgba(255,255,255,0.08); margin-top: 2px; }
    .codec-tag { font-size: 10px; opacity: 0.65; }

    @media (max-width: 440px) {
      .player-controls { left: 8px; right: 8px; bottom: 8px; padding: 6px 10px 8px; border-radius: 10px; gap: 4px; }
      .ctrl-bar-row { gap: 4px; }
      .ctrl-group { gap: 4px; }
      .ctrl-btn { padding: 3px 6px; font-size: 11px; }
      .ctrl-btn.icon-only { padding: 3px 5px; min-width: 24px; }
      .time-label { font-size: 10.5px; }
    }
  </style>
</head>
<body>
  <div id="stage" class="player-container">
    <canvas id="ambient-canvas" class="ambient-backdrop"></canvas>
    <button id="unmute-btn" class="unmute-chip">🔇 点击开启声音</button>
    <div id="feedback-badge" class="feedback-badge"></div>
    <div id="boost-indicator" class="boost-indicator">⚡ 2.0X 极速快进中</div>
    <div id="loader" class="loading-overlay">
      <div class="loading-spinner"></div>
      <div id="load-text" class="loading-text"></div>
    </div>
    <video id="v0" autoplay playsinline preload="auto" crossorigin="anonymous" style="position:absolute;inset:0;width:100%;height:100%;object-fit:contain;z-index:2;opacity:1;transition:opacity 0.14s ease-out;"></video>
    <video id="v1" playsinline preload="auto" crossorigin="anonymous" style="position:absolute;inset:0;width:100%;height:100%;object-fit:contain;z-index:1;opacity:0.001;pointer-events:none;transition:opacity 0.14s ease-out;"></video>
    <canvas id="hevc-canvas"></canvas>
    <canvas id="snapshot-canvas" style="position:absolute;inset:0;width:100%;height:100%;object-fit:contain;pointer-events:none;z-index:10;opacity:0;display:none;filter:brightness(1) blur(0px);transition:opacity 0.2s cubic-bezier(0.16,1,0.3,1),filter 0.16s ease-out;"></canvas>
    <div id="player-controls" class="player-controls">
      <div class="progress-row">
        <div class="progress-bar-wrapper" id="progress-wrapper">
          <div class="progress-buffer" id="progress-buffer"></div>
          <div class="progress-played" id="progress-played"></div>
          <input id="seek-bar" class="seek-slider" type="range" min="0" max="100" step="0.05" value="0" />
          <div class="seek-tooltip" id="seek-tooltip">00:00</div>
        </div>
      </div>
      <div class="ctrl-bar-row">
        <div class="ctrl-group">
          <button id="btn-prev" class="ctrl-btn icon-only" title="上一集 (↑ / 滚轮上滑)">⏮</button>
          <button id="btn-play" class="ctrl-btn primary" title="播放/暂停 (Space)">⏸</button>
          <button id="btn-next" class="ctrl-btn icon-only" title="下一集 (↓ / 滚轮下滑)">⏭</button>
          <span id="time-label" class="time-label">00:00 / 00:00</span>
        </div>
        <div class="ctrl-group">
          <div class="menu-anchor">
            <button id="btn-speed" class="ctrl-btn" title="播放倍速 (数字键 1-4)">倍速</button>
            <div id="speed-menu" class="ctrl-menu"></div>
          </div>
          <div class="menu-anchor">
            <button id="btn-quality" class="ctrl-btn active-pill" title="切换清晰度">1080P</button>
            <div id="quality-menu" class="ctrl-menu"></div>
          </div>
          <button id="btn-mute" class="ctrl-btn icon-only" title="静音/取消静音 (M)">🔊</button>
          <button id="btn-fs" class="ctrl-btn icon-only" title="全屏 (F / 双击)">⛶</button>
        </div>
      </div>
    </div>
  </div>
  <script>
    const dramaId = __DRAMA_ID_JSON__;
    const seriesTitle = __SERIES_TITLE_JSON__ || '';
    let epNum = parseInt(__EP_NUM_JSON__ || "1", 10) || 1;
    const initialBoot = __INITIAL_BOOT_JSON__ || {};
    let initialPreloadedStream = __PRELOADED_STREAM_JSON__ || null;
    const playbackParams = new URLSearchParams(location.search);
    let playbackToken = playbackParams.get('playback_token') || '';
    const requestedSecond = Number(playbackParams.get('resume_second'));
    let initialResumeSecond = Number.isFinite(requestedSecond) && requestedSecond > 0 && requestedSecond <= 86400 ? requestedSecond : 0;
    let stationPlaybackTicket = __STATION_PLAYBACK_TICKET__ || '';
    let stationPlayback = null;
    let directPlayback = null;
    let alternateRouteTried = false;

    // 最后一帧画面防闪烁定格层逻辑 (消除黑屏与白屏)
    const snapshotCanvas = document.getElementById('snapshot-canvas');
    function captureCurrentFrameToSnapshot() {
      try {
        if (!snapshotCanvas) return;
        let srcEl = null;
        if (typeof wasmActive !== 'undefined' && wasmActive && typeof canvas !== 'undefined' && canvas && canvas.width > 0) {
          srcEl = canvas;
        } else if (typeof video !== 'undefined' && video && video.videoWidth > 0) {
          srcEl = video;
        }
        if (srcEl) {
          snapshotCanvas.width = srcEl.videoWidth || srcEl.width || 720;
          snapshotCanvas.height = srcEl.videoHeight || srcEl.height || 1280;
          const sctx = snapshotCanvas.getContext('2d');
          if (sctx) {
            sctx.drawImage(srcEl, 0, 0, snapshotCanvas.width, snapshotCanvas.height);
            snapshotCanvas.style.filter = 'brightness(1) blur(0px)';
            snapshotCanvas.style.opacity = '1';
            snapshotCanvas.style.display = 'block';
            requestAnimationFrame(() => {
              if (snapshotCanvas.style.display === 'block' && snapshotCanvas.style.opacity === '1') {
                snapshotCanvas.style.filter = 'brightness(0.55) blur(6px)';
              }
            });
          }
        }
      } catch (_) {}
    }

    function fadeOutSnapshot() {
      if (!snapshotCanvas) return;
      snapshotCanvas.style.opacity = '0';
      setTimeout(() => {
        if (snapshotCanvas.style.opacity === '0') {
          snapshotCanvas.style.display = 'none';
          snapshotCanvas.style.filter = 'brightness(1) blur(0px)';
        }
      }, 220);
    }

    function stationStream() {
      if (!stationPlaybackTicket) return Promise.resolve(null);
      if (!stationPlayback) {
        stationPlayback = fetch('/stream/station-playback?ticket=' + encodeURIComponent(stationPlaybackTicket), {cache: 'no-store'})
          .then(response => response.ok ? response.json() : null)
          .then(result => result && result.code === 0 && result.stationGateway ? result : null)
          .catch(() => null);
      }
      return stationPlayback;
    }

    async function resolvePlaybackRoutes() {
      // 1. 0ms 优先检查本地内存缓存 (已预热完成直接秒出，不碰外网和云端网关)
      try {
        const cData = await fetchJsonSafe('/stream/resolve?drama_id=' + encodeURIComponent(dramaId) + '&ep=' + epNum + '&cache_only=1');
        if (cData && cData.code === 0 && cData.streams && Object.keys(cData.streams).length > 0) {
          const filtered = filterCompatibleStreams(cData);
          if (Object.keys(filtered.streams).length > 0) {
            return filtered;
          }
        }
      } catch (_) {}

      // 2. 本地未命中（冷启动或跳集）：启动本地与云端 Station 网关的真双轨竞态 (谁先出流谁胜出)
      const directPromise = resolveEpisodeStreams();
      directPlayback = directPromise.catch(() => null);

      const isStationDrama = String(dramaId || '').startsWith('drama-');
      if (!stationPlaybackTicket && !isStationDrama) return directPromise;

      const remote = (async () => {
        if (!stationPlaybackTicket && isStationDrama) {
          try {
            const tData = await fetchJsonSafe('/stream/station-ticket?drama_id=' + encodeURIComponent(dramaId) + '&ep=' + epNum);
            if (tData && tData.ticket) {
              stationPlaybackTicket = tData.ticket;
            }
          } catch (_) {}
        }
        if (!stationPlaybackTicket) throw new Error('Station 播放网关暂不可用');
        const result = await stationStream();
        if (!result) throw new Error('Station 播放网关暂不可用');
        return result;
      })();

      return Promise.any([directPromise, remote]).catch(error => {
        throw error.errors && error.errors[0] ? error.errors[0] : error;
      });
    }
    const stageEl = document.getElementById('stage');
    const videoSlots = [document.getElementById('v0'), document.getElementById('v1')];
    let activeSlotIdx = 0;
    let video = videoSlots[0];
    function getBgSlot() { return videoSlots[1 - activeSlotIdx]; }
    const canvas = document.getElementById('hevc-canvas');
    const loader = document.getElementById('loader');
    const loadText = document.getElementById('load-text');
    const unmuteBtn = document.getElementById('unmute-btn');
    const playerControls = document.getElementById('player-controls');
    const btnPrev = document.getElementById('btn-prev');
    const btnPlay = document.getElementById('btn-play');
    const btnNext = document.getElementById('btn-next');
    const seekBar = document.getElementById('seek-bar');
    const timeLabel = document.getElementById('time-label');
    const btnSpeed = document.getElementById('btn-speed');
    const speedMenu = document.getElementById('speed-menu');
    const btnQuality = document.getElementById('btn-quality');
    const qualityMenu = document.getElementById('quality-menu');
    const btnMute = document.getElementById('btn-mute');
    const btnFs = document.getElementById('btn-fs');
    const ambientCanvas = document.getElementById('ambient-canvas');
    const feedbackBadge = document.getElementById('feedback-badge');
    const boostIndicator = document.getElementById('boost-indicator');
    const progressWrapper = document.getElementById('progress-wrapper');
    const progressBuffer = document.getElementById('progress-buffer');
    const progressPlayed = document.getElementById('progress-played');
    const seekTooltip = document.getElementById('seek-tooltip');

    let ambientCtx = null;
    if (ambientCanvas) {
      ambientCanvas.width = 64;
      ambientCanvas.height = 36;
      ambientCtx = ambientCanvas.getContext('2d', { alpha: false, willReadFrequently: false });
    }
    function updateAmbientGlow() {
      if (!ambientCtx) return;
      try {
        if (wasmActive && canvas && canvas.style.display !== 'none' && canvas.width > 0) {
          ambientCtx.drawImage(canvas, 0, 0, 64, 36);
          ambientCanvas.classList.add('active');
        } else if (video && video.readyState >= 2 && video.videoWidth > 0) {
          ambientCtx.drawImage(video, 0, 0, 64, 36);
          ambientCanvas.classList.add('active');
        }
      } catch (_) {}
    }
    setInterval(() => {
      if (!video.paused || wasmActive) {
        updateAmbientGlow();
      }
    }, 140);

    let feedbackTimer = null;
    function showFeedback(content, isText = false) {
      if (!feedbackBadge) return;
      if (feedbackTimer) clearTimeout(feedbackTimer);
      feedbackBadge.textContent = content;
      feedbackBadge.classList.toggle('text-mode', isText);
      feedbackBadge.classList.add('active');
      feedbackTimer = setTimeout(() => {
        feedbackBadge.classList.remove('active');
      }, 650);
    }

    const SPEED_OPTIONS = [2.0, 1.5, 1.25, 1.0, 0.75, 0.5];
    let currentPlaybackRate = 1.0;
    try {
      const savedRate = parseFloat(localStorage.getItem('fm_playback_rate') || '1');
      if (SPEED_OPTIONS.includes(savedRate)) {
        currentPlaybackRate = savedRate;
      }
    } catch (_) {}

    let activeWorker = null;
    let warmupWorker = null;
    let glRenderer = null;
    let wasmActive = false;
    let wasmFrameQueue = [];
    let currentRenderedPts = -1;
    let frameDrawCount = 0;
    let rafId = null;
    let nativeUiTimer = null;
    let isSeekingSlider = false;
    let firstFrameDrawn = false;
    let currentStreamResult = null;
    let activeQuality = '1080P';
    let activeSeekSeq = 0;
    let needSeekSnapFrame = false;
    let pipelineGen = 0;
    let idleHideTimer = null;
    let clickToggleTimer = null;
    let progressSequence = 0;
    let lastProgressAt = 0;

    window.__fmDramaState = function() {
      if (!playbackToken || !firstFrameDrawn || video.seeking || !Number.isFinite(video.currentTime)) return '';
      return JSON.stringify({
        token: playbackToken, sequence: ++progressSequence, second: video.currentTime, ended: video.ended
      });
    };

    function reportDramaProgress(immediate) {
      const now = Date.now();
      if (!immediate && now - lastProgressAt < 1000) return;
      const state = window.__fmDramaState();
      if (state) {
        lastProgressAt = now;
        document.title = 'mygo:drama-state:' + state;
      }
    }

    let prewarmSlotState = { ep: 0, slotIdx: -1, res: null, pickedQuality: '', ready: false, loading: false, timer: null, onCanPlay: null, slotEl: null };

    function resetPrewarmSlot() {
      if (prewarmSlotState.timer) {
        clearTimeout(prewarmSlotState.timer);
        prewarmSlotState.timer = null;
      }
      if (prewarmSlotState.slotEl && prewarmSlotState.onCanPlay) {
        try {
          prewarmSlotState.slotEl.removeEventListener('loadeddata', prewarmSlotState.onCanPlay);
          prewarmSlotState.slotEl.removeEventListener('canplay', prewarmSlotState.onCanPlay);
        } catch (_) {}
      }
      prewarmSlotState.ep = 0;
      prewarmSlotState.slotIdx = -1;
      prewarmSlotState.res = null;
      prewarmSlotState.pickedQuality = '';
      prewarmSlotState.ready = false;
      prewarmSlotState.loading = false;
      prewarmSlotState.onCanPlay = null;
      prewarmSlotState.slotEl = null;
    }

    function scheduleNextEpisodePredecode(targetEp) {
      if (!targetEp || targetEp <= 0) return;
      if (prewarmSlotState.ep === targetEp && (prewarmSlotState.ready || prewarmSlotState.loading)) return;
      resetPrewarmSlot();
      const scheduledEp = targetEp;
      prewarmSlotState.timer = setTimeout(async () => {
        prewarmSlotState.timer = null;
        if (epNum + 1 !== scheduledEp) return;
        const bgSlotIdx = 1 - activeSlotIdx;
        const bgSlot = videoSlots[bgSlotIdx];
        if (!bgSlot) return;

        prewarmSlotState.ep = scheduledEp;
        prewarmSlotState.slotIdx = bgSlotIdx;
        prewarmSlotState.loading = true;
        prewarmSlotState.ready = false;

        try {
          let res = null;
          try {
            const cData = await fetchJsonSafe('/stream/resolve?drama_id=' + encodeURIComponent(dramaId) + '&ep=' + scheduledEp + '&cache_only=1');
            if (cData && cData.code === 0 && cData.streams && Object.keys(cData.streams).length > 0) {
              const filtered = filterCompatibleStreams(cData);
              if (Object.keys(filtered.streams).length > 0) res = filtered;
            }
          } catch (_) {}

          if (!res) {
            try {
              const nData = await fetchJsonSafe('/stream/resolve?drama_id=' + encodeURIComponent(dramaId) + '&ep=' + scheduledEp);
              if (nData && nData.code === 0 && nData.streams && Object.keys(nData.streams).length > 0) {
                const filtered = filterCompatibleStreams(nData);
                if (Object.keys(filtered.streams).length > 0) res = filtered;
              }
            } catch (_) {}
          }

          if (!res && String(dramaId || '').startsWith('drama-')) {
            try {
              const tData = await fetchJsonSafe('/stream/station-ticket?drama_id=' + encodeURIComponent(dramaId) + '&ep=' + scheduledEp);
              if (tData && tData.ticket) {
                const sData = await fetch('/stream/station-playback?ticket=' + encodeURIComponent(tData.ticket), { cache: 'no-store' })
                  .then(r => r.ok ? r.json() : null).catch(() => null);
                if (sData && sData.code === 0 && sData.stationGateway) res = sData;
              }
            } catch (_) {}
          }

          if (!res) {
            try {
              res = await resolveEpisodeStreams(scheduledEp);
            } catch (_) {}
          }

          if (epNum + 1 !== scheduledEp || prewarmSlotState.ep !== scheduledEp || bgSlot === video) {
            prewarmSlotState.loading = false;
            return;
          }
          if (!res || !res.streams || Object.keys(res.streams).length === 0) {
            prewarmSlotState.loading = false;
            return;
          }

          const h264Key = hasH264Stream(res);
          const hasNativeHevc = supportsNativeHevc();
          const canNative = !!(h264Key || hasNativeHevc);
          if (!canNative) {
            prewarmSlotState.loading = false;
            return;
          }
          let preferredQ = '';
          try { preferredQ = localStorage.getItem('fm_preferred_quality') || ''; } catch (_) {}
          const safePrefQ = hasNativeHevc ? preferredQ : '';
          const picked = pickNativeStream(res, h264Key, [], safePrefQ);
          if (!picked || !picked.url) {
            prewarmSlotState.loading = false;
            return;
          }

          prewarmSlotState.res = res;
          prewarmSlotState.pickedQuality = picked.quality;

          let preWakeTried = false;
          const onPreCanPlay = () => {
            if (bgSlot === video || prewarmSlotState.ep !== scheduledEp || prewarmSlotState.slotIdx !== bgSlotIdx) {
              bgSlot.removeEventListener('loadeddata', onPreCanPlay);
              bgSlot.removeEventListener('canplay', onPreCanPlay);
              return;
            }
            if (bgSlot.videoWidth > 0 && bgSlot.readyState >= 2) {
              bgSlot.removeEventListener('loadeddata', onPreCanPlay);
              bgSlot.removeEventListener('canplay', onPreCanPlay);
              bgSlot.pause();
              if (bgSlot.currentTime > 0.05) {
                try { bgSlot.currentTime = 0; } catch (_) {}
              }
              prewarmSlotState.ready = true;
              prewarmSlotState.loading = false;
            } else if (!preWakeTried && bgSlot.readyState >= 2) {
              preWakeTried = true;
              // 静音唤醒一次解码器以出第一帧宽高等纹理信息
              bgSlot.play().then(() => {
                if (bgSlot !== video && prewarmSlotState.ep === scheduledEp) {
                  bgSlot.pause();
                  if (bgSlot.currentTime > 0.05) {
                    try { bgSlot.currentTime = 0; } catch (_) {}
                  }
                  if (bgSlot.videoWidth > 0) {
                    bgSlot.removeEventListener('loadeddata', onPreCanPlay);
                    bgSlot.removeEventListener('canplay', onPreCanPlay);
                    prewarmSlotState.ready = true;
                    prewarmSlotState.loading = false;
                  }
                }
              }).catch(() => {});
            }
          };
          prewarmSlotState.slotEl = bgSlot;
          prewarmSlotState.onCanPlay = onPreCanPlay;
          bgSlot.addEventListener('loadeddata', onPreCanPlay);
          bgSlot.addEventListener('canplay', onPreCanPlay);
          bgSlot.style.opacity = '0.001';
          bgSlot.muted = true;
          bgSlot.autoplay = false;
          bgSlot.preload = 'auto';
          bgSlot.src = picked.url;
          bgSlot.load();
        } catch (_) {
          prewarmSlotState.loading = false;
        }
      }, 350);
    }

    let switchGen = 0;
    async function playEpisodeSeamless(targetEp, newToken, newTicket) {
      if (!targetEp || targetEp <= 0 || targetEp === epNum) return;
      const mySwitchGen = ++switchGen;
      episodeEndTriggered = true;
      initialPreloadedStream = null;

      hideLoader();
      if (loaderRevealTimer) {
        clearTimeout(loaderRevealTimer);
        loaderRevealTimer = null;
      }
      loader.style.opacity = '0';
      loader.style.display = 'none';

      // 检查是否命中后台预解码好的就绪槽位 (<16ms 零黑屏瞬间切换)
      const bgIdx = 1 - activeSlotIdx;
      const bgSlot = videoSlots[bgIdx];
      const hitPrewarm = !wasmActive && prewarmSlotState.ready && prewarmSlotState.ep === targetEp &&
        prewarmSlotState.slotIdx === bgIdx && bgSlot && bgSlot.readyState >= 2 && bgSlot.videoWidth > 0;

      if (hitPrewarm) {
        const oldVideo = video;
        const prevMuted = oldVideo.muted;
        const prevVolume = oldVideo.volume;

        epNum = targetEp;
        if (newToken) playbackToken = newToken;
        stationPlaybackTicket = newTicket || '';
        stationPlayback = null;
        directPlayback = null;
        alternateRouteTried = false;
        currentStreamResult = prewarmSlotState.res;
        activeQuality = prewarmSlotState.pickedQuality;

        stopActivePipelines();
        pipelineGen++;

        activeSlotIdx = bgIdx;
        video = bgSlot;

        bgSlot.muted = prevMuted;
        bgSlot.volume = prevVolume;
        try { bgSlot.playbackRate = currentPlaybackRate; } catch (_) {}
        oldVideo.pause();
        oldVideo.muted = true;
        oldVideo.style.pointerEvents = 'none';

        firstFrameDrawn = true;
        episodeEndTriggered = false;
        currentRenderedPts = 0;
        frameDrawCount = 0;
        if (snapshotCanvas) {
          snapshotCanvas.style.opacity = '0';
          snapshotCanvas.style.display = 'none';
        }

        renderQualityMenu(currentStreamResult);
        syncControlsUI();
        document.title = 'mygo:drama-switched:' + epNum + ':' + Date.now();
        startAudioPlaybackWithAutoplayFallback(true);

        requestAnimationFrame(() => {
          if (video === bgSlot) {
            bgSlot.style.zIndex = '2';
            bgSlot.style.opacity = '1';
            bgSlot.style.pointerEvents = 'auto';
            oldVideo.style.zIndex = '1';
          }
        });
        setTimeout(() => {
          if (oldVideo !== video && !prewarmSlotState.loading && !prewarmSlotState.ready) {
            oldVideo.style.opacity = '0.001';
            oldVideo.removeAttribute('src');
            oldVideo.load();
          } else if (oldVideo !== video) {
            oldVideo.style.opacity = '0.001';
          }
        }, 160);

        const activeGen = pipelineGen;
        nativeUiTimer = setInterval(() => {
          if (activeGen === pipelineGen && !wasmActive) syncControlsUI();
        }, 250);

        resetPrewarmSlot();
        scheduleNextEpisodesPrefetch(true);
        scheduleNextEpisodePredecode(epNum + 1);
        return;
      }

      // 未命中预解码（如跨集跳选），走 snapshot-canvas 定格上一帧 + 进度条瞬间归零 + 异步出流兜底
      resetPrewarmSlot();
      captureCurrentFrameToSnapshot();
      if (seekBar) seekBar.value = 0;
      if (progressPlayed) progressPlayed.style.width = '0%';
      if (progressBuffer) progressBuffer.style.width = '0%';
      if (timeLabel) timeLabel.textContent = '00:00 / 00:00';

      epNum = targetEp;
      if (newToken) playbackToken = newToken;
      stationPlaybackTicket = newTicket || '';
      stationPlayback = null;
      directPlayback = null;
      alternateRouteTried = false;
      firstFrameDrawn = false;
      currentRenderedPts = 0;
      frameDrawCount = 0;

      document.title = 'mygo:drama-switched:' + epNum + ':' + Date.now();

      if (video) {
        video.pause();
      }
      stopActivePipelines();

      let preferredQ = '';
      try { preferredQ = localStorage.getItem('fm_preferred_quality') || ''; } catch (_) {}
      const playbackOptions = { resumeTimeSec: 0, autoResume: true };

      try {
        const res = await resolvePlaybackRoutes();
        if (mySwitchGen !== switchGen) return;
        if (!res || !res.streams || Object.keys(res.streams).length === 0) {
          throw new Error('未获取到有效播放流');
        }
        launchResolvedStream(res, preferredQ, false, playbackOptions);
        if (res.stationGateway && directPlayback) {
          directPlayback.then(directRes => {
            if (mySwitchGen !== switchGen) return;
            if (directRes && directRes.streams && Object.keys(directRes.streams).length > 0 && !firstFrameDrawn) {
              launchResolvedStream(directRes, preferredQ, false, playbackOptions);
            }
          }).catch(() => {});
        }
      } catch (err) {
        if (mySwitchGen !== switchGen) return;
        console.warn('Seamless switch error for ep ' + epNum + ':', err);
        showFatalError('第 ' + epNum + ' 集加载失败: ' + (err && err.message ? err.message : String(err)));
      }
    }

    window.__fmPlayEpisode = function(ep, newToken, newTicket) {
      if (typeof ep === 'number' && ep > 0) {
        playEpisodeSeamless(ep, newToken, newTicket);
        return true;
      }
      return false;
    };

    function sendEpisodeCommand(direction) {
      if (direction === 'next') {
        playEpisodeSeamless(epNum + 1);
      } else if (direction === 'prev' && epNum > 1) {
        playEpisodeSeamless(epNum - 1);
      } else {
        document.title = playbackToken
          ? 'mygo:drama-' + direction + ':' + playbackToken
          : 'mygo:play-' + direction + '-episode:' + Date.now();
      }
    }

    window.__fmSwitchEpisode = function(newUrl) {
      if (!newUrl) return false;
      scheduleDelayedLoader();
      location.replace(newUrl);
      return true;
    };

    window.__fmGetPlayerMetrics = function() {
      return {
        wasmActive: wasmActive,
        activeQuality: activeQuality,
        playbackRate: video.playbackRate,
        currentTime: video.currentTime,
        duration: video.duration,
        paused: video.paused,
        currentRenderedPts: currentRenderedPts,
        frameDrawCount: frameDrawCount,
        queueLen: wasmFrameQueue.length
      };
    };

    window.togglePlay = function() {
      if (video.paused) {
        video.play().catch(() => {});
      } else {
        video.pause();
      }
    };

    function formatTime(sec) {
      if (!isFinite(sec) || sec < 0) return '00:00';
      const m = Math.floor(sec / 60);
      const s = Math.floor(sec % 60);
      return String(m).padStart(2, '0') + ':' + String(s).padStart(2, '0');
    }

    function supportsNativeHevc() {
      try {
        const cached = localStorage.getItem('fm_native_hevc_ok');
        if (cached === '0') return false;
        if (cached === '1') return true;
      } catch (_) {}
      const checks = [
        'video/mp4; codecs="hvc1.1.6.L93.B0"',
        'video/mp4; codecs="hev1.1.6.L93.B0"',
        'video/mp4; codecs="hvc1.1.6.L120.90"'
      ];
      return checks.some(c => {
        const res = video.canPlayType(c);
        return res === 'probably' || res === 'maybe';
      });
    }

    async function probeNativeHevcFast() {
      try {
        const cached = localStorage.getItem('fm_native_hevc_ok');
        if (cached === '0') return false;
        if (cached === '1') return true;
      } catch (_) {}
      if (!supportsNativeHevc()) {
        try { localStorage.setItem('fm_native_hevc_ok', '0'); } catch (_) {}
        return false;
      }
      if (navigator.mediaCapabilities && typeof navigator.mediaCapabilities.decodingInfo === 'function') {
        try {
          const info = await navigator.mediaCapabilities.decodingInfo({
            type: 'file',
            video: {
              contentType: 'video/mp4; codecs="hvc1.1.6.L93.B0"',
              width: 1080,
              height: 1920,
              bitrate: 1500000,
              framerate: 30
            }
          });
          if (info && info.supported === false) {
            try { localStorage.setItem('fm_native_hevc_ok', '0'); } catch (_) {}
            return false;
          }
          try { localStorage.setItem('fm_native_hevc_ok', '1'); } catch (_) {}
        } catch (_) {}
      }
      return true;
    }

    function isCompatibleCodec(codecStr) {
      if (!codecStr) return true;
      const c = String(codecStr).toLowerCase().trim();
      if (!c) return true;
      return c === 'h264' || c === 'avc' || c === 'avc1' ||
             c === 'hevc' || c === 'h265' || c === 'hvc1' || c === 'hev1' || c === 'bytevc1';
    }

    function filterCompatibleStreams(res) {
      const rawStreams = (res && res.streams) || {};
      const rawCodecs = (res && res.codecs) || {};
      const rawBackups = (res && res.backup_urls) || {};
      const streams = {};
      const codecs = {};
      const backup_urls = {};
      for (const k of Object.keys(rawStreams)) {
        const u = rawStreams[k];
        if (!u) continue;
        const c = rawCodecs[k] || '';
        if (!isCompatibleCodec(c)) continue;
        streams[k] = u;
        if (c) codecs[k] = c;
        if (Array.isArray(rawBackups[k]) && rawBackups[k].length > 0) {
          backup_urls[k] = rawBackups[k].slice(0, 3);
        }
      }
      return {
        ...res,
        streams,
        codecs,
        backup_urls
      };
    }

    function hasH264Stream(res) {
      const codecs = res && res.codecs ? res.codecs : {};
      for (const k of Object.keys(codecs)) {
        const c = String(codecs[k] || '').toLowerCase().trim();
        if ((c === 'h264' || c === 'avc' || c === 'avc1') && res.streams && res.streams[k]) return k;
      }
      return '';
    }

    function getBackupList(res, qKey) {
      const buMap = (res && res.backup_urls) || {};
      if (Array.isArray(buMap[qKey])) return buMap[qKey];
      const upper = String(qKey || '').toUpperCase();
      for (const k of Object.keys(buMap)) {
        if (String(k).toUpperCase() === upper && Array.isArray(buMap[k])) {
          return buMap[k];
        }
      }
      return [];
    }

    function buildStreamPlayUrl(rawUrl, keyHex, backupList) {
      if (!rawUrl) return '';
      if (keyHex) {
        let u = '/stream/cenc?url=' + encodeURIComponent(rawUrl) + '&key=' + encodeURIComponent(keyHex);
        if (Array.isArray(backupList)) {
          let added = 0;
          for (const b of backupList) {
            if (b && b !== rawUrl && (b.startsWith('http://') || b.startsWith('https://'))) {
              u += '&bu=' + encodeURIComponent(b);
              added++;
              if (added >= 2) break;
            }
          }
        }
        return u;
      }
      return rawUrl;
    }

    let loaderRevealTimer = null;
    function scheduleDelayedLoader(delayMs) {
      if (loaderRevealTimer) clearTimeout(loaderRevealTimer);
      const snapshotCovering = snapshotCanvas && snapshotCanvas.style.display === 'block' && snapshotCanvas.style.opacity !== '0';
      const timeout = typeof delayMs === 'number' ? delayMs : (snapshotCovering ? 3500 : 1500);
      loaderRevealTimer = setTimeout(() => {
        loaderRevealTimer = null;
        if (!firstFrameDrawn && (wasmActive || video.readyState < 2 || video.videoWidth === 0)) {
          loadText.textContent = '';
          loader.style.display = 'flex';
          loader.style.opacity = '1';
        }
      }, timeout);
    }

    function hideLoader() {
      if (loaderRevealTimer) {
        clearTimeout(loaderRevealTimer);
        loaderRevealTimer = null;
      }
      loader.style.opacity = '0';
      setTimeout(() => {
        if (!loaderRevealTimer) loader.style.display = 'none';
      }, 180);
    }

    async function gzipText(str) {
      const raw = new TextEncoder().encode(str);
      if (typeof CompressionStream !== 'undefined') {
        const stream = new Blob([raw]).stream().pipeThrough(new CompressionStream('gzip'));
        const buf = await new Response(stream).arrayBuffer();
        return new Uint8Array(buf);
      }
      return raw;
    }

    function uint8ToBase64(bytes) {
      let bin = '';
      const chunk = 0x8000;
      for (let i = 0; i < bytes.length; i += chunk) {
        bin += String.fromCharCode.apply(null, bytes.subarray(i, Math.min(i + chunk, bytes.length)));
      }
      return btoa(bin);
    }

    async function fetchJsonSafe(url, opts) {
      const resp = await fetch(url, opts);
      const text = await resp.text();
      if (!resp.ok) {
        throw new Error('HTTP ' + resp.status + (text ? ': ' + text.slice(0, 120) : ''));
      }
      if (!text || !text.trim()) {
        throw new Error('Empty JSON response from ' + url);
      }
      try {
        return JSON.parse(text);
      } catch (e) {
        throw new Error('Invalid JSON response: ' + e.message);
      }
    }

    async function callProxyOfficial(reqSpec) {
      const payload = {
        url: reqSpec.url,
        method: reqSpec.method || 'GET',
        headers: reqSpec.headers || {},
        body: reqSpec.body || '',
        body_base64: reqSpec.body_base64 || ''
      };
      const resp = await fetch('/api/v1/client/proxy_official', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload)
      });
      const text = await resp.text();
      return { ok: resp.ok, status: resp.status, text };
    }

    async function ensureRegisteredDevice(forceNew = false) {
      if (!forceNew && initialBoot && initialBoot.identity && initialBoot.identity.registered && initialBoot.identity.device_id && initialBoot.identity.iid) {
        return initialBoot.identity;
      }
      try {
        const d = await fetchJsonSafe(forceNew ? '/api/v1/client/device_identity?force=1' : '/api/v1/client/device_identity');
        if (d && d.registered && d.device_id && d.iid) {
          return d;
        }
      } catch (_) {}

      let lastErr = null;
      for (let regTry = 0; regTry < 2; regTry++) {
        try {
          const reg = window.HongguoRuleEngine.buildRegisterPayloadJson();
          const gzBytes = await gzipText(reg.jsonText);
          const reqSpec = window.HongguoRuleEngine.encryptRegisterRequest(gzBytes, reg.now);
          const proxyRes = await callProxyOfficial(reqSpec);
          if (!proxyRes.ok || !proxyRes.text || !proxyRes.text.trim()) {
            throw new Error('匿名注册响应为空 (HTTP ' + proxyRes.status + ')');
          }
          const identity = window.HongguoRuleEngine.parseRegisterResponse(proxyRes.text, reg.cdid, reg.openudid);
          fetchJsonSafe('/api/v1/client/device_identity', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(identity)
          }).catch(() => {});
          return identity;
        } catch (err) {
          lastErr = err;
          await new Promise(r => setTimeout(r, 150));
        }
      }
      throw lastErr || new Error('匿名设备激活失败');
    }

    async function fetchEpisodeVids(officialSeriesId, fallbackFirstVid, cacheOnly = false) {
      if (initialBoot && Array.isArray(initialBoot.vids) && initialBoot.vids.length > 0 && (!officialSeriesId || officialSeriesId === initialBoot.seriesId)) {
        return initialBoot.vids;
      }
      const targetId = officialSeriesId || dramaId;
      if (cacheOnly) {
        try {
          const data = await fetchJsonSafe('/api/v1/client/episode_vids?cache_only=1&drama_id=' + encodeURIComponent(targetId));
          if (data && Array.isArray(data.vids) && data.vids.length > 0) {
            return data.vids;
          }
        } catch (_) {}
        return [];
      }
      for (let i = 0; i < 2; i++) {
        try {
          const data = await fetchJsonSafe('/api/v1/client/episode_vids?drama_id=' + encodeURIComponent(targetId));
          if (data && Array.isArray(data.vids) && data.vids.length > 0) {
            return data.vids;
          }
        } catch (_) {}
        await new Promise(r => setTimeout(r, 150));
      }
      if (epNum === 1 && fallbackFirstVid && /^\d{5,30}$/.test(String(fallbackFirstVid))) {
        return [String(fallbackFirstVid)];
      }
      return [];
    }

    async function resolveOfficialSeriesId(identity) {
      if (initialBoot && /^\d{10,30}$/.test(String(initialBoot.seriesId || ''))) {
        return { seriesId: String(initialBoot.seriesId), firstEpVid: '', emptyResponse: false };
      }
      const directMatch = /^(?:drama-)?(\d{10,30})$/.exec(String(dramaId || '').trim());
      if (directMatch) {
        return { seriesId: directMatch[1], firstEpVid: '', emptyResponse: false };
      }

      try {
        const mapped = await fetchJsonSafe('/api/v1/client/series_map?drama_id=' + encodeURIComponent(dramaId));
        if (mapped && /^\d{10,30}$/.test(String(mapped.series_id || ''))) {
          return { seriesId: String(mapped.series_id), firstEpVid: '', emptyResponse: false };
        }
      } catch (_) {}

      const keyword = String(seriesTitle || '').trim();
      if (!keyword || typeof window.HongguoRuleEngine.buildSearchRequest !== 'function') {
        throw new Error('缺少剧名信息，无法检索官方剧目索引');
      }

      const searchSpec = window.HongguoRuleEngine.buildSearchRequest(keyword, identity, 1);
      const resp = await callProxyOfficial(searchSpec);
      if (!resp.ok || !resp.text || !resp.text.trim()) {
        return { seriesId: '', firstEpVid: '', emptyResponse: true };
      }

      let parsedSearch = null;
      try {
        parsedSearch = JSON.parse(window.HongguoRuleEngine.parseSearchResponse(resp.text, keyword));
      } catch (_) {}

      if (parsedSearch && parsedSearch.code === 0 && /^\d{10,30}$/.test(String(parsedSearch.series_id || ''))) {
        const officialId = String(parsedSearch.series_id);
        fetch('/api/v1/client/series_map', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ drama_id: dramaId, series_id: officialId })
        }).catch(() => {});
        return {
          seriesId: officialId,
          firstEpVid: String(parsedSearch.first_ep_vid || ''),
          emptyResponse: false
        };
      }
      return { seriesId: '', firstEpVid: '', emptyResponse: false };
    }

    function cacheEpisodeResult(ep, res) {
      if (!res || !res.streams || Object.keys(res.streams).length === 0) return;
      fetch('/stream/cache_set', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          series_id: dramaId,
          episode: ep,
          streams: res.streams,
          codecs: res.codecs || {},
          backup_urls: res.backup_urls || {},
          content_key_hex: res.content_key_hex || '',
          ttl_seconds: res.ttl_seconds || 7200
        })
      }).catch(() => {});
    }

    async function tryFetchAndParsePlay(reqSpec, targetVid, vidToEpMap, officialSeriesId, targetEpParam) {
      const reqEp = (typeof targetEpParam === 'number' && targetEpParam > 0) ? targetEpParam : epNum;
      const parseSeriesId = officialSeriesId || dramaId;
      const resp = await callProxyOfficial(reqSpec);
      if (!resp.ok || !resp.text || !resp.text.trim()) {
        return { emptyResponse: true, res: null };
      }

      // If batch parser is available and multiple VIDs were requested, parse & cache all episodes returned
      if (vidToEpMap && Object.keys(vidToEpMap).length > 1 && typeof window.HongguoRuleEngine.parseBatchPlayResponse === 'function') {
        try {
          const batchStr = window.HongguoRuleEngine.parseBatchPlayResponse(resp.text, parseSeriesId, vidToEpMap);
          const batchObj = JSON.parse(batchStr);
          if (batchObj && batchObj.code === 0 && batchObj.episodes) {
            for (const epKey of Object.keys(batchObj.episodes)) {
              const epRes = filterCompatibleStreams(batchObj.episodes[epKey]);
              if (Object.keys(epRes.streams).length > 0) {
                cacheEpisodeResult(parseInt(epKey, 10), epRes);
              }
            }
            const curEpObj = batchObj.episodes[String(reqEp)];
            if (curEpObj) {
              const filteredCur = filterCompatibleStreams(curEpObj);
              if (Object.keys(filteredCur.streams).length > 0) {
                return { emptyResponse: false, res: filteredCur };
              }
            }
          }
        } catch (_) {}
      }

      let res;
      try {
        const parsedStr = window.HongguoRuleEngine.parsePlayResponse(resp.text, parseSeriesId, targetVid, reqEp);
        res = JSON.parse(parsedStr);
      } catch (e) {
        return { emptyResponse: false, res: null };
      }

      if (res && res.code === 2 && res.action === 'fetch_fallback' && res.fallback_url) {
        const fbResp = await callProxyOfficial({
          url: res.fallback_url,
          method: 'GET',
          headers: res.headers || {}
        });
        if (fbResp.ok && fbResp.text && fbResp.text.trim()) {
          try {
            res = JSON.parse(window.HongguoRuleEngine.parsePlayResponse(fbResp.text, parseSeriesId, targetVid, reqEp));
          } catch (_) {
            res = null;
          }
        } else {
          res = null;
        }
      }

      if (res && res.error_code === 'CODEC_BYTEVC2_UNSUPPORTED') {
        const fatal = new Error(res.error || '当前剧集仅提供不兼容的 ByteVC2 编码');
        fatal.isFatalCodec = true;
        throw fatal;
      }

      if (res && res.code === 0 && res.streams && Object.keys(res.streams).length > 0) {
        const filtered = filterCompatibleStreams(res);
        if (Object.keys(filtered.streams).length > 0) {
          return { emptyResponse: false, res: filtered };
        }
      }
      return { emptyResponse: false, res: null };
    }

    async function resolveEpisodeStreams(targetEpParam) {
      const targetEp = (typeof targetEpParam === 'number' && targetEpParam > 0) ? targetEpParam : epNum;
      if (targetEp === epNum && initialPreloadedStream && initialPreloadedStream.code === 0 && initialPreloadedStream.streams && Object.keys(initialPreloadedStream.streams).length > 0) {
        const filtered = filterCompatibleStreams(initialPreloadedStream);
        initialPreloadedStream = null;
        if (Object.keys(filtered.streams).length > 0) {
          return filtered;
        }
      }
      // 1. Check in-memory TTL cache first (0ms)
      try {
        const cData = await fetchJsonSafe('/stream/resolve?drama_id=' + encodeURIComponent(dramaId) + '&ep=' + targetEp + '&cache_only=1');
        if (cData && cData.code === 0 && cData.streams && Object.keys(cData.streams).length > 0) {
          const filtered = filterCompatibleStreams(cData);
          if (Object.keys(filtered.streams).length > 0) {
            return filtered;
          }
        }
      } catch (_) {}

      // 1.1 Fast path: Go native waterfall engine resolve (Tier 1~3 with local CENC decrypt)
      try {
        const nativeData = await fetchJsonSafe('/stream/resolve?drama_id=' + encodeURIComponent(dramaId) + '&ep=' + targetEp);
        if (nativeData && nativeData.code === 0 && nativeData.streams && Object.keys(nativeData.streams).length > 0) {
          const filtered = filterCompatibleStreams(nativeData);
          if (Object.keys(filtered.streams).length > 0) {
            return filtered;
          }
        }
      } catch (_) {}

      if (!window.HongguoRuleEngine || typeof window.HongguoRuleEngine.buildPlayRequest !== 'function') {
        throw new Error('规则引擎尚未就绪');
      }

      let cachedAllVids = [];
      const directSeriesMatch = /^(?:drama-)?(\d{10,30})$/.exec(String(dramaId || '').trim());
      for (let round = 0; round < 3; round++) {
        let identity;
        let seriesInfo;
        if (round === 0 && directSeriesMatch) {
          const [idRes, vidsRes] = await Promise.all([
            ensureRegisteredDevice(false),
            cachedAllVids.length === 0 ? fetchEpisodeVids(directSeriesMatch[1], '', false) : Promise.resolve(cachedAllVids)
          ]);
          identity = idRes;
          cachedAllVids = vidsRes || [];
          seriesInfo = { seriesId: directSeriesMatch[1], firstEpVid: '', emptyResponse: false };
        } else {
          identity = await ensureRegisteredDevice(round > 0);
          seriesInfo = await resolveOfficialSeriesId(identity);
        }
        if (seriesInfo.emptyResponse) {
          continue;
        }
        const officialSeriesId = seriesInfo.seriesId;
        if (!officialSeriesId) {
          throw new Error('未在官方库检索到该剧目（' + (seriesTitle || dramaId) + '）');
        }

        if (cachedAllVids.length === 0) {
          if (targetEp === 1 && seriesInfo.firstEpVid && /^\d{5,30}$/.test(String(seriesInfo.firstEpVid))) {
            cachedAllVids = await fetchEpisodeVids(officialSeriesId, seriesInfo.firstEpVid, true);
            if (cachedAllVids.length === 0) {
              // 第 1 集已拿到 firstEpVid，后台静默预拉全集索引，不阻塞首帧起播
              fetchEpisodeVids(officialSeriesId, seriesInfo.firstEpVid, false).catch(() => {});
            }
          } else {
            cachedAllVids = await fetchEpisodeVids(officialSeriesId, seriesInfo.firstEpVid, false);
          }
        }
        const targetVid = (cachedAllVids.length >= targetEp && cachedAllVids[targetEp - 1])
          ? cachedAllVids[targetEp - 1]
          : (targetEp === 1 && seriesInfo.firstEpVid ? seriesInfo.firstEpVid : officialSeriesId);

        const batchVids = [];
        const vidToEpMap = {};
        if (cachedAllVids.length >= targetEp) {
          const maxEp = Math.min(cachedAllVids.length, targetEp + 5);
          for (let e = targetEp; e <= maxEp; e++) {
            const v = cachedAllVids[e - 1];
            if (v && !vidToEpMap[v]) {
              batchVids.push(v);
              vidToEpMap[v] = e;
            }
          }
        }
        if (batchVids.length === 0) {
          batchVids.push(targetVid);
          vidToEpMap[targetVid] = targetEp;
        }

        const reqData = JSON.parse(window.HongguoRuleEngine.buildPlayRequest(officialSeriesId, batchVids, targetEp, identity));

        // 优先尝试 POST multi_video_model (批量拉多集且已配备真实 Argus/Ladon)，失败或空响应再回退 GET video_tab 与 shortplay_request
        const postOutcome = await tryFetchAndParsePlay(reqData, targetVid, vidToEpMap, officialSeriesId, targetEp);
        if (postOutcome.res) {
          cacheEpisodeResult(targetEp, postOutcome.res);
          return postOutcome.res;
        }

        if (reqData.tab_request) {
          const tabOutcome = await tryFetchAndParsePlay(reqData.tab_request, targetVid, vidToEpMap, officialSeriesId, targetEp);
          if (tabOutcome.res) {
            cacheEpisodeResult(targetEp, tabOutcome.res);
            return tabOutcome.res;
          }
        }

        if (reqData.shortplay_request) {
          const spOutcome = await tryFetchAndParsePlay(reqData.shortplay_request, targetVid, { [targetVid]: targetEp }, officialSeriesId, targetEp);
          if (spOutcome.res) {
            cacheEpisodeResult(targetEp, spOutcome.res);
            return spOutcome.res;
          }
        }
      }

      throw new Error('官网直拉节点暂忙，请稍后重试');
    }

    function createWebGLYuvRenderer(canvasEl) {
      const gl = canvasEl.getContext('webgl2', { alpha: false, antialias: false, preserveDrawingBuffer: true })
              || canvasEl.getContext('webgl', { alpha: false, antialias: false, preserveDrawingBuffer: true });
      if (!gl) return null;

      const vsSrc = [
        'attribute vec2 a_pos;',
        'attribute vec2 a_uv;',
        'varying vec2 v_uv;',
        'void main() {',
        '  gl_Position = vec4(a_pos, 0.0, 1.0);',
        '  v_uv = a_uv;',
        '}'
      ].join('\n');

      const fsSrc = [
        'precision mediump float;',
        'uniform sampler2D u_y;',
        'uniform sampler2D u_u;',
        'uniform sampler2D u_v;',
        'uniform float u_full_range;',
        'varying vec2 v_uv;',
        'void main() {',
        '  float y = texture2D(u_y, v_uv).r;',
        '  float u = texture2D(u_u, v_uv).r - 0.5;',
        '  float v = texture2D(u_v, v_uv).r - 0.5;',
        '  if (u_full_range < 0.5) {',
        '    y = (y - 0.0627451) * 1.1643835;',
        '  }',
        '  // ITU-R BT.709 conversion',
        '  float r = y + 1.5748 * v;',
        '  float g = y - 0.187324 * u - 0.468124 * v;',
        '  float b = y + 1.8556 * u;',
        '  gl_FragColor = vec4(clamp(vec3(r, g, b), 0.0, 1.0), 1.0);',
        '}'
      ].join('\n');

      function compile(type, src) {
        const sh = gl.createShader(type);
        gl.shaderSource(sh, src);
        gl.compileShader(sh);
        return sh;
      }

      const prog = gl.createProgram();
      gl.attachShader(prog, compile(gl.VERTEX_SHADER, vsSrc));
      gl.attachShader(prog, compile(gl.FRAGMENT_SHADER, fsSrc));
      gl.linkProgram(prog);
      gl.useProgram(prog);

      const posBuf = gl.createBuffer();
      gl.bindBuffer(gl.ARRAY_BUFFER, posBuf);
      gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 1, -1, -1, 1, 1, 1]), gl.STATIC_DRAW);
      const aPos = gl.getAttribLocation(prog, 'a_pos');
      gl.enableVertexAttribArray(aPos);
      gl.vertexAttribPointer(aPos, 2, gl.FLOAT, false, 0, 0);

      const uvBuf = gl.createBuffer();
      gl.bindBuffer(gl.ARRAY_BUFFER, uvBuf);
      gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([0, 1, 1, 1, 0, 0, 1, 0]), gl.STATIC_DRAW);
      const aUv = gl.getAttribLocation(prog, 'a_uv');
      gl.enableVertexAttribArray(aUv);
      gl.vertexAttribPointer(aUv, 2, gl.FLOAT, false, 0, 0);

      function makeTex(unit, name) {
        const tex = gl.createTexture();
        gl.activeTexture(gl.TEXTURE0 + unit);
        gl.bindTexture(gl.TEXTURE_2D, tex);
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
        gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
        gl.uniform1i(gl.getUniformLocation(prog, name), unit);
        return tex;
      }

      const texY = makeTex(0, 'u_y');
      const texU = makeTex(1, 'u_u');
      const texV = makeTex(2, 'u_v');
      const uFullLoc = gl.getUniformLocation(prog, 'u_full_range');

      gl.pixelStorei(gl.UNPACK_ALIGNMENT, 1);

      return {
        drawFrame(frame) {
          if (canvasEl.width !== frame.width || canvasEl.height !== frame.height) {
            canvasEl.width = frame.width;
            canvasEl.height = frame.height;
          }
          gl.viewport(0, 0, frame.width, frame.height);
          gl.uniform1f(uFullLoc, frame.isFullRange ? 1.0 : 0.0);

          gl.activeTexture(gl.TEXTURE0);
          gl.bindTexture(gl.TEXTURE_2D, texY);
          gl.texImage2D(gl.TEXTURE_2D, 0, gl.LUMINANCE, frame.width, frame.height, 0, gl.LUMINANCE, gl.UNSIGNED_BYTE, new Uint8Array(frame.y));

          gl.activeTexture(gl.TEXTURE1);
          gl.bindTexture(gl.TEXTURE_2D, texU);
          gl.texImage2D(gl.TEXTURE_2D, 0, gl.LUMINANCE, frame.uWidth, frame.uHeight, 0, gl.LUMINANCE, gl.UNSIGNED_BYTE, new Uint8Array(frame.u));

          gl.activeTexture(gl.TEXTURE2);
          gl.bindTexture(gl.TEXTURE_2D, texV);
          gl.texImage2D(gl.TEXTURE_2D, 0, gl.LUMINANCE, frame.uWidth, frame.uHeight, 0, gl.LUMINANCE, gl.UNSIGNED_BYTE, new Uint8Array(frame.v));

          gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4);
        }
      };
    }

    function findStreamKeyIgnoreCase(streams, targetQ) {
      if (!streams || !targetQ) return '';
      if (streams[targetQ]) return targetQ;
      const up = String(targetQ).toUpperCase();
      for (const k of Object.keys(streams)) {
        if (String(k).toUpperCase() === up && streams[k]) return k;
      }
      return '';
    }

    function listSortedQualities(res) {
      const s = (res && res.streams) || {};
      const codecs = (res && res.codecs) || {};
      const rank = { '4K': 0, '2160P': 0, '1080P': 1, '720P': 2, '540P': 3, '480P': 4, '360P': 5 };
      const items = [];
      const seen = new Set();
      for (const k of Object.keys(s)) {
        if (!s[k]) continue;
        const up = String(k).toUpperCase();
        if (seen.has(up)) continue;
        seen.add(up);
        const codecRaw = String(codecs[k] || '').toLowerCase().trim();
        const isH264 = codecRaw === 'h264' || codecRaw === 'avc' || codecRaw === 'avc1';
        items.push({
          key: k,
          quality: up,
          codec: codecRaw,
          isH264,
          url: buildStreamPlayUrl(s[k], res.content_key_hex, getBackupList(res, k)),
          rank: Object.prototype.hasOwnProperty.call(rank, up) ? rank[up] : 99
        });
      }
      items.sort((a, b) => a.rank - b.rank || a.quality.localeCompare(b.quality));
      return items;
    }

    function pickSoftDecodeStream(res, excludeQualities = [], preferredQ = '') {
      const s = res.streams || {};
      const exSet = new Set((excludeQualities || []).map(x => String(x).toUpperCase()));
      if (preferredQ && !exSet.has(String(preferredQ).toUpperCase())) {
        const pk = findStreamKeyIgnoreCase(s, preferredQ);
        if (pk) {
          return { quality: pk.toUpperCase(), rawKey: pk, url: buildStreamPlayUrl(s[pk], res.content_key_hex, getBackupList(res, pk)) };
        }
      }
      const order = ['1080P', '1080p', '720P', '720p', '540P', '540p', '480P', '480p', '360P', '360p'];
      for (const q of order) {
        if (s[q] && !exSet.has(q.toUpperCase())) {
          return { quality: q.toUpperCase(), rawKey: q, url: buildStreamPlayUrl(s[q], res.content_key_hex, getBackupList(res, q)) };
        }
      }
      for (const k of Object.keys(s)) {
        if (s[k] && !exSet.has(String(k).toUpperCase())) {
          return { quality: String(k).toUpperCase(), rawKey: k, url: buildStreamPlayUrl(s[k], res.content_key_hex, getBackupList(res, k)) };
        }
      }
      return null;
    }

    function pickNativeStream(res, h264Key, excludeQualities = [], preferredQ = '') {
      const s = res.streams || {};
      const exSet = new Set((excludeQualities || []).map(x => String(x).toUpperCase()));
      if (preferredQ && !exSet.has(String(preferredQ).toUpperCase())) {
        const pk = findStreamKeyIgnoreCase(s, preferredQ);
        if (pk) {
          return { quality: pk.toUpperCase(), rawKey: pk, url: buildStreamPlayUrl(s[pk], res.content_key_hex, getBackupList(res, pk)) };
        }
      }
      if (h264Key && s[h264Key] && !exSet.has(String(h264Key).toUpperCase())) {
        return { quality: String(h264Key).toUpperCase(), rawKey: h264Key, url: buildStreamPlayUrl(s[h264Key], res.content_key_hex, getBackupList(res, h264Key)) };
      }
      const order = ['1080P', '1080p', '720P', '720p', '540P', '540p', '480P', '480p', '360P', '360p'];
      for (const q of order) {
        if (s[q] && !exSet.has(q.toUpperCase())) {
          return { quality: q.toUpperCase(), rawKey: q, url: buildStreamPlayUrl(s[q], res.content_key_hex, getBackupList(res, q)) };
        }
      }
      for (const k of Object.keys(s)) {
        if (s[k] && !exSet.has(String(k).toUpperCase())) {
          return { quality: String(k).toUpperCase(), rawKey: k, url: buildStreamPlayUrl(s[k], res.content_key_hex, getBackupList(res, k)) };
        }
      }
      return null;
    }

    function isAnyMenuOpen() {
      return speedMenu.classList.contains('open') || qualityMenu.classList.contains('open');
    }

    function closeAllMenus() {
      speedMenu.classList.remove('open');
      qualityMenu.classList.remove('open');
    }

    function wakeControls(holdVisible = false) {
      stageEl.classList.remove('controls-hidden');
      if (idleHideTimer) {
        clearTimeout(idleHideTimer);
        idleHideTimer = null;
      }
      if (!holdVisible && !video.paused && !isSeekingSlider && !isAnyMenuOpen()) {
        idleHideTimer = setTimeout(() => {
          if (!video.paused && !isSeekingSlider && !isAnyMenuOpen()) {
            stageEl.classList.add('controls-hidden');
          }
        }, 2500);
      }
    }

    function syncControlsUI() {
      const dur = isFinite(video.duration) && video.duration > 0 ? video.duration : 0;
      const cur = isFinite(video.currentTime) && video.currentTime >= 0 ? video.currentTime : 0;
      if (!isSeekingSlider) {
        seekBar.max = dur > 0 ? dur : 100;
        seekBar.value = dur > 0 ? cur : 0;
        timeLabel.textContent = formatTime(cur) + ' / ' + formatTime(dur);
        if (progressPlayed) {
          const pct = dur > 0 ? Math.min(100, Math.max(0, (cur / dur) * 100)) : 0;
          progressPlayed.style.width = pct + '%';
        }
      }
      if (progressBuffer && dur > 0 && video.buffered && video.buffered.length > 0) {
        try {
          let end = 0;
          for (let i = 0; i < video.buffered.length; i++) {
            if (video.buffered.start(i) <= cur + 0.5 && video.buffered.end(i) >= cur) {
              end = Math.max(end, video.buffered.end(i));
            }
          }
          if (end === 0 && video.buffered.length > 0) {
            end = video.buffered.end(video.buffered.length - 1);
          }
          const bufPct = Math.min(100, Math.max(0, (end / dur) * 100));
          progressBuffer.style.width = bufPct + '%';
        } catch (_) {}
      }
      btnPlay.textContent = video.paused ? '▶' : '⏸';
      btnMute.textContent = video.muted ? '🔇' : '🔊';
      if (video.paused || isAnyMenuOpen() || isSeekingSlider) {
        wakeControls(true);
      }
    }

    function renderSpeedMenu() {
      speedMenu.innerHTML = '';
      for (const r of SPEED_OPTIONS) {
        const item = document.createElement('button');
        item.type = 'button';
        item.className = 'ctrl-menu-item' + (Math.abs(r - currentPlaybackRate) < 0.01 ? ' active' : '');
        item.textContent = r.toFixed(r % 1 === 0 ? 1 : (r * 100 % 10 === 0 ? 1 : 2)) + 'x';
        item.addEventListener('click', (e) => {
          e.stopPropagation();
          applyPlaybackRate(r);
          closeAllMenus();
          wakeControls(false);
        });
        speedMenu.appendChild(item);
      }
      btnSpeed.textContent = Math.abs(currentPlaybackRate - 1.0) < 0.01 ? '倍速' : (currentPlaybackRate + 'x');
      btnSpeed.classList.toggle('active-pill', Math.abs(currentPlaybackRate - 1.0) >= 0.01);
    }

    function applyPlaybackRate(rate) {
      const r = Number(rate) || 1.0;
      currentPlaybackRate = r;
      try { localStorage.setItem('fm_playback_rate', String(r)); } catch (_) {}
      try { video.playbackRate = r; } catch (_) {}
      if (activeWorker) {
        try { activeWorker.postMessage({ type: 'rate', rate: r }); } catch (_) {}
      }
      renderSpeedMenu();
    }

    function renderQualityMenu(res) {
      qualityMenu.innerHTML = '';
      const list = listSortedQualities(res || currentStreamResult);
      for (const qItem of list) {
        const item = document.createElement('button');
        item.type = 'button';
        const isCurrent = qItem.quality === String(activeQuality || '').toUpperCase();
        item.className = 'ctrl-menu-item' + (isCurrent ? ' active' : '');
        const labelSpan = document.createElement('span');
        labelSpan.textContent = qItem.quality;
        const tagSpan = document.createElement('span');
        tagSpan.className = 'codec-tag';
        tagSpan.textContent = qItem.isH264 ? 'AVC' : 'HEVC';
        item.appendChild(labelSpan);
        item.appendChild(tagSpan);
        item.addEventListener('click', (e) => {
          e.stopPropagation();
          closeAllMenus();
          switchQuality(qItem.quality);
        });
        qualityMenu.appendChild(item);
      }
      btnQuality.textContent = activeQuality || '画质';
    }

    let nextPrefetchStarted = false;
    function scheduleNextEpisodesPrefetch(useNativeMode) {
      if (nextPrefetchStarted) return;
      nextPrefetchStarted = true;
      setTimeout(async () => {
        for (let offset = 1; offset <= 2; offset++) {
          const nextEp = epNum + offset;
          try {
            let cData = null;
            try {
              cData = await fetchJsonSafe('/stream/resolve?drama_id=' + encodeURIComponent(dramaId) + '&ep=' + nextEp);
            } catch (_) {}
            if (!cData || cData.code !== 0) continue;
            const filtered = filterCompatibleStreams(cData);
            if (Object.keys(filtered.streams).length === 0) continue;
            const h264Key = hasH264Stream(filtered);
            const picked = (useNativeMode && (h264Key || supportsNativeHevc()))
              ? pickNativeStream(filtered, h264Key)
              : pickSoftDecodeStream(filtered);
            if (!picked || !picked.url) continue;
            const targetBytes = offset === 1 ? 4194304 : 1048576;
            const ctrl = typeof AbortController !== 'undefined' ? new AbortController() : null;
            const timer = ctrl ? setTimeout(() => ctrl.abort(), offset === 1 ? 12000 : 8000) : null;
            try {
              if (String(picked.url).indexOf('/stream/cenc') >= 0) {
                await fetch('/stream/preload', {
                  method: 'POST',
                  headers: { 'Content-Type': 'application/json' },
                  body: JSON.stringify({ url: picked.url, bytes: targetBytes }),
                  signal: ctrl ? ctrl.signal : undefined
                });
              } else {
                await fetch(picked.url, {
                  headers: { 'Range': 'bytes=0-' + (targetBytes - 1) },
                  signal: ctrl ? ctrl.signal : undefined
                });
              }
            } finally {
              if (timer) clearTimeout(timer);
            }
          } catch (_) {}
        }
      }, 250);
    }

    function startAudioPlaybackWithAutoplayFallback(shouldAutoPlay = true) {
      try { video.playbackRate = currentPlaybackRate; } catch (_) {}
      if (!shouldAutoPlay) {
        video.pause();
        syncControlsUI();
        return;
      }
      video.play().catch((err) => {
        if (err && err.name === 'NotAllowedError') {
          video.muted = true;
          unmuteBtn.style.display = 'block';
          btnMute.textContent = '🔇';
          video.play().catch(() => {});
        }
      });
    }

    unmuteBtn.addEventListener('click', (e) => {
      e.stopPropagation();
      video.muted = false;
      unmuteBtn.style.display = 'none';
      btnMute.textContent = '🔊';
    });

    let seekTimer = null;
    let skipNextSeekingDispatch = false;
    let episodeEndTriggered = false;
    function checkEpisodeEnding() {
      if (episodeEndTriggered || !firstFrameDrawn) return;
      const dur = video.duration;
      const cur = video.currentTime;
      if (isFinite(dur) && dur > 2 && cur >= Math.max(1, dur - 0.18)) {
        episodeEndTriggered = true;
        handleEpisodeEndAutoNext();
      }
    }

    function handleEpisodeEndAutoNext() {
      if (playbackToken) reportDramaProgress(true);
      playEpisodeSeamless(epNum + 1);
    }

    videoSlots.forEach((slotEl) => {
      if (!slotEl) return;
      slotEl.addEventListener('seeking', () => {
        if (slotEl !== video) return;
        if (!wasmActive || !activeWorker) return;
        if (skipNextSeekingDispatch) {
          skipNextSeekingDispatch = false;
          return;
        }
        wasmFrameQueue = [];
        currentRenderedPts = -1;
        activeSeekSeq++;
        needSeekSnapFrame = true;
        const mySeq = activeSeekSeq;
        const targetSec = video.currentTime || 0;
        clearTimeout(seekTimer);
        seekTimer = setTimeout(() => {
          if (activeWorker) {
            activeWorker.postMessage({ type: 'seek', timeSec: targetSec, seekSeq: mySeq });
          }
        }, 15);
      });

      slotEl.addEventListener('play', () => {
        if (slotEl !== video) return;
        if (isFinite(video.duration) && (video.duration <= 2 || video.currentTime < video.duration - 1)) {
          episodeEndTriggered = false;
        }
        try { video.playbackRate = currentPlaybackRate; } catch (_) {}
        syncControlsUI();
        wakeControls(false);
      });
      slotEl.addEventListener('pause', () => {
        if (slotEl !== video) return;
        syncControlsUI();
        wakeControls(true);
        reportDramaProgress(true);
      });
      slotEl.addEventListener('timeupdate', () => {
        if (slotEl !== video) return;
        if (!wasmActive) syncControlsUI();
        if (!video.ended) reportDramaProgress(false);
        checkEpisodeEnding();
      });
      slotEl.addEventListener('waiting', () => {
        if (slotEl !== video) return;
        if (firstFrameDrawn) {
          scheduleDelayedLoader(800);
        }
      });
      slotEl.addEventListener('playing', () => {
        if (slotEl !== video) return;
        if (isFinite(video.duration) && (video.duration <= 2 || video.currentTime < video.duration - 1)) {
          episodeEndTriggered = false;
        }
        hideLoader();
      });
      slotEl.addEventListener('seeked', () => {
        if (slotEl !== video) return;
        reportDramaProgress(true);
        if (video.readyState >= 2) hideLoader();
      });
      slotEl.addEventListener('loadedmetadata', () => {
        if (slotEl !== video) return;
        if (isFinite(video.duration) && (video.duration <= 2 || video.currentTime < video.duration - 1)) {
          episodeEndTriggered = false;
        }
        try { video.playbackRate = currentPlaybackRate; } catch (_) {}
        syncControlsUI();
      });
      slotEl.addEventListener('volumechange', () => {
        if (slotEl !== video) return;
        syncControlsUI();
      });
      slotEl.addEventListener('ended', () => {
        if (slotEl !== video) return;
        if (!episodeEndTriggered && firstFrameDrawn) {
          episodeEndTriggered = true;
          handleEpisodeEndAutoNext();
        }
      });
    });

    function stopActivePipelines() {
      wasmActive = false;
      if (ambientCanvas) {
        ambientCanvas.classList.remove('active');
      }
      if (rafId) {
        cancelAnimationFrame(rafId);
        rafId = null;
      }
      if (nativeUiTimer) {
        clearInterval(nativeUiTimer);
        nativeUiTimer = null;
      }
      if (activeWorker) {
        try { activeWorker.postMessage({ type: 'destroy' }); } catch (_) {}
        activeWorker.terminate();
        activeWorker = null;
      }
      wasmFrameQueue = [];
      currentRenderedPts = -1;
      needSeekSnapFrame = false;
    }

    function showFatalError(message) {
      if (firstFrameDrawn && video && !video.paused && video.readyState >= 2) {
        return;
      }
      if (stationPlaybackTicket && currentStreamResult && !alternateRouteTried) {
        alternateRouteTried = true;
        const generation = pipelineGen;
        const position = Number.isFinite(video.currentTime) ? video.currentTime : 0;
        const autoResume = !video.paused || !firstFrameDrawn;
        const alternate = currentStreamResult.stationGateway ? directPlayback : stationStream();
        if (alternate) {
          alternate.then(result => {
            if (generation !== pipelineGen) return;
            if (result) {
              launchResolvedStream(result, '', false, {resumeTimeSec: position, autoResume});
            } else {
              showFatalError(message);
            }
          });
          return;
        }
      }
      stopActivePipelines();
      videoSlots.forEach(s => { try { if (s) s.pause(); } catch (_) {} });
      if (loaderRevealTimer) {
        clearTimeout(loaderRevealTimer);
        loaderRevealTimer = null;
      }
      loader.style.display = 'flex';
      loader.style.opacity = '1';
      loadText.textContent = message;
      if (playbackToken) document.title = 'mygo:drama-failed:' + playbackToken;
    }

    function showLoaderMessage(text) {
      loadText.textContent = text || '';
      loader.style.display = 'flex';
      loader.style.opacity = '1';
    }

    function startWasmSoftDecode(res, opts = {}) {
      const failedQualities = opts.failedQualities || [];
      const preferredQ = opts.preferredQuality || '';
      const resumeTimeSec = typeof opts.resumeTimeSec === 'number' ? opts.resumeTimeSec : 0;
      const autoResume = opts.autoResume !== false;

      stopActivePipelines();
      pipelineGen++;
      const myGen = pipelineGen;

      const picked = pickSoftDecodeStream(res, failedQualities, preferredQ);
      if (!picked || !picked.url) {
        showFatalError('本集暂无兼容的可解码视频流');
        return;
      }

      wasmActive = true;
      firstFrameDrawn = false;
      wasmFrameQueue = [];
      currentRenderedPts = -1;
      activeSeekSeq++;
      const initSeq = activeSeekSeq;
      needSeekSnapFrame = resumeTimeSec > 0.25;

      activeQuality = picked.quality;
      renderQualityMenu(res);
      scheduleDelayedLoader();

      video.controls = false;
      canvas.style.display = 'block';

      if (!glRenderer) {
        glRenderer = createWebGLYuvRenderer(canvas);
      }

      if (warmupWorker) {
        activeWorker = warmupWorker;
        warmupWorker = null;
      } else {
        activeWorker = new Worker('/player/assets/hevc-worker.mjs', { type: 'module' });
      }

      let handledWorkerFailure = false;
      const tryFallbackQuality = (reason) => {
        if (myGen !== pipelineGen || handledWorkerFailure || firstFrameDrawn) return;
        handledWorkerFailure = true;
        console.warn('WASM quality ' + activeQuality + ' failed:', reason);
        const nextFailed = failedQualities.concat([activeQuality]);
        const nextPicked = pickSoftDecodeStream(res, nextFailed);
        if (nextPicked && nextPicked.url) {
          startWasmSoftDecode(res, { failedQualities: nextFailed, resumeTimeSec, autoResume });
        } else {
          showFatalError('软解失败: ' + reason);
        }
      };

      activeWorker.onmessage = (ev) => {
        if (myGen !== pipelineGen) return;
        const msg = ev.data || {};
        if (msg.type === 'ready') {
          if (msg.width && msg.height && (canvas.width !== msg.width || canvas.height !== msg.height)) {
            canvas.width = msg.width;
            canvas.height = msg.height;
          }
        } else if (msg.type === 'frame') {
          if (typeof msg.seekSeq === 'number' && msg.seekSeq !== activeSeekSeq) {
            return;
          }
          wasmFrameQueue.push(msg);
          if (!firstFrameDrawn) {
            firstFrameDrawn = true;
            fadeOutSnapshot();
            needSeekSnapFrame = false;
            if (glRenderer) {
              glRenderer.drawFrame(wasmFrameQueue.shift());
              currentRenderedPts = msg.ptsMs;
              frameDrawCount++;
            }
            hideLoader();
            scheduleNextEpisodesPrefetch(false);
            scheduleNextEpisodePredecode(epNum + 1);
          }
        } else if (msg.type === 'error') {
          console.warn('HEVC worker error:', msg.error);
          if (!firstFrameDrawn) {
            tryFallbackQuality(msg.error || 'HEVC decoder error');
          }
        }
      };
      activeWorker.onerror = (ev) => {
        if (myGen !== pipelineGen) return;
        if (!firstFrameDrawn) {
          tryFallbackQuality(ev && ev.message ? ev.message : 'Worker crash');
        }
      };

      const applyResume = () => {
        if (myGen !== pipelineGen) return;
        if (resumeTimeSec > 0.25 && isFinite(video.duration) && resumeTimeSec < video.duration) {
          skipNextSeekingDispatch = true;
          video.currentTime = resumeTimeSec;
        }
        startAudioPlaybackWithAutoplayFallback(autoResume);
      };

      if (resumeTimeSec > 0.25) {
        const onMeta = () => {
          video.removeEventListener('loadedmetadata', onMeta);
          applyResume();
        };
        video.addEventListener('loadedmetadata', onMeta);
      }

      video.autoplay = autoResume && resumeTimeSec <= 0;
      video.src = picked.url;
      activeWorker.postMessage({
        type: 'init',
        url: picked.url,
        startTimeSec: resumeTimeSec > 0.25 ? resumeTimeSec : 0,
        rate: currentPlaybackRate,
        seekSeq: initSeq
      });
      if (resumeTimeSec <= 0.25) {
        startAudioPlaybackWithAutoplayFallback(autoResume);
      }

      let lastStatSentAt = 0;

      function renderLoop() {
        if (!wasmActive || myGen !== pipelineGen) return;
        const nowMs = (video.currentTime || 0) * 1000;

        let frameToDraw = null;
        if (needSeekSnapFrame && wasmFrameQueue.length > 0) {
          const headPts = wasmFrameQueue[0].ptsMs;
          if (video.paused || headPts <= nowMs + 280) {
            frameToDraw = wasmFrameQueue.shift();
            needSeekSnapFrame = false;
          }
        }
        while (wasmFrameQueue.length > 0 && wasmFrameQueue[0].ptsMs <= nowMs + 28) {
          frameToDraw = wasmFrameQueue.shift();
          needSeekSnapFrame = false;
        }
        if (frameToDraw && glRenderer) {
          glRenderer.drawFrame(frameToDraw);
          currentRenderedPts = frameToDraw.ptsMs;
          frameDrawCount++;
        }

        syncControlsUI();

        const tNow = performance.now();
        if (activeWorker && tNow - lastStatSentAt > 40) {
          lastStatSentAt = tNow;
          activeWorker.postMessage({
            type: 'stats',
            queueLen: wasmFrameQueue.length,
            currentTimeMs: nowMs
          });
        }
        rafId = requestAnimationFrame(renderLoop);
      }
      rafId = requestAnimationFrame(renderLoop);
    }

    function startNativePlayback(res, h264Key, opts = {}) {
      const preferredQ = opts.preferredQuality || '';
      const resumeTimeSec = typeof opts.resumeTimeSec === 'number' ? opts.resumeTimeSec : 0;
      const autoResume = opts.autoResume !== false;

      stopActivePipelines();
      pipelineGen++;
      const myGen = pipelineGen;

      const picked = pickNativeStream(res, h264Key, [], preferredQ);
      if (!picked || !picked.url) {
        throw new Error('暂无兼容的原生视频流');
      }

      const codecsMap = (res && res.codecs) || {};
      const pickedCodec = String(codecsMap[picked.rawKey] || '').toLowerCase().trim();
      const pickedIsH264 = pickedCodec === 'h264' || pickedCodec === 'avc' || pickedCodec === 'avc1';

      activeQuality = picked.quality;
      renderQualityMenu(res);
      scheduleDelayedLoader();

      video.controls = false;
      canvas.style.display = 'none';

      let handled = false;
      const switchToWasmFromNative = () => {
        if (myGen !== pipelineGen || handled || wasmActive) return;
        handled = true;
        if (!pickedIsH264) {
          try { localStorage.setItem('fm_native_hevc_ok', '0'); } catch (_) {}
        }
        console.warn('Native HEVC fallback to WASM soft decode for quality:', activeQuality);
        startWasmSoftDecode(res, {
          preferredQuality: activeQuality,
          resumeTimeSec,
          autoResume
        });
      };
      const verifyFrameWatchdog = () => {
        setTimeout(() => {
          if (myGen === pipelineGen && !handled && !wasmActive && video.videoWidth === 0) {
            switchToWasmFromNative();
          }
        }, 420);
      };

      const targetVideo = video;
      const onMeta = () => {
        targetVideo.removeEventListener('loadedmetadata', onMeta);
        if (myGen !== pipelineGen || wasmActive || handled || targetVideo !== video) return;
        if (targetVideo.videoWidth === 0) {
          verifyFrameWatchdog();
        } else if (!pickedIsH264) {
          try { localStorage.setItem('fm_native_hevc_ok', '1'); } catch (_) {}
        }
        if (resumeTimeSec > 0.25 && isFinite(targetVideo.duration) && resumeTimeSec < targetVideo.duration) {
          targetVideo.currentTime = resumeTimeSec;
        }
        try { targetVideo.playbackRate = currentPlaybackRate; } catch (_) {}
        if (resumeTimeSec > 0.25) startAudioPlaybackWithAutoplayFallback(autoResume);
      };
      let revealed = false;
      const revealAfterRealFrame = () => {
        if (revealed || myGen !== pipelineGen || wasmActive || targetVideo !== video) return;
        revealed = true;
        const doFade = () => {
          if (myGen !== pipelineGen || wasmActive || targetVideo !== video) return;
          firstFrameDrawn = true;
          fadeOutSnapshot();
        };
        if (typeof targetVideo.requestVideoFrameCallback === 'function') {
          let settled = false;
          targetVideo.requestVideoFrameCallback(() => {
            if (!settled) {
              settled = true;
              doFade();
            }
          });
          setTimeout(() => {
            if (!settled) {
              settled = true;
              requestAnimationFrame(doFade);
            }
          }, 180);
        } else {
          requestAnimationFrame(() => requestAnimationFrame(doFade));
        }
      };
      const onPlayingReveal = () => {
        targetVideo.removeEventListener('playing', onPlayingReveal);
        revealAfterRealFrame();
      };
      const onCanPlay = () => {
        if (myGen !== pipelineGen || wasmActive || handled || targetVideo !== video) return;
        if (targetVideo.videoWidth > 0) {
          targetVideo.removeEventListener('loadeddata', onCanPlay);
          targetVideo.removeEventListener('canplay', onCanPlay);
          handled = true;
          if (!pickedIsH264) {
            try { localStorage.setItem('fm_native_hevc_ok', '1'); } catch (_) {}
          }
          hideLoader();
          if (autoResume && targetVideo.paused) {
            startAudioPlaybackWithAutoplayFallback(true);
          }
          if (!targetVideo.paused && targetVideo.readyState >= 2) {
            revealAfterRealFrame();
          } else {
            targetVideo.addEventListener('playing', onPlayingReveal);
            setTimeout(onPlayingReveal, 160);
          }
          scheduleNextEpisodesPrefetch(true);
          scheduleNextEpisodePredecode(epNum + 1);
        } else {
          verifyFrameWatchdog();
        }
      };
      const onError = () => {
        targetVideo.removeEventListener('error', onError);
        if (myGen !== pipelineGen || wasmActive || targetVideo !== video) return;
        if (handled && stationPlaybackTicket) {
          showFatalError('当前播放线路中断');
          return;
        }
        if (!handled) switchToWasmFromNative();
      };

      targetVideo.addEventListener('loadedmetadata', onMeta);
      targetVideo.addEventListener('loadeddata', onCanPlay);
      targetVideo.addEventListener('canplay', onCanPlay);
      targetVideo.addEventListener('playing', verifyFrameWatchdog, { once: true });
      targetVideo.addEventListener('error', onError);

      nativeUiTimer = setInterval(() => {
        if (myGen === pipelineGen && !wasmActive) {
          syncControlsUI();
        }
      }, 250);

      targetVideo.autoplay = autoResume && resumeTimeSec <= 0.25;
      targetVideo.src = picked.url;
      targetVideo.load();
      if (resumeTimeSec <= 0.25) startAudioPlaybackWithAutoplayFallback(autoResume);
    }

    async function switchQuality(targetQuality) {
      if (!currentStreamResult) return;
      const cleanQ = String(targetQuality || '').toUpperCase();
      if (!cleanQ || cleanQ === activeQuality) return;

      const savedTime = isFinite(video.currentTime) ? video.currentTime : 0;
      const wasPaused = video.paused;
      try { localStorage.setItem('fm_preferred_quality', cleanQ); } catch (_) {}

      const rawKey = findStreamKeyIgnoreCase(currentStreamResult.streams, cleanQ);
      if (!rawKey) return;
      const codec = String((currentStreamResult.codecs && currentStreamResult.codecs[rawKey]) || '').toLowerCase().trim();
      const isH264 = codec === 'h264' || codec === 'avc' || codec === 'avc1';
      const canNativeHevc = isH264 ? true : await probeNativeHevcFast();

      if (isH264 || canNativeHevc) {
        startNativePlayback(currentStreamResult, isH264 ? rawKey : '', {
          preferredQuality: cleanQ,
          resumeTimeSec: savedTime,
          autoResume: !wasPaused
        });
      } else {
        startWasmSoftDecode(currentStreamResult, {
          preferredQuality: cleanQ,
          resumeTimeSec: savedTime,
          autoResume: !wasPaused
        });
      }
    }

    btnPrev.addEventListener('click', (e) => {
      e.stopPropagation();
      sendEpisodeCommand('prev');
    });
    btnNext.addEventListener('click', (e) => {
      e.stopPropagation();
      sendEpisodeCommand('next');
    });
    btnPlay.addEventListener('click', (e) => {
      e.stopPropagation();
      window.togglePlay();
      showFeedback(video.paused ? '▶' : '⏸');
    });
    btnMute.addEventListener('click', (e) => {
      e.stopPropagation();
      video.muted = !video.muted;
      syncControlsUI();
      unmuteBtn.style.display = 'none';
    });
    btnFs.addEventListener('click', (e) => {
      e.stopPropagation();
      document.title = 'mygo:toggle-fullscreen:' + Date.now();
    });

    btnSpeed.addEventListener('click', (e) => {
      e.stopPropagation();
      const opening = !speedMenu.classList.contains('open');
      closeAllMenus();
      if (opening) {
        renderSpeedMenu();
        speedMenu.classList.add('open');
        wakeControls(true);
      }
    });
    btnQuality.addEventListener('click', (e) => {
      e.stopPropagation();
      const opening = !qualityMenu.classList.contains('open');
      closeAllMenus();
      if (opening) {
        renderQualityMenu(currentStreamResult);
        qualityMenu.classList.add('open');
        wakeControls(true);
      }
    });
    playerControls.addEventListener('click', (e) => e.stopPropagation());

    seekBar.addEventListener('input', () => {
      isSeekingSlider = true;
      const val = parseFloat(seekBar.value) || 0;
      const dur = isFinite(video.duration) && video.duration > 0 ? video.duration : 0;
      timeLabel.textContent = formatTime(val) + ' / ' + formatTime(dur);
      if (progressPlayed && dur > 0) {
        progressPlayed.style.width = Math.min(100, Math.max(0, (val / dur) * 100)) + '%';
      }
      wakeControls(true);
    });
    seekBar.addEventListener('change', () => {
      const target = parseFloat(seekBar.value) || 0;
      isSeekingSlider = false;
      video.currentTime = target;
      if (video.paused) {
        video.play().catch(() => {});
      }
      wakeControls(false);
    });

    if (progressWrapper) {
      progressWrapper.addEventListener('mousemove', (e) => {
        const rect = progressWrapper.getBoundingClientRect();
        if (rect.width <= 0) return;
        const dur = isFinite(video.duration) && video.duration > 0 ? video.duration : 0;
        const offsetX = Math.max(0, Math.min(rect.width, e.clientX - rect.left));
        const hoverPct = offsetX / rect.width;
        const hoverSec = hoverPct * dur;
        if (seekTooltip) {
          seekTooltip.textContent = formatTime(hoverSec);
          seekTooltip.style.left = offsetX + 'px';
          seekTooltip.classList.add('active');
        }
      });
      progressWrapper.addEventListener('mouseleave', () => {
        if (seekTooltip) seekTooltip.classList.remove('active');
      });
    }

    let wheelAccum = 0;
    let lastWheelNavAt = 0;
    let wheelResetTimer = null;
    window.addEventListener('wheel', (e) => {
      if (isAnyMenuOpen()) return;
      const rawDelta = e.deltaY;
      const normalized = e.deltaMode === 1 ? rawDelta * 30 : rawDelta;
      wheelAccum += normalized;
      clearTimeout(wheelResetTimer);
      wheelResetTimer = setTimeout(() => { wheelAccum = 0; }, 300);
      const now = Date.now();
      if (Math.abs(wheelAccum) >= 20 && (now - lastWheelNavAt > 380)) {
        lastWheelNavAt = now;
        if (wheelAccum > 0) {
          sendEpisodeCommand('next');
        } else if (epNum > 1) {
          sendEpisodeCommand('prev');
        }
        wheelAccum = 0;
      }
    }, { passive: false, capture: true });

    let longPressTimer = null;
    let isBoosting = false;
    let boostOrigRate = 1.0;
    let pressStartX = 0;
    let pressStartY = 0;
    let cancelClickDueToBoost = false;

    function startBoost() {
      if (isBoosting || video.paused) return;
      isBoosting = true;
      boostOrigRate = currentPlaybackRate;
      cancelClickDueToBoost = true;
      const targetRate = boostOrigRate >= 2.0 ? 3.0 : 2.0;
      try { video.playbackRate = targetRate; } catch (_) {}
      if (activeWorker) {
        try { activeWorker.postMessage({ type: 'rate', rate: targetRate }); } catch (_) {}
      }
      if (boostIndicator) {
        boostIndicator.textContent = '⚡ ' + targetRate.toFixed(1) + 'X 极速快进中';
        boostIndicator.classList.add('active');
      }
    }

    function stopBoost() {
      if (longPressTimer) {
        clearTimeout(longPressTimer);
        longPressTimer = null;
      }
      if (!isBoosting) return;
      isBoosting = false;
      try { video.playbackRate = boostOrigRate; } catch (_) {}
      if (activeWorker) {
        try { activeWorker.postMessage({ type: 'rate', rate: boostOrigRate }); } catch (_) {}
      }
      if (boostIndicator) boostIndicator.classList.remove('active');
    }

    window.addEventListener('mouseup', () => stopBoost());
    window.addEventListener('blur', () => stopBoost());

    stageEl.addEventListener('mousedown', (e) => {
      if (e.button !== 0) return;
      if (e.target.closest('.player-controls') || e.target.closest('.unmute-chip') || isAnyMenuOpen()) return;
      pressStartX = e.clientX;
      pressStartY = e.clientY;
      longPressTimer = setTimeout(() => {
        startBoost();
      }, 350);
    });

    stageEl.addEventListener('mouseup', () => stopBoost());
    stageEl.addEventListener('mouseleave', () => {
      stopBoost();
      if (!video.paused && !isSeekingSlider && !isAnyMenuOpen()) {
        stageEl.classList.add('controls-hidden');
      }
    });
    stageEl.addEventListener('mousemove', (e) => {
      wakeControls(false);
      if (longPressTimer && !isBoosting) {
        if (Math.hypot(e.clientX - pressStartX, e.clientY - pressStartY) > 8) {
          clearTimeout(longPressTimer);
          longPressTimer = null;
        }
      }
    });

    stageEl.addEventListener('click', (e) => {
      if (cancelClickDueToBoost) {
        cancelClickDueToBoost = false;
        return;
      }
      if (e.target.closest('.player-controls') || e.target.closest('.unmute-chip')) return;
      if (isAnyMenuOpen()) {
        closeAllMenus();
        wakeControls(false);
        return;
      }
      if (clickToggleTimer) {
        clearTimeout(clickToggleTimer);
        clickToggleTimer = null;
        return;
      }
      clickToggleTimer = setTimeout(() => {
        clickToggleTimer = null;
        window.togglePlay();
        showFeedback(video.paused ? '⏸' : '▶');
      }, 210);
    });

    stageEl.addEventListener('dblclick', (e) => {
      if (e.target.closest('.player-controls') || e.target.closest('.unmute-chip')) return;
      if (clickToggleTimer) {
        clearTimeout(clickToggleTimer);
        clickToggleTimer = null;
      }
      document.title = 'mygo:toggle-fullscreen:' + Date.now();
    });

    document.addEventListener('keydown', (e) => {
      if (e.target && (e.target.tagName === 'INPUT' || e.target.tagName === 'TEXTAREA')) return;
      wakeControls(false);
      if (e.code === 'Space') {
        e.preventDefault();
        window.togglePlay();
        showFeedback(video.paused ? '⏸' : '▶');
      } else if (e.code === 'ArrowRight') {
        e.preventDefault();
        const dur = isFinite(video.duration) && video.duration > 0 ? video.duration : 99999;
        video.currentTime = Math.min(dur, (video.currentTime || 0) + 5);
        showFeedback('+5s ⏩', true);
      } else if (e.code === 'ArrowLeft') {
        e.preventDefault();
        video.currentTime = Math.max(0, (video.currentTime || 0) - 5);
        showFeedback('-5s ⏪', true);
      } else if (e.code === 'ArrowUp') {
        e.preventDefault();
        showFeedback('上一集 ⏮', true);
        sendEpisodeCommand('prev');
      } else if (e.code === 'ArrowDown') {
        e.preventDefault();
        showFeedback('下一集 ⏭', true);
        sendEpisodeCommand('next');
      } else if (e.key === 'f' || e.key === 'F') {
        e.preventDefault();
        document.title = 'mygo:toggle-fullscreen:' + Date.now();
      } else if (e.key === 'm' || e.key === 'M') {
        e.preventDefault();
        video.muted = !video.muted;
        syncControlsUI();
        showFeedback(video.muted ? '静音 🔇' : '声音 🔊', true);
      } else if (e.code === 'Escape') {
        e.preventDefault();
        document.title = 'mygo:exit-fullscreen:' + Date.now();
      } else if (['1', '2', '3', '4'].includes(e.key)) {
        const rateMap = { '1': 1.0, '2': 1.25, '3': 1.5, '4': 2.0 };
        const r = rateMap[e.key];
        if (r) {
          applyPlaybackRate(r);
          showFeedback(r + 'x 倍速', true);
        }
      }
    });

    function launchResolvedStream(res, preferredQ, syncOnly, options = {}) {
      currentStreamResult = res;
      const h264Key = hasH264Stream(res);
      const prefKey = preferredQ ? findStreamKeyIgnoreCase(res.streams, preferredQ) : '';
      const prefCodec = prefKey ? String((res.codecs && res.codecs[prefKey]) || '').toLowerCase().trim() : '';
      const prefIsH264 = prefCodec === 'h264' || prefCodec === 'avc' || prefCodec === 'avc1';
      const canNativeHevc = (h264Key || prefIsH264) ? true : supportsNativeHevc();
      if (syncOnly && !(h264Key || prefIsH264)) {
        probeNativeHevcFast().catch(() => {});
      }

      if (prefKey) {
        if (prefIsH264 || canNativeHevc) {
          startNativePlayback(res, prefIsH264 ? prefKey : h264Key, { ...options, preferredQuality: prefKey.toUpperCase() });
        } else {
          startWasmSoftDecode(res, { ...options, preferredQuality: prefKey.toUpperCase() });
        }
        return;
      }

      if (h264Key || canNativeHevc) {
        startNativePlayback(res, h264Key, options);
      } else {
        startWasmSoftDecode(res, options);
      }
    }

    async function initPlayer() {
      renderSpeedMenu();
      scheduleDelayedLoader();
      let preferredQ = '';
      try { preferredQ = localStorage.getItem('fm_preferred_quality') || ''; } catch (_) {}
      const playbackOptions = { resumeTimeSec: initialResumeSecond };

      // 0ms fast path when server already SSR-injected a warmed stream payload
      if (initialPreloadedStream && initialPreloadedStream.code === 0 && initialPreloadedStream.streams) {
        try {
          const fastFiltered = filterCompatibleStreams(initialPreloadedStream);
          if (Object.keys(fastFiltered.streams).length > 0) {
            launchResolvedStream(fastFiltered, preferredQ, true, playbackOptions);
            return;
          }
        } catch (_) {}
      }

      const maxRetries = 3;
      for (let attempt = 1; attempt <= maxRetries; attempt++) {
        try {
          const res = await resolvePlaybackRoutes();
          launchResolvedStream(res, preferredQ, false, playbackOptions);
          if (res.stationGateway && directPlayback) {
            directPlayback.then(directRes => {
              if (directRes && directRes.streams && Object.keys(directRes.streams).length > 0 && !firstFrameDrawn) {
                console.log('⚡ 平滑升级至本地原生多管线直拉流:', directRes);
                launchResolvedStream(directRes, preferredQ, false, playbackOptions);
              }
            }).catch(() => {});
          }
          return;
        } catch (err) {
          console.warn('Attempt ' + attempt + ' failed:', err);
          if ((err && err.isFatalCodec) || attempt >= maxRetries) {
            showFatalError('暂无可播放源: ' + (err && err.message ? err.message : String(err)));
            return;
          }
          await new Promise(r => setTimeout(r, 350));
        }
      }
    }

    initPlayer();
  </script>
</body>
</html>`

var titleEpSuffixRegex = regexp.MustCompile(`\s*-\s*第\s*\d+\s*集\s*$`)

func buildTheaterStreamPayload(sr *StreamResult) map[string]interface{} {
	if sr == nil || len(sr.Streams) == 0 {
		return nil
	}
	playURL := sr.Streams["1080P"]
	if playURL == "" {
		playURL = sr.Streams["1080p"]
	}
	if playURL == "" {
		playURL = sr.Streams["720P"]
	}
	if playURL == "" {
		playURL = sr.Streams["720p"]
	}
	if playURL == "" {
		for _, u := range sr.Streams {
			playURL = u
			break
		}
	}
	return map[string]interface{}{
		"code":            0,
		"series_id":       sr.SeriesID,
		"episode":         sr.Episode,
		"playUrl":         playURL,
		"streams":         sr.Streams,
		"codecs":          sr.Codecs,
		"backup_urls":     sr.BackupURLs,
		"content_key_hex": sr.ContentKeyHex,
		"default_quality": sr.DefaultQuality,
		"cached":          true,
	}
}

func pickPreloadCandidateURLs(sr *StreamResult) ([]string, string) {
	if sr == nil || len(sr.Streams) == 0 || strings.TrimSpace(sr.ContentKeyHex) == "" {
		return nil, ""
	}
	var chosenKey string
	for k, c := range sr.Codecs {
		lc := strings.ToLower(strings.TrimSpace(c))
		if (lc == "h264" || lc == "avc" || lc == "avc1") && sr.Streams[k] != "" {
			chosenKey = k
			break
		}
	}
	if chosenKey == "" {
		for _, q := range []string{"1080P", "1080p", "720P", "720p", "540P", "540p", "480P", "480p"} {
			if sr.Streams[q] != "" {
				chosenKey = q
				break
			}
		}
	}
	if chosenKey == "" {
		for k, u := range sr.Streams {
			if u != "" {
				chosenKey = k
				break
			}
		}
	}
	if chosenKey == "" {
		return nil, ""
	}
	cands := []string{sr.Streams[chosenKey]}
	for _, bu := range sr.BackupURLs[chosenKey] {
		if bu != "" && bu != sr.Streams[chosenKey] {
			cands = append(cands, bu)
		}
	}
	return cands, sr.ContentKeyHex
}

// PrewarmUpcomingEpisodes triggers background sliding-window lookahead prewarm for subsequent episodes.
func (s *LocalStreamServer) PrewarmUpcomingEpisodes(ctx context.Context, dramaID, sid string, currentEp int, lookahead int) {
	if s == nil || currentEp < 1 || lookahead < 1 {
		return
	}
	targetSID := sid
	if targetSID == "" {
		targetSID = strings.TrimPrefix(dramaID, "drama-")
	}
	dramaNum, _ := strconv.ParseInt(targetSID, 10, 64)
	if dramaNum <= 0 {
		return
	}

	// 稍作让路防抖，让当前集的首帧和首包优先占领带宽
	select {
	case <-ctx.Done():
		return
	case <-time.After(150 * time.Millisecond):
	}

	for offset := 1; offset <= lookahead; offset++ {
		select {
		case <-ctx.Done():
			return
		default:
		}
		nextEp := currentEp + offset

		// 1. 检查 TTL 缓存，如果已存在则复用
		var nextRes *StreamResult
		if cached, ok := globalTTLCache.Get(targetSID, nextEp); ok && cached != nil {
			nextRes = cached
		} else if cached, ok := globalTTLCache.Get(dramaID, nextEp); ok && cached != nil {
			nextRes = cached
		}

		// 2. 如果未命中 TTL 缓存，调用本地 4 层漏斗解析
		if nextRes == nil {
			pCtx, pCancel := context.WithTimeout(ctx, 10*time.Second)
			res, err := ResolveLocalDramaStreamWithFallback(pCtx, dramaNum, nextEp, "")
			pCancel()
			if err == nil && res != nil {
				nextRes = res
				log.Printf("⚡ [UpcomingPrewarm] Pre-resolved upcoming drama=%d ep=%d (streams=%d key=%t)", dramaNum, nextEp, len(res.Streams), res.ContentKeyHex != "")
			}
		}

		// 3. 预充首包入 headCache（第 N+1 集预充 4MB，第 N+2 集预充 1MB）
		if nextRes != nil {
			if cands, keyHex := pickPreloadCandidateURLs(nextRes); len(cands) > 0 {
				preheatBytes := int64(2 << 20)
				if offset == 1 {
					preheatBytes = int64(4 << 20) // 下 1 集预充 4MB 首包
				} else {
					preheatBytes = int64(1 << 20) // 下 2 集预充 1MB 首包
				}
				hCtx, hCancel := context.WithTimeout(ctx, 12*time.Second)
				loaded, pErr := s.PreloadCencHead(hCtx, cands, keyHex, preheatBytes)
				hCancel()
				if pErr == nil && loaded > 0 {
					log.Printf("⚡ [UpcomingPrewarm] Preloaded headCache drama=%d ep=%d (%d KB)", dramaNum, nextEp, loaded/1024)
				}
			}
		}

		// 集与集之间平滑调度
		time.Sleep(150 * time.Millisecond)
	}
}

func (s *LocalStreamServer) handleTheaterPage(w http.ResponseWriter, r *http.Request) {
	dramaID := strings.TrimSpace(r.URL.Query().Get("drama_id"))
	ep := strings.TrimSpace(r.URL.Query().Get("ep"))
	if ep == "" {
		ep = "1"
	}
	epNum, _ := strconv.Atoi(ep)
	if epNum <= 0 {
		epNum = 1
	}
	title := r.URL.Query().Get("title")
	if title == "" {
		title = "闪影短剧"
	}
	seriesTitle := strings.TrimSpace(r.URL.Query().Get("series_title"))
	if seriesTitle == "" && title != "闪影短剧" {
		seriesTitle = strings.TrimSpace(titleEpSuffixRegex.ReplaceAllString(title, ""))
	}

	// Server-Side Inlining (SSR Boot): inject cached identity, official series_id, VIDs, and warmed stream
	// directly into the page so instant playback triggers synchronously before any extra localhost RTT.
	bootData := map[string]interface{}{}
	if id := GetRegisteredDeviceIdentity(); id != nil && id.DeviceID != "" && id.IID != "" {
		bootData["identity"] = map[string]interface{}{
			"registered": true,
			"device_id":  id.DeviceID,
			"iid":        id.IID,
			"cdid":       id.CDID,
			"openudid":   id.OpenUDID,
		}
	}

	sid := strings.TrimPrefix(dramaID, "drama-")
	if !numericIDRegex.MatchString(sid) {
		sid = ""
		s.seriesMapMu.RLock()
		mapped := strings.TrimSpace(s.seriesMap[dramaID])
		s.seriesMapMu.RUnlock()
		if numericIDRegex.MatchString(mapped) {
			sid = mapped
		}
	}
	if sid != "" {
		bootData["seriesId"] = sid
		vidListCacheMu.RLock()
		cachedVids := vidListCache[sid]
		vidListCacheMu.RUnlock()
		if len(cachedVids) > 0 {
			bootData["vids"] = cachedVids
		} else {
			// Kick off VID scraping in parallel while WebView loads HTML/JS.
			_, pbCtx := s.PlaybackContext()
			go func(ctx context.Context, targetSID string) {
				_, _ = FetchDramaEpisodeVIDsContext(ctx, targetSID)
			}(pbCtx, sid)
		}
	}

	var preloadedPayload interface{}
	var streamRes *StreamResult
	if dramaID != "" {
		if cached, ok := globalTTLCache.Get(dramaID, epNum); ok && cached != nil {
			streamRes = cached
		}
	}
	if streamRes == nil && sid != "" && sid != dramaID {
		if cached, ok := globalTTLCache.Get(sid, epNum); ok && cached != nil {
			streamRes = cached
		}
	}
	if streamRes != nil {
		if p := buildTheaterStreamPayload(streamRes); p != nil {
			preloadedPayload = p
			// Ensure headCache starts warming immediately in parallel with browser page parse.
			if cands, keyHex := pickPreloadCandidateURLs(streamRes); len(cands) > 0 {
				_, pbCtx := s.PlaybackContext()
				go func(ctx context.Context, urls []string, key string, sidStr string, ep int) {
					pCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
					defer cancel()
					if _, err := s.PreloadCencHead(pCtx, urls, key, 2<<20); err != nil && sidStr != "" {
						ReportBadGatewayStream(sidStr, ep, "")
					}
				}(pbCtx, cands, keyHex, sid, epNum)
			}
		}
	}

	dramaIDJSON, _ := json.Marshal(dramaID)
	seriesTitleJSON, _ := json.Marshal(seriesTitle)
	epJSON, _ := json.Marshal(ep)
	bootJSON, _ := json.Marshal(bootData)
	preloadedJSON, _ := json.Marshal(preloadedPayload)
	ticket := r.URL.Query().Get("station_ticket")
	if attempt := s.theaterGatewayFor(ticket); attempt == nil || attempt.drama != dramaID || attempt.number != epNum || !s.validTheaterGatewayRequest(r) {
		ticket = ""
	}
	ticketJSON, _ := json.Marshal(ticket)

	replacer := strings.NewReplacer(
		"__TITLE__", html.EscapeString(title),
		"__DRAMA_ID_JSON__", string(dramaIDJSON),
		"__SERIES_TITLE_JSON__", string(seriesTitleJSON),
		"__EP_NUM_JSON__", string(epJSON),
		"__INITIAL_BOOT_JSON__", string(bootJSON),
		"__PRELOADED_STREAM_JSON__", string(preloadedJSON),
		"__STATION_PLAYBACK_TICKET__", string(ticketJSON),
	)
	page := replacer.Replace(theaterHTMLTemplate)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(page))

	// ⚡ 启动向后滑动窗口静默预热：在后台自动预解析并预充下 2 集视频数据入内存 headCache
	_, pbCtx := s.PlaybackContext()
	go s.PrewarmUpcomingEpisodes(pbCtx, dramaID, sid, epNum, 2)
}

// UpstreamSearchItem models one normalized drama candidate returned by the client rule-engine search worker.
type UpstreamSearchItem struct {
	SeriesID     string   `json:"series_id"`
	Title        string   `json:"title"`
	CoverURL     string   `json:"cover"`
	Category     string   `json:"category"`
	Tags         []string `json:"tags"`
	EpisodeCount int      `json:"episode_cnt"`
	PlayCount    int64    `json:"play_cnt"`
	Description  string   `json:"description"`
	FirstEpVID   string   `json:"first_ep_vid"`
}

// UpstreamSearchResult represents the response delivered to a pending Go search request.
type UpstreamSearchResult struct {
	Items []*DramaItem
	Err   string
}

var novelPicHashRegex = regexp.MustCompile(`/novel-pic/([0-9a-fA-F]{16,64})`)

// normalizeSearchCoverURL converts .heic signed CDN covers into direct JPEG CDN URLs decodable by the desktop UI.
func normalizeSearchCoverURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	if strings.Contains(u, ".heic") {
		if m := novelPicHashRegex.FindStringSubmatch(u); len(m) >= 2 {
			return fmt.Sprintf("https://p3-novel.byteimg.com/novel-pic/%s~tplv-shrink:640:0.image", m[1])
		}
	}
	return u
}

// ConvertUpstreamSearchItems maps raw upstream search nodes into cached DramaItem records ready for theater playback.
func ConvertUpstreamSearchItems(raw []UpstreamSearchItem) []*DramaItem {
	out := make([]*DramaItem, 0, len(raw))
	seen := make(map[int64]bool, len(raw))
	for _, it := range raw {
		sid := strings.TrimSpace(it.SeriesID)
		if !numericIDRegex.MatchString(sid) {
			continue
		}
		title := strings.TrimSpace(strings.Trim(it.Title, "[]"))
		if title == "" {
			continue
		}
		id := stableDramaUIID(sid)
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true

		cat := strings.TrimSpace(it.Category)
		if cat == "" {
			cat = "精选"
		}
		epCnt := it.EpisodeCount
		if epCnt <= 0 {
			epCnt = 1
		}
		tags := make([]string, 0, len(it.Tags))
		for _, tg := range it.Tags {
			if cleaned := strings.TrimSpace(tg); cleaned != "" {
				tags = append(tags, cleaned)
			}
		}

		d := &DramaItem{
			ID:           id,
			CloudDramaID: sid,
			Title:        title,
			Category:     cat,
			Tags:         tags,
			PlayCount:    it.PlayCount,
			EpisodeCount: epCnt,
			CoverURL:     normalizeSearchCoverURL(it.CoverURL),
			Description:  strings.TrimSpace(it.Description),
			Origin:       OriginCloud,
			StreamMode:   "全网直连检索 · 方案 A 直拉",
		}
		SaveDrama(d)
		out = append(out, d)
	}
	return out
}

// RegisterPendingSearch allocates a one-shot response channel for an async WebView search execution.
func (s *LocalStreamServer) RegisterPendingSearch(reqID string) <-chan UpstreamSearchResult {
	ch := make(chan UpstreamSearchResult, 1)
	s.pendingSearchesMu.Lock()
	if s.pendingSearches == nil {
		s.pendingSearches = make(map[string]chan UpstreamSearchResult)
	}
	s.pendingSearches[reqID] = ch
	s.pendingSearchesMu.Unlock()
	return ch
}

// CancelPendingSearch removes a timed-out or superseded pending search entry.
func (s *LocalStreamServer) CancelPendingSearch(reqID string) {
	s.pendingSearchesMu.Lock()
	delete(s.pendingSearches, reqID)
	s.pendingSearchesMu.Unlock()
}

func (s *LocalStreamServer) handleSearchCommit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var payload struct {
		ReqID string               `json:"req_id"`
		Items []UpstreamSearchItem `json:"items"`
		Error string               `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&payload); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	items := ConvertUpstreamSearchItems(payload.Items)

	s.pendingSearchesMu.Lock()
	ch, ok := s.pendingSearches[payload.ReqID]
	if ok {
		delete(s.pendingSearches, payload.ReqID)
	}
	s.pendingSearchesMu.Unlock()

	if ok && ch != nil {
		select {
		case ch <- UpstreamSearchResult{Items: items, Err: payload.Error}:
		default:
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"code":0}`))
}

const searchWorkerHTMLTemplate = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="UTF-8">
  <title>FlashMusic Search Worker</title>
  <script src="/rules/engine-rules.js"></script>
</head>
<body>
  <script>
    const REQ_ID = __REQ_ID_JSON__;
    const KEYWORD = __KEYWORD_JSON__;

    async function gzipText(text) {
      if (typeof CompressionStream === 'function') {
        const stream = new Blob([text]).stream().pipeThrough(new CompressionStream('gzip'));
        const ab = await new Response(stream).arrayBuffer();
        return new Uint8Array(ab);
      }
      throw new Error('Browser lacks CompressionStream');
    }

    async function fetchJsonSafe(url, opts) {
      const r = await fetch(url, opts);
      return await r.json();
    }

    async function callProxyOfficial(spec) {
      const resp = await fetch('/api/v1/client/proxy_official', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          url: spec.url,
          method: spec.method || 'GET',
          headers: spec.headers || {},
          body_base64: spec.body_base64 || ''
        })
      });
      return await resp.json();
    }

    async function ensureSearchIdentity(forceNew) {
      try {
        const d = await fetchJsonSafe(forceNew ? '/api/v1/client/device_identity?force=1' : '/api/v1/client/device_identity');
        if (d && d.registered && d.device_id && d.iid) {
          return d;
        }
      } catch (_) {}

      for (let i = 0; i < 2; i++) {
        try {
          const reg = window.HongguoRuleEngine.buildRegisterPayloadJson();
          const gzBytes = await gzipText(reg.jsonText);
          const reqSpec = window.HongguoRuleEngine.encryptRegisterRequest(gzBytes, reg.now);
          const proxyRes = await callProxyOfficial(reqSpec);
          if (!proxyRes.ok || !proxyRes.text || !proxyRes.text.trim()) {
            throw new Error('empty reg response');
          }
          const identity = window.HongguoRuleEngine.parseRegisterResponse(proxyRes.text, reg.cdid, reg.openudid);
          await fetchJsonSafe('/api/v1/client/device_identity', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(identity)
          });
          await new Promise(r => setTimeout(r, 150));
          return identity;
        } catch (err) {
          if (i === 1) throw err;
          await new Promise(r => setTimeout(r, 200));
        }
      }
      throw new Error('register failed');
    }

    function preserveBigIds(raw) {
      return String(raw || '').replace(/("(?:book_id|series_id|video_id|vid|first_chapter_item_id|episode_id|item_id)"\s*:\s*)(-?\d{16,})(?=\s*[,}\]])/g, '$1"$2"');
    }

    function extractSearchItems(rawText) {
      const data = JSON.parse(preserveBigIds(rawText));
      const tabs = Array.isArray(data && data.search_tabs) ? data.search_tabs : [];
      const nodes = [];
      for (const tab of tabs) {
        if (Array.isArray(tab && tab.data)) {
          for (const n of tab.data) nodes.push(n);
        }
      }
      if (Array.isArray(data && data.data)) {
        for (const n of data.data) nodes.push(n);
      }

      const items = [];
      const seen = new Set();
      for (const node of nodes) {
        if (!node || typeof node !== 'object') continue;
        const books = Array.isArray(node.book_data) ? node.book_data : [node];
        for (const b of books) {
          if (!b || typeof b !== 'object') continue;
          const vd = Array.isArray(b.video_data) ? b.video_data[0] : b.video_data;
          if (!vd || typeof vd !== 'object') continue;
          const sid = String(vd.series_id || b.series_id || b.book_id || '').trim();
          if (!/^\d{10,30}$/.test(sid) || seen.has(sid)) continue;
          const epCnt = Number(vd.episode_cnt || 0) || 0;
          const contentType = Number(vd.content_type || 0) || 0;
          if (epCnt <= 1 && contentType !== 1004) continue;
          const title = String(
            vd.title ||
            b.book_name ||
            b.title ||
            (b.search_high_light && b.search_high_light.title && b.search_high_light.title.text) ||
            ''
          ).trim();
          if (!title) continue;

          seen.add(sid);
          let category = '';
          const tags = [];
          try {
            const schema = typeof vd.category_schema === 'string' ? JSON.parse(vd.category_schema) : vd.category_schema;
            if (Array.isArray(schema)) {
              for (const cs of schema) {
                const nm = String((cs && cs.name) || '').trim();
                if (nm) {
                  if (!category) category = nm;
                  if (tags.indexOf(nm) === -1 && tags.length < 4) tags.push(nm);
                }
              }
            }
          } catch (_) {}

          if (Array.isArray(vd.rec_tags)) {
            for (const rt of vd.rec_tags) {
              const nm = String((rt && rt.content) || '').trim();
              if (nm && tags.indexOf(nm) === -1 && tags.length < 4) {
                tags.push(nm);
              }
            }
          }

          items.push({
            series_id: sid,
            title: title,
            cover: String(vd.cover || vd.thumb_url || b.thumb_url || '').trim(),
            category: category || '精选',
            tags: tags,
            episode_cnt: epCnt > 0 ? epCnt : 1,
            play_cnt: Number(vd.play_cnt || 0) || 0,
            description: String(vd.rec_text || vd.sub_title || '').trim(),
            first_ep_vid: String(vd.vid || '').trim()
          });
        }
      }
      return items;
    }

    async function runSearchWorker() {
      let items = [];
      let errMsg = '';
      try {
        if (!KEYWORD || !window.HongguoRuleEngine || typeof window.HongguoRuleEngine.buildSearchRequest !== 'function') {
          throw new Error('search engine unavailable');
        }
        for (let attempt = 0; attempt < 2; attempt++) {
          const identity = await ensureSearchIdentity(attempt > 0);
          const spec = window.HongguoRuleEngine.buildSearchRequest(KEYWORD, identity, 1);
          const resp = await callProxyOfficial(spec);
          if (resp && resp.ok && resp.text && resp.text.trim()) {
            items = extractSearchItems(resp.text);
            break;
          }
          if (attempt === 1) {
            errMsg = 'empty upstream search response';
          }
        }
      } catch (err) {
        errMsg = err && err.message ? err.message : String(err);
      }

      try {
        await fetch('/api/v1/client/search_commit', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ req_id: REQ_ID, items: items, error: errMsg })
        });
      } catch (_) {}
    }

    window.addEventListener('DOMContentLoaded', runSearchWorker);
  </script>
</body>
</html>`

func (s *LocalStreamServer) handleSearchWorkerPage(w http.ResponseWriter, r *http.Request) {
	reqID := strings.TrimSpace(r.URL.Query().Get("req_id"))
	keyword := strings.TrimSpace(r.URL.Query().Get("q"))
	reqIDJSON, _ := json.Marshal(reqID)
	keywordJSON, _ := json.Marshal(keyword)
	page := strings.NewReplacer(
		"__REQ_ID_JSON__", string(reqIDJSON),
		"__KEYWORD_JSON__", string(keywordJSON),
	).Replace(searchWorkerHTMLTemplate)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(page))
}

const prewarmHTMLTemplate = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <title>FlashMusic Runtime Prewarm</title>
  <script src="/rules/engine-rules.js"></script>
</head>
<body>
  <script>
    let cachedIdentity = null;
    let activePreloadSeq = 0;

    async function ensurePrewarmIdentity() {
      if (cachedIdentity && cachedIdentity.registered && cachedIdentity.device_id && cachedIdentity.iid) {
        return cachedIdentity;
      }
      try {
        const resp = await fetch('/api/v1/client/device_identity');
        const cur = await resp.json();
        if (cur && cur.registered && cur.device_id && cur.iid) {
          cachedIdentity = cur;
          return cur;
        }
      } catch (_) {}

      if (!window.HongguoRuleEngine || typeof window.HongguoRuleEngine.buildRegisterPayloadJson !== 'function') {
        return null;
      }
      for (let attempt = 0; attempt < 3; attempt++) {
        try {
          const reg = window.HongguoRuleEngine.buildRegisterPayloadJson();
          const raw = new TextEncoder().encode(reg.jsonText);
          let bodyBytes = raw;
          if (typeof CompressionStream !== 'undefined') {
            const stream = new Blob([raw]).stream().pipeThrough(new CompressionStream('gzip'));
            bodyBytes = new Uint8Array(await new Response(stream).arrayBuffer());
          }
          let bin = '';
          for (let i = 0; i < bodyBytes.length; i += 0x8000) {
            bin += String.fromCharCode.apply(null, bodyBytes.subarray(i, Math.min(i + 0x8000, bodyBytes.length)));
          }
          const reqSpec = window.HongguoRuleEngine.encryptRegisterRequest(bodyBytes, reg.now);
          const proxyResp = await fetch('/api/v1/client/proxy_official', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
              url: reqSpec.url,
              method: reqSpec.method || 'POST',
              headers: reqSpec.headers || {},
              body: reqSpec.body || '',
              body_base64: reqSpec.body_base64 || btoa(bin)
            })
          });
          const text = await proxyResp.text();
          if (proxyResp.ok && text && text.trim()) {
            const identity = window.HongguoRuleEngine.parseRegisterResponse(text, reg.cdid, reg.openudid);
            if (identity && identity.registered && identity.device_id && identity.iid) {
              cachedIdentity = identity;
              fetch('/api/v1/client/device_identity', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify(identity)
              }).catch(() => {});
              return identity;
            }
          }
        } catch (_) {}
        await new Promise(r => setTimeout(r, 250 * (attempt + 1)));
      }
      return null;
    }

    function filterPrewarmStreams(res) {
      if (!res || !res.streams) return res;
      const out = { ...res, streams: {}, codecs: {}, backup_urls: {} };
      const codecsMap = res.codecs || {};
      const backupMap = res.backup_urls || {};
      for (const k of Object.keys(res.streams)) {
        const c = String(codecsMap[k] || '').toLowerCase().trim();
        if (c === 'bytevc2' || c === 'vvc') continue;
        out.streams[k] = res.streams[k];
        if (codecsMap[k]) out.codecs[k] = codecsMap[k];
        if (backupMap[k]) out.backup_urls[k] = backupMap[k];
      }
      return out;
    }

    function pickPrewarmStreamUrl(res) {
      const s = (res && res.streams) || {};
      const codecs = (res && res.codecs) || {};
      const backupMap = (res && res.backup_urls) || {};
      let allowNativeHevc = false;
      try { allowNativeHevc = localStorage.getItem('fm_native_hevc_ok') === '1'; } catch (_) {}

      let pickedKey = '';
      for (const k of Object.keys(s)) {
        const c = String(codecs[k] || '').toLowerCase().trim();
        if ((c === 'h264' || c === 'avc' || c === 'avc1') && s[k]) {
          pickedKey = k;
          break;
        }
      }
      if (!pickedKey) {
        const order = allowNativeHevc
          ? ['1080P', '1080p', '720P', '720p', '540P', '540p']
          : ['720P', '720p', '1080P', '1080p', '540P', '540p'];
        for (const q of order) {
          if (s[q]) { pickedKey = q; break; }
        }
      }
      if (!pickedKey) {
        for (const k of Object.keys(s)) {
          if (s[k]) { pickedKey = k; break; }
        }
      }
      if (!pickedKey || !s[pickedKey]) return '';
      if (!res.content_key_hex) return s[pickedKey];
      let u = '/stream/cenc?url=' + encodeURIComponent(s[pickedKey]) + '&key=' + encodeURIComponent(res.content_key_hex);
      const bus = backupMap[pickedKey] || [];
      for (let i = 0; i < bus.length && i < 2; i++) {
        if (bus[i] && bus[i] !== s[pickedKey]) {
          u += '&bu=' + encodeURIComponent(bus[i]);
        }
      }
      return u;
    }

    window.__fmPreloadDrama = async function(dramaId, epNum, seriesTitle) {
      const mySeq = ++activePreloadSeq;
      try {
        if (!dramaId) return;
        epNum = parseInt(epNum || '1', 10) || 1;
        // 1. Check if stream already in TTL cache
        try {
          const r = await fetch('/stream/resolve?drama_id=' + encodeURIComponent(dramaId) + '&ep=' + epNum + '&cache_only=1');
          const cData = await r.json();
          if (mySeq !== activePreloadSeq) return;
          if (cData && cData.code === 0 && cData.streams && Object.keys(cData.streams).length > 0) {
            const url = pickPrewarmStreamUrl(filterPrewarmStreams(cData));
            if (url && url.indexOf('/stream/cenc') >= 0) {
              await fetch('/stream/preload', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ url: url, bytes: 2097152 })
              });
            }
            return;
          }
        } catch (_) {}

        if (!window.HongguoRuleEngine || typeof window.HongguoRuleEngine.buildPlayRequest !== 'function') {
          return;
        }
        const identity = await ensurePrewarmIdentity();
        if (!identity || mySeq !== activePreloadSeq) return;

        let officialSeriesId = '';
        let firstEpVid = '';
        const dm = /^(?:drama-)?(\d{10,30})$/.exec(String(dramaId).trim());
        if (dm) {
          officialSeriesId = dm[1];
        } else {
          try {
            const mr = await fetch('/api/v1/client/series_map?drama_id=' + encodeURIComponent(dramaId));
            const mj = await mr.json();
            if (mj && /^\d{10,30}$/.test(String(mj.series_id || ''))) {
              officialSeriesId = String(mj.series_id);
            }
          } catch (_) {}
          if (!officialSeriesId && seriesTitle && typeof window.HongguoRuleEngine.buildSearchRequest === 'function') {
            const sSpec = window.HongguoRuleEngine.buildSearchRequest(seriesTitle, identity, 1);
            const sr = await fetch('/api/v1/client/proxy_official', {
              method: 'POST',
              headers: { 'Content-Type': 'application/json' },
              body: JSON.stringify({ url: sSpec.url, method: sSpec.method || 'GET', headers: sSpec.headers || {}, body: sSpec.body || '', body_base64: sSpec.body_base64 || '' })
            });
            const st = await sr.text();
            if (sr.ok && st && st.trim()) {
              const ps = JSON.parse(window.HongguoRuleEngine.parseSearchResponse(st, seriesTitle));
              if (ps && ps.code === 0 && /^\d{10,30}$/.test(String(ps.series_id || ''))) {
                officialSeriesId = String(ps.series_id);
                firstEpVid = ps.first_ep_vid ? String(ps.first_ep_vid) : '';
                fetch('/api/v1/client/series_map', {
                  method: 'POST',
                  headers: { 'Content-Type': 'application/json' },
                  body: JSON.stringify({ drama_id: dramaId, series_id: officialSeriesId })
                }).catch(() => {});
              }
            }
          }
        }
        if (!officialSeriesId || mySeq !== activePreloadSeq) return;

        let vids = [];
        try {
          const vr = await fetch('/api/v1/client/episode_vids?drama_id=' + encodeURIComponent(officialSeriesId));
          const vj = await vr.json();
          if (vj && Array.isArray(vj.vids)) vids = vj.vids;
        } catch (_) {}
        if (mySeq !== activePreloadSeq) return;

        const targetVid = (vids.length >= epNum && vids[epNum - 1])
          ? vids[epNum - 1]
          : (epNum === 1 && firstEpVid ? firstEpVid : officialSeriesId);
        const batchVids = [];
        const vidToEpMap = {};
        for (let e = epNum; e <= Math.min(vids.length, epNum + 2); e++) {
          if (vids[e - 1] && !vidToEpMap[vids[e - 1]]) {
            batchVids.push(vids[e - 1]);
            vidToEpMap[vids[e - 1]] = e;
          }
        }
        if (batchVids.length === 0) {
          batchVids.push(targetVid);
          vidToEpMap[targetVid] = epNum;
        }

        const reqData = JSON.parse(window.HongguoRuleEngine.buildPlayRequest(officialSeriesId, batchVids, epNum, identity));
        const trySpec = async (spec) => {
          const pr = await fetch('/api/v1/client/proxy_official', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ url: spec.url, method: spec.method || 'GET', headers: spec.headers || {}, body: spec.body || '', body_base64: spec.body_base64 || '' })
          });
          const pt = await pr.text();
          if (!pr.ok || !pt || !pt.trim()) return null;
          if (Object.keys(vidToEpMap).length > 1 && typeof window.HongguoRuleEngine.parseBatchPlayResponse === 'function') {
            try {
              const bObj = JSON.parse(window.HongguoRuleEngine.parseBatchPlayResponse(pt, officialSeriesId, vidToEpMap));
              if (bObj && bObj.code === 0 && bObj.episodes) {
                for (const ek of Object.keys(bObj.episodes)) {
                  const er = filterPrewarmStreams(bObj.episodes[ek]);
                  if (er && Object.keys(er.streams).length > 0) {
                    fetch('/stream/cache_set', {
                      method: 'POST',
                      headers: { 'Content-Type': 'application/json' },
                      body: JSON.stringify({ series_id: dramaId, episode: parseInt(ek, 10), streams: er.streams, codecs: er.codecs || {}, backup_urls: er.backup_urls || {}, content_key_hex: er.content_key_hex || '', ttl_seconds: er.ttl_seconds || 7200 })
                    }).catch(() => {});
                  }
                }
                if (bObj.episodes[String(epNum)]) {
                  const cur = filterPrewarmStreams(bObj.episodes[String(epNum)]);
                  if (cur && Object.keys(cur.streams).length > 0) return cur;
                }
              }
            } catch (_) {}
          }
          try {
            const single = JSON.parse(window.HongguoRuleEngine.parsePlayResponse(pt, officialSeriesId, targetVid, epNum));
            if (single && single.code === 0 && single.streams && Object.keys(single.streams).length > 0) {
              const f = filterPrewarmStreams(single);
              if (Object.keys(f.streams).length > 0) {
                fetch('/stream/cache_set', {
                  method: 'POST',
                  headers: { 'Content-Type': 'application/json' },
                  body: JSON.stringify({ series_id: dramaId, episode: epNum, streams: f.streams, codecs: f.codecs || {}, backup_urls: f.backup_urls || {}, content_key_hex: f.content_key_hex || '', ttl_seconds: f.ttl_seconds || 7200 })
                }).catch(() => {});
                return f;
              }
            }
          } catch (_) {}
          return null;
        };

        const resolved = (await trySpec(reqData))
          || (reqData.tab_request ? await trySpec(reqData.tab_request) : null)
          || (reqData.shortplay_request ? await trySpec(reqData.shortplay_request) : null);
        if (!resolved || mySeq !== activePreloadSeq) return;

        const preloadUrl = pickPrewarmStreamUrl(resolved);
        if (preloadUrl && preloadUrl.indexOf('/stream/cenc') >= 0) {
          await fetch('/stream/preload', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ url: preloadUrl, bytes: 2097152 })
          });
        }
      } catch (_) {}
    };

    async function prewarmRuntime() {
      try {
        if (localStorage.getItem('fm_native_hevc_ok') == null) {
          const v = document.createElement('video');
          const checks = [
            'video/mp4; codecs="hvc1.1.6.L93.B0"',
            'video/mp4; codecs="hev1.1.6.L93.B0"',
            'video/mp4; codecs="hvc1.1.6.L120.90"'
          ];
          const canPlay = checks.some(c => {
            const res = v.canPlayType(c);
            return res === 'probably' || res === 'maybe';
          });
          if (!canPlay) {
            localStorage.setItem('fm_native_hevc_ok', '0');
          } else if (navigator.mediaCapabilities && typeof navigator.mediaCapabilities.decodingInfo === 'function') {
            const info = await navigator.mediaCapabilities.decodingInfo({
              type: 'file',
              video: { contentType: 'video/mp4; codecs="hvc1.1.6.L93.B0"', width: 1080, height: 1920, bitrate: 1500000, framerate: 30 }
            });
            localStorage.setItem('fm_native_hevc_ok', (info && info.supported === false) ? '0' : '1');
          } else {
            localStorage.setItem('fm_native_hevc_ok', '1');
          }
        }
      } catch (_) {}

      await ensurePrewarmIdentity();
      try {
        const tResp = await fetch('/api/v1/client/prewarm_task');
        const tData = await tResp.json();
        if (tData && tData.has_task && tData.drama_id) {
          await window.__fmPreloadDrama(tData.drama_id, tData.episode || 1, tData.series_title || '');
        }
      } catch (_) {}
    }
    window.addEventListener('DOMContentLoaded', prewarmRuntime);
  </script>
</body>
</html>`

func (s *LocalStreamServer) handlePrewarmPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(prewarmHTMLTemplate))
}
