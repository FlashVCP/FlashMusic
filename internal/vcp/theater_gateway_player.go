package vcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type theaterGatewayAttempt struct {
	sequence uint64
	ctx      context.Context
	ticket   string
	endpoint string
	operator string
	drama    string
	number   int
	start    sync.Once
	done     chan struct{}
	media    theaterGatewayMedia
	err      error
}

func (s *LocalStreamServer) storeTheaterGatewayAttemptLocked(attempt *theaterGatewayAttempt) {
	if s.theaterGateways == nil {
		s.theaterGateways = make(map[string]*theaterGatewayAttempt)
	}
	if len(s.theaterGateways) >= 6 {
		for k, v := range s.theaterGateways {
			if v != s.theaterGateway && k != attempt.ticket {
				delete(s.theaterGateways, k)
				break
			}
		}
	}
	s.theaterGateways[attempt.ticket] = attempt
	s.theaterGateway = attempt
}

func isSupportedGatewayDramaID(id string) bool {
	return strings.HasPrefix(id, "drama-") || strings.HasPrefix(id, "iqiyi-") || strings.HasPrefix(id, "jd-")
}

func (s *LocalStreamServer) theaterURLWithGateway(rawURL, drama string, number int) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme+"://"+u.Host != s.GetBaseURL() || u.Path != "/player/theater" || !stationIdentity(drama) || number < 1 {
		return rawURL
	}
	// Station material can only be requested for the Station catalog identity.
	if !isSupportedGatewayDramaID(drama) {
		return rawURL
	}
	sequence, ctx := s.PlaybackContext()
	endpoint := GetStationEndpoint()
	if endpoint != OriginStationOrigin {
		return rawURL
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return rawURL
	}
	attempt := &theaterGatewayAttempt{
		sequence: sequence, ctx: ctx, ticket: hex.EncodeToString(id[:]),
		endpoint: endpoint, operator: StationOperatorID(), drama: drama, number: number, done: make(chan struct{}),
	}
	s.playbackMu.Lock()
	if s.playbackSeq != sequence || ctx.Err() != nil {
		s.playbackMu.Unlock()
		return rawURL
	}
	s.storeTheaterGatewayAttemptLocked(attempt)
	s.playbackMu.Unlock()
	q := u.Query()
	q.Set("station_ticket", attempt.ticket)
	u.RawQuery = q.Encode()
	return u.String()
}

// AttachTheaterGateway binds the playback page to the current local playback session.
func AttachTheaterGateway(rawURL string, drama *DramaItem, episodeIndex int) string {
	if drama == nil || drama.CloudDramaID == "" {
		return rawURL
	}
	return GetLocalStreamServer().theaterURLWithGateway(rawURL, drama.CloudDramaID, episodeIndex+1)
}

func (s *LocalStreamServer) theaterGatewayFor(ticket string) *theaterGatewayAttempt {
	if ticket == "" {
		return nil
	}
	s.playbackMu.Lock()
	defer s.playbackMu.Unlock()
	var a *theaterGatewayAttempt
	if s.theaterGateways != nil {
		a = s.theaterGateways[ticket]
	}
	if a == nil {
		a = s.theaterGateway
	}
	if a == nil || a.ticket != ticket || a.sequence != s.playbackSeq || a.ctx.Err() != nil ||
		a.endpoint != GetStationEndpoint() || a.operator != StationOperatorID() {
		return nil
	}
	return a
}

func (s *LocalStreamServer) validTheaterGatewayRequest(r *http.Request) bool {
	return "http://"+r.Host == s.GetBaseURL() && r.Header.Get("Sec-Fetch-Site") != "cross-site" &&
		(r.Header.Get("Origin") == "" || r.Header.Get("Origin") == s.GetBaseURL())
}

func (s *LocalStreamServer) handleTheaterGatewayPlayback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet || !s.validTheaterGatewayRequest(r) {
		http.NotFound(w, r)
		return
	}
	attempt := s.theaterGatewayFor(r.URL.Query().Get("ticket"))
	if attempt == nil {
		http.NotFound(w, r)
		return
	}
	attempt.start.Do(func() {
		go func() {
			defer close(attempt.done)
			adapter, err := legacyStationAdapter()
			if err != nil || adapter.baseURL != attempt.endpoint {
				attempt.err = stationError("theater gateway is unavailable")
				return
			}
			attempt.media, attempt.err = adapter.resolveTheaterGateway(attempt.ctx, attempt.operator, attempt.drama, attempt.number)
		}()
	})
	select {
	case <-r.Context().Done():
		return
	case <-attempt.ctx.Done():
		http.NotFound(w, r)
		return
	case <-attempt.done:
	}
	if s.theaterGatewayFor(attempt.ticket) != attempt || attempt.err != nil || !attempt.media.expiresAt.After(time.Now()) {
		http.Error(w, "station playback unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	locator := "/stream/station-media?ticket=" + url.QueryEscape(attempt.ticket)
	streams := make(map[string]string, len(attempt.media.qualities)+1)
	codecs := make(map[string]string, len(attempt.media.qualities)+1)
	for q := range attempt.media.qualities {
		streams[q] = locator + "&quality=" + url.QueryEscape(q)
		codecs[q] = attempt.media.codec
	}
	if len(streams) == 0 {
		streams[attempt.media.quality] = locator
		codecs[attempt.media.quality] = attempt.media.codec
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"code": 0, "stationGateway": true,
		"streams": streams,
		"codecs":  codecs,
	})
}

type theaterCDNPolicyKey struct{}

type theaterCDNPolicy struct {
	client    *http.Client
	userAgent string
}

var theaterMediaRange = regexp.MustCompile(`^bytes=[0-9]+-[0-9]*$`)
var theaterMediaContentRange = regexp.MustCompile(`^bytes ([0-9]+)-([0-9]+)/(\d+|\*)$`)

func validTheaterCDNRange(response *http.Response, start, end, length int64) bool {
	if length <= 0 || length > end-start+1 {
		return false
	}
	if response.StatusCode == http.StatusOK {
		return start == 0
	}
	if response.StatusCode != http.StatusPartialContent {
		return false
	}
	rangeParts := theaterMediaContentRange.FindStringSubmatch(response.Header.Get("Content-Range"))
	if rangeParts == nil {
		return false
	}
	first, startErr := strconv.ParseInt(rangeParts[1], 10, 64)
	last, endErr := strconv.ParseInt(rangeParts[2], 10, 64)
	return startErr == nil && endErr == nil && first == start && last <= end && last-first+1 == length
}

func (s *LocalStreamServer) handleTheaterGatewayMedia(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || !s.validTheaterGatewayRequest(r) {
		http.NotFound(w, r)
		return
	}
	attempt := s.theaterGatewayFor(r.URL.Query().Get("ticket"))
	if attempt == nil {
		http.NotFound(w, r)
		return
	}
	select {
	case <-attempt.done:
	default:
		http.NotFound(w, r)
		return
	}
	media := attempt.media
	if attempt.err != nil || !media.expiresAt.After(time.Now()) || len(media.urls) == 0 {
		http.NotFound(w, r)
		return
	}
	if rangeHeader := r.Header.Get("Range"); rangeHeader != "" && !theaterMediaRange.MatchString(rangeHeader) {
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	ctx, cancel := context.WithDeadline(r.Context(), media.expiresAt)
	defer cancel()
	stop := context.AfterFunc(attempt.ctx, cancel)
	defer stop()
	client := *s.cdnClient
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) < 3 && allowedTheaterGatewayURL(attempt.endpoint, next.URL.String()) {
			return nil
		}
		return http.ErrUseLastResponse
	}
	targetURLs := media.urls
	if reqQuality, ok := normalizeTheaterQuality(r.URL.Query().Get("quality")); ok && reqQuality != media.quality {
		if qURL := media.qualities[reqQuality]; qURL != "" {
			targetURLs = []string{qURL}
		}
	}
	if media.keyHex != "" && r.Method == http.MethodGet {
		ctx = context.WithValue(ctx, theaterCDNPolicyKey{}, theaterCDNPolicy{client: &client, userAgent: media.userAgent})
		key, _ := hex.DecodeString(media.keyHex)
		defer clear(key)
		s.serveCencStream(w, r.WithContext(ctx), targetURLs, key, media.keyHex)
		return
	}
	for _, candidate := range targetURLs {
		upstream, err := http.NewRequestWithContext(ctx, r.Method, candidate, nil)
		if err != nil || ctx.Err() != nil {
			break
		}
		if header := r.Header.Get("Range"); header != "" {
			upstream.Header.Set("Range", header)
		}
		if media.userAgent != "" {
			upstream.Header.Set("User-Agent", media.userAgent)
		}
		response, err := client.Do(upstream)
		if err != nil {
			continue
		}
		contentType := strings.ToLower(strings.TrimSpace(strings.SplitN(response.Header.Get("Content-Type"), ";", 2)[0]))
		isHLS := contentType == "application/vnd.apple.mpegurl" || contentType == "application/x-mpegurl"
		if (response.StatusCode == http.StatusOK || response.StatusCode == http.StatusPartialContent) &&
			(contentType == "video/mp4" || contentType == "application/octet-stream" || isHLS) {
			defer response.Body.Close()
			for _, name := range []string{"Content-Length", "Content-Range", "Accept-Ranges"} {
				if value := response.Header.Get(name); value != "" {
					w.Header().Set(name, value)
				}
			}
			if isHLS {
				w.Header().Set("Content-Type", contentType)
			} else {
				w.Header().Set("Content-Type", "video/mp4")
			}
			w.WriteHeader(response.StatusCode)
			if r.Method != http.MethodHead {
				_, _ = io.Copy(w, response.Body)
			}
			return
		}
		response.Body.Close()
	}
	http.Error(w, "station media unavailable", http.StatusBadGateway)
}

func (s *LocalStreamServer) issueTheaterTicket(drama string, number int) string {
	cleanDrama := drama
	if !strings.HasPrefix(cleanDrama, "drama-") && numericIDRegex.MatchString(cleanDrama) {
		cleanDrama = "drama-" + cleanDrama
	}
	if !stationIdentity(cleanDrama) || !isSupportedGatewayDramaID(cleanDrama) || number < 1 {
		return ""
	}
	sequence, ctx := s.PlaybackContext()
	endpoint := GetStationEndpoint()
	if endpoint == "" {
		endpoint = OriginStationOrigin
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return ""
	}
	attempt := &theaterGatewayAttempt{
		sequence: sequence, ctx: ctx, ticket: hex.EncodeToString(id[:]),
		endpoint: endpoint, operator: StationOperatorID(), drama: cleanDrama, number: number, done: make(chan struct{}),
	}
	s.playbackMu.Lock()
	if s.playbackSeq != sequence || ctx.Err() != nil {
		s.playbackMu.Unlock()
		return ""
	}
	s.storeTheaterGatewayAttemptLocked(attempt)
	s.playbackMu.Unlock()
	return attempt.ticket
}

func (s *LocalStreamServer) handleTheaterGatewayTicket(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	dramaID := strings.TrimSpace(r.URL.Query().Get("drama_id"))
	ep, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("ep")))
	ticket := s.issueTheaterTicket(dramaID, ep)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"code":   0,
		"ticket": ticket,
	})
}

// TheaterStreamPlan holds resolved absolute stream URLs keyed by quality for native libmpv playback.
type TheaterStreamPlan struct {
	Streams        map[string]string
	DefaultQuality string
	URL            string
}

// ResolveTheaterEpisodeStream resolves playable absolute stream URLs for a drama episode,
// racing local cache/direct resolver against the Station gateway just like the theater web player,
// without filtering out HEVC streams (since libmpv decodes all codecs natively).
func ResolveTheaterEpisodeStream(ctx context.Context, drama *DramaItem, episodeIndex int) (*TheaterStreamPlan, error) {
	if drama == nil || episodeIndex < 0 {
		return nil, stationError("invalid drama episode")
	}
	srv := GetLocalStreamServer()
	if srv == nil || srv.GetBaseURL() == "" {
		return nil, stationError("local stream server is not running")
	}
	baseURL := srv.GetBaseURL()
	targetID := resolveDramaEmbedID(drama)
	epNum := episodeIndex + 1

	fetchPlan := func(reqCtx context.Context, rawURL string) (*TheaterStreamPlan, error) {
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		resp, err := (&http.Client{Timeout: 25 * time.Second}).Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, stationError("stream endpoint status " + strconv.Itoa(resp.StatusCode))
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
		if err != nil {
			return nil, err
		}
		var payload struct {
			Code        int               `json:"code"`
			Streams     map[string]string `json:"streams"`
			Unavailable bool              `json:"unavailable"`
		}
		if err := json.Unmarshal(body, &payload); err != nil || payload.Code != 0 || len(payload.Streams) == 0 {
			if payload.Unavailable {
				return nil, ErrDramaUnavailable
			}
			return nil, stationError("no playable streams returned")
		}
		abs := make(map[string]string, len(payload.Streams))
		for q, u := range payload.Streams {
			u = strings.TrimSpace(u)
			if u == "" {
				continue
			}
			if strings.HasPrefix(u, "/") {
				u = baseURL + u
			}
			abs[q] = u
		}
		if len(abs) == 0 {
			return nil, stationError("empty stream urls")
		}
		bestQ := pickBestTheaterQuality(abs)
		return &TheaterStreamPlan{
			Streams:        abs,
			DefaultQuality: bestQ,
			URL:            abs[bestQ],
		}, nil
	}

	if targetID == "" {
		if episodeIndex < len(drama.Episodes) && strings.TrimSpace(drama.Episodes[episodeIndex].VideoURL) != "" {
			u := strings.TrimSpace(drama.Episodes[episodeIndex].VideoURL)
			return &TheaterStreamPlan{
				Streams:        map[string]string{"自动": u},
				DefaultQuality: "自动",
				URL:            u,
			}, nil
		}
		return nil, stationError("no playable episode url")
	}

	// 1. Fast path: local memory cache hit
	cacheURL := fmt.Sprintf("%s/stream/resolve?drama_id=%s&ep=%d&cache_only=1", baseURL, url.QueryEscape(targetID), epNum)
	if plan, err := fetchPlan(ctx, cacheURL); err == nil {
		return plan, nil
	}

	// 2. Race direct resolver and station gateway
	raceCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	type res struct {
		plan *TheaterStreamPlan
		err  error
	}
	ch := make(chan res, 2)
	workers := 0
	isGatewayOnly := strings.HasPrefix(targetID, "iqiyi-") || strings.HasPrefix(targetID, "jd-")
	if !isGatewayOnly {
		workers = 1
		go func() {
			resolveURL := fmt.Sprintf("%s/stream/resolve?drama_id=%s&ep=%d", baseURL, url.QueryEscape(targetID), epNum)
			p, err := fetchPlan(raceCtx, resolveURL)
			ch <- res{p, err}
		}()
	}

	gatewayDramaID := targetID
	if !isSupportedGatewayDramaID(gatewayDramaID) && numericIDRegex.MatchString(gatewayDramaID) {
		gatewayDramaID = "drama-" + gatewayDramaID
	}
	if isSupportedGatewayDramaID(gatewayDramaID) {
		workers++
		go func() {
			ticket := srv.issueTheaterTicket(gatewayDramaID, epNum)
			if ticket == "" {
				ch <- res{nil, stationError("theater ticket unavailable")}
				return
			}
			gwURL := fmt.Sprintf("%s/stream/station-playback?ticket=%s", baseURL, url.QueryEscape(ticket))
			p, err := fetchPlan(raceCtx, gwURL)
			ch <- res{p, err}
		}()
	}

	var lastErr error
	for i := 0; i < workers; i++ {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case r := <-ch:
			if r.err == nil && r.plan != nil {
				cancel()
				return r.plan, nil
			}
			lastErr = r.err
		}
	}

	// 3. 静默自愈回退重试：若第 1 轮端侧与网格并发抢跑因冷启动/网络毛刺失败，等待 500ms 重试一次本地缓存与网格
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(500 * time.Millisecond):
	}
	if plan, err := fetchPlan(ctx, cacheURL); err == nil && plan != nil {
		return plan, nil
	}
	retryURL := fmt.Sprintf("%s/stream/resolve?drama_id=%s&ep=%d", baseURL, url.QueryEscape(targetID), epNum)
	if plan, err := fetchPlan(ctx, retryURL); err == nil && plan != nil {
		return plan, nil
	}

	if lastErr == nil {
		lastErr = stationError("stream resolution failed")
	}
	return nil, lastErr
}

func pickBestTheaterQuality(streams map[string]string) string {
	for _, pref := range []string{"1080p", "1080P", "720p", "720P", "540p", "480p", "360p", "auto", "自动"} {
		if _, ok := streams[pref]; ok {
			return pref
		}
	}
	for k := range streams {
		return k
	}
	return ""
}
