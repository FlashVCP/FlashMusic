package app

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"netease-music-mygo/internal/vcp"
)

// The actual UI control uses the production Station HTTP adapter, not a legacy media URL.
func TestStationPlaybackHTTPAdapter(t *testing.T) {
	a, _, posted := stationCatalogFixture(t)
	vm := a.stationCatalog
	// This test covers the Station guest/preparation HTTP boundary only. Keep the
	// native Origin authorization callback out so its guest-session refresh cannot
	// leak a request into the retry assertion below.
	vm.authorizeOrigin = nil
	a.selectStationDrama(stationCatalogItems(1, 1)[0])
	vm.episodes = []vcp.StationCatalogEpisodeItem{{EpisodeID: "real-one", EpisodeNumber: 1}}
	vm.selectedEpisodeID = "real-one"
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	requests := make(chan string, 8)
	var firstAction string
	http.DefaultTransport = stationCatalogTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "open.flashvcp.org" || r.Header.Get("X-VCP-Operator-ID") != "tenant-ui" {
			t.Error("wrong trusted Station origin/tenant")
		}
		requests <- r.Method + " " + r.URL.Path
		status := http.StatusOK
		var data any
		session := vcp.GuestSessionInfo{OperatorID: "tenant-ui", SessionID: "guest-http", AudienceID: "aud-http", ExpiresAt: time.Now().UTC().Add(5 * time.Minute)}
		switch r.URL.Path {
		case "/api/v1/station/guest-sessions":
			if r.Method != "POST" || r.Header.Get("Authorization") != "" {
				t.Error("invalid guest creation")
			}
			status, data = http.StatusCreated, vcp.GuestSessionCredential{Token: token, Session: session}
		case "/api/v1/station/guest-session":
			if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer "+token {
				t.Error("invalid guest resolution")
			}
			data = session
		case "/api/v1/station/dramas/cloud-1-0/episodes/real-one/preparation-intent":
			if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+token {
				t.Error("missing verified guest credential")
			}
			action := r.Header.Get("Idempotency-Key")
			if action == "" || (firstAction != "" && firstAction != action) {
				t.Error("unstable preparation action")
			}
			firstAction = action
			data = vcp.GuestPreparationResult{OperatorID: "tenant-ui", IntentID: "intent-http", CloudDramaID: "cloud-1-0", EpisodeID: "real-one", EpisodeNumber: 1, State: "preparing", SelectedCodec: "h264", PreparationAuthorized: true, PlaybackEnabled: false}
		default:
			t.Error("unexpected request, no legacy media or play-intent fallback allowed")
			return nil, io.EOF
		}
		raw, _ := json.Marshal(map[string]any{"code": 0, "data": data})
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}, "Cache-Control": {"no-store"}}, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
	})
	tt := stationTheaterTester(a)
	tt.Frame()
	for attempt := 0; attempt < 2; attempt++ {
		if err := tt.Click("Station 播放"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		first := stationCatalogReceive(t, requests)
		want := "POST /api/v1/station/guest-sessions"
		if attempt > 0 {
			want = "GET /api/v1/station/guest-session"
		}
		if first != want {
			t.Fatalf("first request %q", first)
		}
		if stationCatalogReceive(t, requests) != "POST /api/v1/station/dramas/cloud-1-0/episodes/real-one/preparation-intent" {
			t.Fatal("did not prepare selected episode")
		}
		stationCatalogReceive(t, posted)()
		if vm.preparation == nil || vm.preparation.IntentID != "intent-http" || a.videoWeb != nil || a.videoWebURL != "" || a.dramaPlaying {
			t.Fatal("HTTP preparation misrepresented as playback")
		}
		tt.Frame()
	}
}
