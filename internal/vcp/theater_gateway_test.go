package vcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The gateway selection uses the episode returned by Station and keeps its media scope.
func TestTheaterGatewayExactEpisode(t *testing.T) {
	const drama = "drama-test"
	const episode = "ep-station-two"
	const mediaURL = "https://video.qznovelvod.com/example.mp4"
	var intentCalls int
	stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/api/v1/station/dramas/" + drama + "/episodes":
			json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
				"operatorId": "op-1", "cloudDramaId": drama, "supportsEpisodeSelection": true,
				"episodes": []map[string]any{{"episodeId": episode, "episodeNumber": 2, "sourceVideoId": "source-test"}},
			}})
		case "/api/v1/station/guest-sessions":
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
				"token":   "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
				"session": GuestSessionInfo{SessionID: "session-test", AudienceID: "audience-test", OperatorID: "op-1", ExpiresAt: time.Now().Add(time.Minute)},
			}})
		case "/api/v1/station/dramas/" + drama + "/episodes/" + episode + "/play-intent":
			intentCalls++
			if r.Method != http.MethodPost || r.Header.Get("Authorization") == "" || r.Header.Get("Idempotency-Key") == "" || r.URL.Query().Get("operatorId") != "op-1" {
				t.Error("play intent must use the Station guest session and selected operator")
			}
			json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
				"cloudDramaId": drama, "episodeId": episode, "episodeNumber": 2, "state": "ready",
				"isAuthorized": true, "l1StreamUrl": mediaURL, "selectedCodec": "h264", "ttlSeconds": 120,
				"encryption": map[string]any{"scheme": "cenc", "keyHex": "00112233445566778899aabbccddeeff"},
			}})
		default:
			t.Errorf("unexpected route: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	adapter, err := legacyStationAdapter()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.resolveTheaterGateway(t.Context(), "op-1", drama, 3); err == nil || intentCalls != 0 {
		t.Fatalf("missing episode reached the play intent, calls=%d error=%v", intentCalls, err)
	}
	got, err := adapter.resolveTheaterGateway(t.Context(), "op-1", drama, 2)
	if err != nil || len(got.urls) != 1 || got.urls[0] != mediaURL || got.keyHex == "" || intentCalls != 1 {
		t.Fatalf("authorized episode did not produce usable media, calls=%d error=%v", intentCalls, err)
	}
}

// Media URLs require public HTTPS without non-standard ports or private/loopback IPs.
func TestTheaterGatewayMediaURLPolicy(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		allow bool
	}{
		{"https://v95.qznovelvod.com/v.mp4", true},
		{"https://open.flashvcp.org/api/v1/station/stream/ep-one.mp4", true},
		{"https://open.flashvcp.org/api/v1/station/dramas/iqiyi-hls?tvid=123&url=https%3A%2F%2Fwww.iqiyi.com%2Fv_1.html", true},
		{"https://gdctyunct.inter.71edge.com/videos/vts/seg0.ts", true},
		{"http://v95.qznovelvod.com/v.mp4", false},
		{"https://v95.qznovelvod.com:8080/v.mp4", false},
		{"https://127.0.0.1/private", false},
	} {
		if got := allowedTheaterGatewayURL(OriginStationOrigin, tc.raw); got != tc.allow {
			t.Errorf("allowedTheaterGatewayURL(%q)=%v, want %v", tc.raw, got, tc.allow)
		}
	}
}

// The player receives a session-scoped loopback URL. A new episode invalidates it.
func TestTheaterGatewayPlayerURLDoesNotExposeMedia(t *testing.T) {
	s := &LocalStreamServer{port: 47891}
	sequence := s.BeginPlaybackSession()
	_, ctx := s.PlaybackContext()
	attempt := &theaterGatewayAttempt{
		sequence: sequence, ctx: ctx, ticket: "fixture-theater-ticket",
		endpoint: GetStationEndpoint(), operator: StationOperatorID(),
		drama: "drama-sample", number: 2, done: make(chan struct{}),
		media: theaterGatewayMedia{
			urls:   []string{"https://v95.qznovelvod.com/fixture.mp4"},
			keyHex: "00112233445566778899aabbccddeeff", codec: "h264", quality: "720P",
			expiresAt: time.Now().Add(time.Minute),
		},
	}
	attempt.start.Do(func() {})
	close(attempt.done)
	s.theaterGateway = attempt
	request := func() *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, s.GetBaseURL()+"/stream/station-playback?ticket="+attempt.ticket, nil)
		s.handleTheaterGatewayPlayback(response, r)
		return response
	}
	got := request()
	if got.Code != http.StatusOK || strings.Contains(got.Body.String(), attempt.media.keyHex) ||
		strings.Contains(got.Body.String(), attempt.media.urls[0]) || !strings.Contains(got.Body.String(), "/stream/station-media?ticket=") {
		t.Fatalf("station playback response did not expose only a player URL: status=%d", got.Code)
	}
	s.BeginPlaybackSession()
	if got := request(); got.Code != http.StatusNotFound {
		t.Fatalf("superseded playback URL returned %d", got.Code)
	}
}
