package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"netease-music-mygo/internal/vcp"
)

// Filter controls request a fresh server-wide first page, including titles outside this page.
func TestStationDiscoveryFilterClicks(t *testing.T) {
	a, _, posted := stationCatalogFixture(t)
	vm := a.stationCatalog
	queries := make(chan vcp.StationCatalogQuery, 10)
	vm.loader = nil
	vm.queryLoader = func(_ string, q vcp.StationCatalogQuery) ([]vcp.StationCatalogDramaItem, int64, error) {
		queries <- q
		return nil, 0, nil
	}
	vm.facets = vcp.StationCatalogFacets{Categories: []string{"都市"}, Tags: []string{"逆袭"}, Sorts: []vcp.StationCatalogSort{{ID: "recent", Label: "最近收录"}, {ID: "featured", Label: "运营精选榜"}, {ID: "title", Label: "剧名排序"}}}
	tt := ui.NewTester(a.dramasPage, 1200, 1000)
	tt.Frame()
	for _, step := range []struct{ label, category, tag, search, sort string }{
		{"Station 分类 都市", "都市", "", "", "recent"},
		{"Station 标签 逆袭", "都市", "逆袭", "", "recent"},
		{"Station 排序 featured", "都市", "逆袭", "", "featured"},
		{"Station 搜索提交", "都市", "逆袭", "目录外剧名", "featured"},
	} {
		vm.page = 4
		if step.search != "" {
			vm.searchDraft = step.search
		}
		tt.Frame()
		if err := tt.Click(step.label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		q := stationCatalogReceive(t, queries)
		if q.Page != 1 || q.Category != step.category || q.Tag != step.tag || q.Search != step.search || q.Sort != step.sort {
			t.Fatalf("wrong query: %+v", q)
		}
		stationCatalogReceive(t, posted)()
	}
	if directory := os.Getenv("NM_FRAMES"); directory != "" {
		vm.items = stationCatalogItems(1, 10)
		vm.total = 40
		tt.Frame()
		stationDiscoveryFrame(t, tt, directory, "station-discovery-catalog.png")
	}

}

type stationEpisodeCall struct {
	id     string
	answer chan stationEpisodeAnswer
}
type stationEpisodeAnswer struct {
	items []vcp.StationCatalogEpisodeItem
	err   error
}

// Detail requests real episodes, ignores late selections, retries unavailable and keeps playback closed.
func TestStationDiscoveryDetailRetryAndStale(t *testing.T) {
	a, _, posted := stationCatalogFixture(t)
	vm := a.stationCatalog
	vm.items = stationCatalogItems(1, 2)
	episodes := make(chan stationEpisodeCall, 10)
	vm.episodeLoader = func(_ string, id string) ([]vcp.StationCatalogEpisodeItem, error) {
		call := stationEpisodeCall{id, make(chan stationEpisodeAnswer, 1)}
		episodes <- call
		answer := <-call.answer
		return answer.items, answer.err
	}
	tt := ui.NewTester(a.dramasPage, 1200, 1200)
	tt.Frame()
	if err := tt.Click("Metadata 1-0"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	old := stationCatalogReceive(t, episodes)
	if len(vm.episodes) != 0 || !vm.episodesLoading {
		t.Fatal("fabricated episodes from total")
	}
	a.selectStationDrama(vm.items[1])
	current := stationCatalogReceive(t, episodes)
	current.answer <- stationEpisodeAnswer{nil, errors.New("HTTP 503")}
	stationCatalogReceive(t, posted)()
	old.answer <- stationEpisodeAnswer{[]vcp.StationCatalogEpisodeItem{{EpisodeID: "old", EpisodeNumber: 1}}, nil}
	stationCatalogReceive(t, posted)()
	if vm.selectedID != "cloud-1-1" || vm.episodesErr == "" || len(vm.episodes) != 0 {
		t.Fatal("stale episodes replaced unavailable selection")
	}
	tt.Frame()
	if err := tt.Click("Station 选集重试"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	retry := stationCatalogReceive(t, episodes)
	if retry.id != "cloud-1-1" {
		t.Fatal("retried wrong drama")
	}
	retry.answer <- stationEpisodeAnswer{[]vcp.StationCatalogEpisodeItem{{EpisodeID: "real-2", EpisodeNumber: 2, Title: "第二集"}}, nil}
	stationCatalogReceive(t, posted)()
	tt.Frame()
	if err := tt.Click("Station 剧集 real-2"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if vm.selectedEpisodeID != "real-2" {
		t.Fatal("lost string episode identity")
	}
	if err := tt.Click("Station 播放"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if directory := os.Getenv("NM_FRAMES"); directory != "" {
		stationDiscoveryFrame(t, tt, directory, "station-discovery-detail.png")
	}
	a.handleSpace()
	if vm.notice == "" || a.videoWeb != nil || a.videoWebURL != "" || a.dramaPlaying || len(a.dramaHistory) != 0 || len(episodes) != 0 {
		t.Fatal("play entry invoked playback")
	}
}

// Facets use their own generation, so old failures cannot replace current success.
func TestStationDiscoveryFacetsStale(t *testing.T) {
	a, _, posted := stationCatalogFixture(t)
	answers := make(chan chan bool, 2)
	a.stationCatalog.facetsLoader = func(string) (vcp.StationCatalogFacets, error) {
		answer := make(chan bool, 1)
		answers <- answer
		if <-answer {
			return vcp.StationCatalogFacets{Categories: []string{"都市"}}, nil
		}
		return vcp.StationCatalogFacets{}, errors.New("late")
	}
	a.loadStationFacets()
	old := stationCatalogReceive(t, answers)
	a.loadStationFacets()
	current := stationCatalogReceive(t, answers)
	current <- true
	stationCatalogReceive(t, posted)()
	old <- false
	stationCatalogReceive(t, posted)()
	if a.stationCatalog.facetsErr != "" || a.stationCatalog.facetsLoading || len(a.stationCatalog.facets.Categories) != 1 {
		t.Fatal("stale facets published")
	}
}

// Poster URLs cannot reach local files, legacy schemes, insecure endpoints or redirect targets.
func TestStationDiscoveryPosterBoundary(t *testing.T) {
	for _, bad := range []string{"file:///C:/secret", "flashmusic://drama-cover/1", "http://127.0.0.1:8901/player", "https://u:p@open.flashvcp.org/x", "/poster.jpg", "https://open.flashvcp.org:8901/x"} {
		if stationPosterURL(bad) != "" {
			t.Errorf("unsafe poster accepted: %s", bad)
		}
	}
	valid := "https://open.flashvcp.org/poster.jpg"
	if stationPosterURL(valid) == "" {
		t.Fatal("HTTPS poster rejected")
	}
	stationCatalogOffline(t)
	calls := 0
	http.DefaultTransport = stationCatalogTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"http://127.0.0.1:8901/player"}}, Body: io.NopCloser(strings.NewReader("redirect"))}, nil
	})
	if _, _, err := loadStationPoster(valid); err == nil || calls != 1 {
		t.Fatal("poster followed redirect")
	}
}

func stationDiscoveryFrame(t *testing.T, tt *ui.Tester, directory, name string) {
	t.Helper()
	if err := os.MkdirAll(directory, 0755); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(directory, name))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

// Production CDN posters are accepted exactly, never suffix aliases, other ports or local endpoints.
func TestStationDiscoveryCDNAllowlist(t *testing.T) {
	for _, good := range []string{"https://p6-novel.byteimg.com/novel-pic/cover.image", "https://p6-novel.byteimg.com:443/novel-pic/cover.image", "https://open.flashvcp.org:443/cover.jpg", "https://p3-novel.byteimg.com/novel-pic/cover.image"} {
		if stationPosterURL(good) == "" {
			t.Errorf("trusted poster rejected: %s", good)
		}
	}
	for _, bad := range []string{"https://p6-novel.byteimg.com.evil.test/x", "https://p9-novel.byteimg.com/x", "https://p6-novel.byteimg.com:444/x", "http://p6-novel.byteimg.com/x", "https://u:p@p6-novel.byteimg.com/x", "https://127.0.0.1/x", "https://[::1]/x", "https://192.168.1.1/x"} {
		if stationPosterURL(bad) != "" {
			t.Errorf("untrusted poster accepted: %s", bad)
		}
	}
}

// Independent card actions select detail or show the closed playback notice without legacy activity.
func TestStationDiscoveryCardActions(t *testing.T) {
	a, _, _ := stationCatalogFixture(t)
	vm := a.stationCatalog
	vm.items = stationCatalogItems(1, 1)
	vm.items[0].Description = "一段真实剧情简介"
	vm.items[0].Tags = []string{"都市", "逆袭"}
	tt := ui.NewTester(a.dramasPage, 1200, 1000)
	tt.Frame()
	if err := tt.Click("Station 卡片播放 cloud-1-0"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if vm.notice == "" || vm.selectedID != "cloud-1-0" || a.videoWeb != nil || a.dramaPlaying {
		t.Fatal("card play was not fail closed")
	}
	vm.selectedID = ""
	tt.Frame()
	if err := tt.Click("Station 卡片选集 cloud-1-0"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if vm.selectedID != "cloud-1-0" {
		t.Fatal("episode entry did not open detail")
	}
}

// Opening a lower card or changing filters returns to the visible top rather than hiding detail above the viewport.
func TestStationDiscoveryScrollReset(t *testing.T) {
	a, calls, posted := stationCatalogFixture(t)
	a.pageScroll.Y = 900
	a.selectStationDrama(stationCatalogItems(1, 1)[0])
	if a.pageScroll.Y != 0 {
		t.Fatal("detail hidden above retained catalog scroll")
	}
	a.pageScroll.Y = 700
	a.loadStationCatalog(1)
	call := stationCatalogReceive(t, calls)
	call.answer <- stationCatalogAnswer{nil, 0, nil}
	stationCatalogReceive(t, posted)()
	if a.pageScroll.Y != 0 {
		t.Fatal("filter/page reload retained stale scroll")
	}
}

// Poster requests refuse resolved private/local/shared addresses even when the hostname is allowed.
func TestStationDiscoveryPosterPrivateIP(t *testing.T) {
	for _, value := range []string{"127.0.0.1", "10.1.2.3", "192.168.0.1", "169.254.169.254", "100.64.0.1", "::1", "fc00::1", "fe80::1"} {
		if stationPosterPublicIP(net.ParseIP(value)) {
			t.Errorf("private IP accepted: %s", value)
		}
	}
	if !stationPosterPublicIP(net.ParseIP("8.8.8.8")) {
		t.Fatal("public IP rejected")
	}
}

// Public real covers are injected into the artwork cache; rendering makes zero image/media requests.
func TestStationDiscoveryRealPosterRender(t *testing.T) {
	directory := os.Getenv("STATION_POSTER_FIXTURES")
	if directory == "" {
		t.Skip("set STATION_POSTER_FIXTURES for real-cover acceptance")
	}
	a, _, _ := stationCatalogFixture(t)
	content, err := os.ReadFile(filepath.Join(directory, "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Data struct {
			List []vcp.StationCatalogDramaItem `json:"list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(content, &envelope); err != nil {
		t.Fatal(err)
	}
	if len(envelope.Data.List) < 5 {
		t.Fatal("need at least five real posters")
	}
	vm := a.stationCatalog
	vm.items = envelope.Data.List[:5]
	vm.total = 5
	vm.sort = "recent"
	vm.facets = vcp.StationCatalogFacets{Categories: []string{"都市豪门", "古装权谋"}, Tags: []string{"都市", "穿越", "逆袭", "悬疑", "家庭", "女强"}}
	for i, item := range vm.items {
		data, err := os.ReadFile(filepath.Join(directory, fmt.Sprintf("poster-%d.image", i)))
		if err != nil {
			t.Fatal(err)
		}
		bitmap, _, err := decodeArt(data)
		if err != nil {
			t.Fatal(err)
		}
		key := stationPosterURL(item.CoverURL)
		if key == "" {
			t.Fatal("real CDN not trusted")
		}
		a.art.art[key] = &artwork{bmp: bitmap, used: a.art.now()}
	}
	tt := ui.NewTester(a.dramasPage, 1440, 1200)
	tt.Frame()
	for _, text := range tt.Texts() {
		if strings.Contains(text, "精选 #") {
			t.Fatal("recent list invented curated rank")
		}
	}
	if len(a.art.busy) != 0 {
		t.Fatal("render attempted network instead of cached real covers")
	}
	if output := os.Getenv("NM_FRAMES"); output != "" {
		stationDiscoveryFrame(t, tt, output, "station-discovery-real-posters.png")
	}

}
