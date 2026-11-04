package app

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/vcp"
)

type stationCatalogTransport func(*http.Request) (*http.Response, error)

func (f stationCatalogTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func stationCatalogOffline(t *testing.T) *atomic.Int32 {
	t.Helper()
	t.Setenv("FLASHMUSIC_STATION_CATALOG", "1")
	t.Setenv("FLASHMUSIC_STATION_OPERATOR_ID", "tenant-ui")
	var calls atomic.Int32
	old := http.DefaultTransport
	http.DefaultTransport = stationCatalogTransport(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, errors.New("network forbidden")
	})
	t.Cleanup(func() { http.DefaultTransport = old })
	return &calls
}

// Station uses the deployed local operator when no process override is present.
func TestStationCatalogUsesDeployedOperatorByDefault(t *testing.T) {
	a, calls, posted := stationCatalogFixture(t)
	t.Setenv("FLASHMUSIC_STATION_OPERATOR_ID", "")
	a.stationCatalog.operatorID = newStationCatalog().operatorID
	a.load(route{page: pageDramas})
	call := stationCatalogReceive(t, calls)
	if call.operator != "op-admin-root" || call.page != 1 {
		t.Fatalf("wrong deployed Station request: %+v", call)
	}
	call.answer <- stationCatalogAnswer{nil, 0, errors.New("offline")}
	stationCatalogReceive(t, posted)()
	if a.stationCatalog.err == "" || a.activeDramaID != 0 {
		t.Fatal("failed Station request fell back to legacy catalog")
	}
}

type stationCatalogCall struct {
	operator   string
	page, size int
	category   string
	answer     chan stationCatalogAnswer
}

type stationCatalogAnswer struct {
	items []vcp.StationCatalogDramaItem
	total int64
	err   error
}

func stationCatalogFixture(t *testing.T) (*app, <-chan stationCatalogCall, <-chan func()) {
	t.Helper()
	stationCatalogOffline(t)
	a := newTestApp()
	a.route = route{page: pageDramas}
	calls := make(chan stationCatalogCall, 10)
	posted := make(chan func(), 10)
	a.postUI = func(fn func()) { posted <- fn }
	a.stationCatalog = newStationCatalog()
	a.stationCatalog.facetsLoader = nil
	a.stationCatalog.episodeLoader = nil
	a.stationCatalog.loader = func(operator string, page, size int, category string) ([]vcp.StationCatalogDramaItem, int64, error) {
		call := stationCatalogCall{operator, page, size, category, make(chan stationCatalogAnswer, 1)}
		calls <- call
		answer := <-call.answer
		return answer.items, answer.total, answer.err
	}
	return a, calls, posted
}

func stationCatalogReceive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for controlled asynchronous catalog work")
		var zero T
		return zero
	}
}

func stationCatalogItems(page, count int) []vcp.StationCatalogDramaItem {
	items := make([]vcp.StationCatalogDramaItem, count)
	for i := range items {
		items[i] = vcp.StationCatalogDramaItem{CloudDramaID: fmt.Sprintf("cloud-%d-%d", page, i), Title: fmt.Sprintf("Metadata %d-%d", page, i), Category: "都市", TotalEpisodes: 12, Status: "active", Availability: "metadata_only", Origin: "cloud_catalog"}
	}
	return items
}

// Pagination clicks send page 1 then 2 then 1 and only publish results on the UI dispatcher.
func TestStationCatalogPaginationClick(t *testing.T) {
	a, calls, posted := stationCatalogFixture(t)
	a.load(route{page: pageDramas})
	first := stationCatalogReceive(t, calls)
	if first.operator != "tenant-ui" || first.page != 1 || first.size != 20 || first.category != "" || !a.stationCatalog.loading {
		t.Fatalf("wrong initial request/state: %+v %+v", first, a.stationCatalog)
	}
	first.answer <- stationCatalogAnswer{stationCatalogItems(1, 20), 40, nil}
	publish := stationCatalogReceive(t, posted)
	if !a.stationCatalog.loading || len(a.stationCatalog.items) != 0 {
		t.Fatal("worker mutated UI state before post")
	}
	publish()
	if a.stationCatalog.loading || a.stationCatalog.total != 40 || len(a.stationCatalog.items) != 20 {
		t.Fatalf("page 1 not published: %+v", a.stationCatalog)
	}
	tt := ui.NewTester(a.dramasPage, 1200, 1000)
	tt.Frame()
	if err := tt.Click("Station 下一页"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	second := stationCatalogReceive(t, calls)
	if second.page != 2 || second.size != 20 || second.operator != "tenant-ui" || second.category != "" || a.stationCatalog.page != 2 || !a.stationCatalog.loading || len(a.stationCatalog.items) != 0 {
		t.Fatalf("wrong page 2 request/state: %+v %+v", second, a.stationCatalog)
	}
	second.answer <- stationCatalogAnswer{stationCatalogItems(2, 20), 40, nil}
	stationCatalogReceive(t, posted)()
	tt.Frame()
	if a.stationCatalog.items[0].CloudDramaID != "cloud-2-0" || a.stationCatalog.lastReqGeneration != 2 {
		t.Fatal("page 2 not current")
	}
	if err := tt.Click("Station 下一页"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.stationCatalog.page != 2 || a.stationCatalog.loading {
		t.Fatal("advanced beyond total")
	}
	if err := tt.Click("Station 上一页"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	third := stationCatalogReceive(t, calls)
	if third.page != 1 || third.size != 20 {
		t.Fatalf("wrong previous page request: %+v", third)
	}
	third.answer <- stationCatalogAnswer{stationCatalogItems(1, 20), 40, nil}
	stationCatalogReceive(t, posted)()
	if a.stationCatalog.page != 1 || a.stationCatalog.loading {
		t.Fatal("previous page did not settle")
	}
}

// A slower old request must not replace the current page, its total, or its loading/error state.
func TestStationCatalogStaleResult(t *testing.T) {
	a, calls, posted := stationCatalogFixture(t)
	a.load(route{page: pageDramas})
	old := stationCatalogReceive(t, calls)
	a.loadStationCatalog(2)
	current := stationCatalogReceive(t, calls)
	current.answer <- stationCatalogAnswer{stationCatalogItems(2, 1), 21, nil}
	stationCatalogReceive(t, posted)()
	old.answer <- stationCatalogAnswer{nil, 0, errors.New("late old failure")}
	stationCatalogReceive(t, posted)()
	if a.stationCatalog.page != 2 || a.stationCatalog.total != 21 || a.stationCatalog.loading || a.stationCatalog.err != "" || len(a.stationCatalog.items) != 1 || a.stationCatalog.items[0].CloudDramaID != "cloud-2-0" {
		t.Fatalf("old result overwrote current page: %+v", a.stationCatalog)
	}
	// Also cover a late success while the newer request is still pending.
	a.loadStationCatalog(1)
	old = stationCatalogReceive(t, calls)
	a.loadStationCatalog(2)
	current = stationCatalogReceive(t, calls)
	old.answer <- stationCatalogAnswer{stationCatalogItems(1, 20), 40, nil}
	stationCatalogReceive(t, posted)()
	if !a.stationCatalog.loading || a.stationCatalog.page != 2 || len(a.stationCatalog.items) != 0 {
		t.Fatal("stale success published during newer load")
	}
	current.answer <- stationCatalogAnswer{stationCatalogItems(2, 1), 21, nil}
	stationCatalogReceive(t, posted)()
}

// A real wrapper failure stays an error and retry uses only the trusted metadata route, not seeds or ladder.
func TestStationCatalogErrorNoLegacyFallback(t *testing.T) {
	stationCatalogOffline(t)
	requests := make(chan *http.Request, 10)
	http.DefaultTransport = stationCatalogTransport(func(r *http.Request) (*http.Response, error) {
		requests <- r
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("unavailable")), Header: http.Header{}}, nil
	})
	a := newTestApp()
	a.route = route{page: pageDramas}
	a.stationCatalog = newStationCatalog()
	a.stationCatalog.facetsLoader = nil
	posted := make(chan func(), 10)
	a.postUI = func(fn func()) { posted <- fn }
	a.load(route{page: pageDramas})
	stationCatalogReceive(t, posted)()
	if a.stationCatalog.err == "" || a.stationCatalog.loading || len(a.stationCatalog.items) != 0 || a.activeDramaID != 0 {
		t.Fatalf("failure fell back: %+v", a.stationCatalog)
	}
	a.activeDramaTab = 1 // Stale legacy tab must not render or respond to Space as a theater.
	tt := ui.NewTester(a.dramasPage, 1200, 1000)
	tt.Frame()
	a.handleSpace()
	if err := tt.Click("Station 重试"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	stationCatalogReceive(t, posted)()
	for i := 0; i < 2; i++ {
		r := stationCatalogReceive(t, requests)
		if r.Method != "GET" || r.URL.Scheme != "https" || r.URL.Host != "open.flashvcp.org" || r.URL.Path != "/api/v1/station/dramas" || r.URL.Query().Get("operatorId") != "tenant-ui" || r.Header.Get("X-VCP-Operator-ID") != "tenant-ui" || r.URL.Query().Get("page") != "1" || r.URL.Query().Get("pageSize") != "20" {
			t.Fatalf("unsafe request: %s", r.URL)
		}
	}
	if len(requests) != 0 || a.videoWeb != nil || a.dramaPlaying || a.activeDramaID != 0 {
		t.Fatal("legacy/acquisition/playback activity after metadata error")
	}
}

// Metadata card clicks preserve string identity and never create playback, history, or network work.
func TestStationCatalogMetadataClick(t *testing.T) {
	a, calls, posted := stationCatalogFixture(t)
	a.load(route{page: pageDramas})
	call := stationCatalogReceive(t, calls)
	call.answer <- stationCatalogAnswer{stationCatalogItems(1, 1), 1, nil}
	stationCatalogReceive(t, posted)()
	tt := ui.NewTester(a.dramasPage, 1200, 1000)
	tt.Frame()
	if err := tt.Click("Metadata 1-0"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	a.handleSpace()
	if a.stationCatalog.selectedID != "cloud-1-0" || a.stationCatalog.notice == "" {
		t.Fatal("metadata click did not show non-playable selection")
	}
	if a.videoWeb != nil || a.videoWebURL != "" || a.dramaPlaying || a.activeDramaID != 0 || len(a.dramaHistory) != 0 || a.activeDramaTab != 0 || len(calls) != 0 || len(posted) != 0 {
		t.Fatal("metadata click invoked playback/acquisition")
	}
}

// Old launch flags must never restore numeric-ID theater playback or seed fallback.
func TestStationCatalogCannotRestoreLegacy(t *testing.T) {
	for _, flag := range []string{"", "0", "false", "true", "1"} {
		t.Run(flag, func(t *testing.T) {
			calls := stationCatalogOffline(t)
			t.Setenv("FLASHMUSIC_STATION_CATALOG", flag)
			t.Setenv("FLASHMUSIC_STATION_OPERATOR_ID", " ")
			a := newTestApp()
			a.activeDramaID, a.activeDramaTab = 7698313218652916798, 1
			a.load(route{page: pageDramas})
			if a.stationCatalog == nil || a.stationCatalog.err == "" {
				t.Fatal("launch flag restored legacy theater instead of Station configuration error")
			}
			a.handleSpace()
			if calls.Load() != 0 || a.videoWebURL != "" || a.dramaPlaying || len(a.dramaHistory) != 0 {
				t.Fatal("stale theater state triggered playback or acquisition")
			}
		})
	}
}
