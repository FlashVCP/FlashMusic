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
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"netease-music-mygo/internal/vcp"
)

const cinemaPageSize = 60

type cinemaResume struct {
	Episode int     `json:"episode"`
	Seconds float64 `json:"seconds"`
}

type cinemaState struct {
	endpoint, category, query string
	list                      []vcp.VodItem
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
	status       string

	progressPath string
	records      map[string]cinemaResume
	dirty        bool
	lastSave     time.Time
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
	if page == 1 && query == "" {
		if dir, err := mygo.App.Path(mygo.PathCache); err == nil && dir != "" {
			cachePath = filepath.Join(dir, "cinema", cinemaScope(endpoint), cinemaScope(category)+".json")
			var cached vcp.VodPage
			if loadCinemaJSON(cachePath, &cached) == nil {
				s.list, s.page, s.total = uniqueCinemaItems(cached.List), 1, cached.Total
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
		result, err := vcp.FetchVodPage(ctx, endpoint, category, query, page, cinemaPageSize)
		win.Update(func() {
			if ctx.Err() != nil || a.route.page != pageCinema || endpoint != vcp.GetStationEndpoint() {
				return
			}
			s.catalogBusy = false
			if err != nil {
				s.catalogErrorPage = page
			} else {
				result.List = uniqueCinemaItems(result.List)
				if page == 1 {
					s.list = result.List
				} else {
					s.list = uniqueCinemaItems(append(s.list, result.List...))
				}
				s.page, s.total = page, result.Total
				if len(result.List) == 0 && page > 1 {
					s.total = len(s.list)
				}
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

func (a *app) selectCinema(item vcp.VodItem) {
	if !a.closeCinemaDetail() {
		return
	}
	s := &a.cinema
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
			episodes := s.episodes()
			resume := s.records[s.resumeKey()]
			if s.lineWithEpisode(resume.Episode, -1) < 0 {
				resume = cinemaResume{}
				if len(episodes) > 0 {
					resume.Episode = episodes[0].Number
				}
			}
			a.selectCinemaEpisode(resume.Episode, resume.Seconds)
			a.redraw()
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
	if s.detail != nil {
		for i := range s.detail.Sources {
			if i != s.line && !s.failed[i] && s.stream(i, s.episode) != "" {
				return i
			}
		}
	}
	return -1
}

func (s *cinemaState) resumeKey() string {
	return cinemaScope(s.endpoint) + "/" + s.detail.ID
}

func (s *cinemaState) updatePosition(seconds float64) {
	if s.detail == nil || s.episode < 1 || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 {
		return
	}
	s.position = seconds
	s.records[s.resumeKey()] = cinemaResume{Episode: s.episode, Seconds: seconds}
	s.dirty = true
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
	s.token, s.playback = "", cinemaPlaybackBinding{}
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
