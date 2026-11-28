package vcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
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

func (s *LocalStreamServer) theaterURLWithGateway(rawURL, drama string, number int) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme+"://"+u.Host != s.GetBaseURL() || u.Path != "/player/theater" || !stationIdentity(drama) || number < 1 {
		return rawURL
	}
	// Station material can only be requested for the Station catalog identity.
	if !strings.HasPrefix(drama, "drama-") {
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
	_ = json.NewEncoder(w).Encode(map[string]any{
		"code": 0, "stationGateway": true,
		"streams": map[string]string{attempt.media.quality: locator},
		"codecs":  map[string]string{attempt.media.quality: attempt.media.codec},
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
	if media.keyHex != "" && r.Method == http.MethodGet {
		ctx = context.WithValue(ctx, theaterCDNPolicyKey{}, theaterCDNPolicy{client: &client, userAgent: media.userAgent})
		key, _ := hex.DecodeString(media.keyHex)
		defer clear(key)
		s.serveCencStream(w, r.WithContext(ctx), media.urls, key, media.keyHex)
		return
	}
	for _, candidate := range media.urls {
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
		contentType := strings.ToLower(strings.SplitN(response.Header.Get("Content-Type"), ";", 2)[0])
		if (response.StatusCode == http.StatusOK || response.StatusCode == http.StatusPartialContent) &&
			(contentType == "video/mp4" || contentType == "application/octet-stream") {
			defer response.Body.Close()
			for _, name := range []string{"Content-Length", "Content-Range", "Accept-Ranges"} {
				if value := response.Header.Get(name); value != "" {
					w.Header().Set(name, value)
				}
			}
			w.Header().Set("Content-Type", "video/mp4")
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
	if !stationIdentity(drama) || !strings.HasPrefix(drama, "drama-") || number < 1 {
		return ""
	}
	sequence, ctx := s.PlaybackContext()
	endpoint := GetStationEndpoint()
	if endpoint != OriginStationOrigin {
		return ""
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return ""
	}
	attempt := &theaterGatewayAttempt{
		sequence: sequence, ctx: ctx, ticket: hex.EncodeToString(id[:]),
		endpoint: endpoint, operator: StationOperatorID(), drama: drama, number: number, done: make(chan struct{}),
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
