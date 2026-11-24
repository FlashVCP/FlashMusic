package app

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"netease-music-mygo/internal/vcp"
)

//go:embed cinemaassets/player.html
var cinemaPlayerHTML string

//go:embed cinemaassets/hls.min.js
var cinemaHLS string

//go:embed cinemaassets/HLS-LICENSE.txt
var cinemaHLSLicense string

const cinemaReportPrefix = "flashmusic:cinema:"
const cinemaBridgeMountTimeout = 6 * time.Second

func (a *app) selectCinemaEpisode(number int, seconds float64) {
	s := &a.cinema
	line := s.lineWithEpisode(number, s.line)
	if line < 0 {
		s.status = "这集暂时没有可用线路"
		return
	}
	s.flushProgress()
	if !validCinemaPosition(seconds) {
		seconds = 0
	}
	s.episode, s.position, s.failed = number, seconds, make(map[int]bool)
	s.playback = cinemaPlaybackBinding{}
	a.playCinemaLine(line)
}

func (a *app) playCinemaLine(line int) {
	s := &a.cinema
	stream := s.stream(line, s.episode)
	if stream == "" || s.endpoint != vcp.GetStationEndpoint() || a.win == nil {
		return
	}
	if s.web == nil || s.web.IsDestroyed() {
		web, err := a.win.NewWebView(mygo.WebViewOptions{BackgroundColor: "#101014"})
		if err != nil {
			s.status = "无法打开 Windows 播放器"
			return
		}
		s.web = web
		web.Page().OnPageTitleUpdated(func(e *mygo.TitleEvent) {
			token, raw, ok := strings.Cut(strings.TrimPrefix(e.Title, cinemaReportPrefix), ":")
			if !strings.HasPrefix(e.Title, cinemaReportPrefix) || !ok {
				return
			}
			e.PreventDefault()
			if token != s.token || s.web != web || a.route.page != pageCinema || s.endpoint != vcp.GetStationEndpoint() {
				return
			}
			var report cinemaReport
			if json.Unmarshal([]byte(raw), &report) == nil && s.playback.acceptReport(token, s.episode, s.line, report) {
				a.handleCinemaReport(report)
			}
		})
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		s.status = "无法启动播放器"
		return
	}
	token := hex.EncodeToString(nonce[:])
	paused := s.playback.episode == s.episode && s.playback.paused
	config, err := json.Marshal(struct {
		Token    string  `json:"token"`
		URL      string  `json:"url"`
		Position float64 `json:"position"`
		Autoplay bool    `json:"autoplay"`
	}{token, stream, s.position, !paused})
	if err != nil {
		s.status = "播放参数无效"
		return
	}
	s.flushProgress()
	s.token = token
	s.line, s.status = line, "正在连接线路…"
	if paused {
		s.status = "已暂停，点击视频内的播放键继续"
	}
	s.playback = cinemaPlaybackBinding{token: token, episode: s.episode, line: line, paused: paused}
	page := strings.NewReplacer(
		"/*HLS_LICENSE*/", cinemaHLSLicense,
		"/*HLS_LIBRARY*/", cinemaHLS,
		"/*PLAYER_CONFIG*/", string(config),
	).Replace(cinemaPlayerHTML)
	a.watchCinemaBridgeMount(s.web, token, s.episode, line)
	s.web.Page().LoadHTML(page, "")
	a.redraw()
}

func (a *app) watchCinemaBridgeMount(web *mygo.WebView, token string, episode, line int) {
	win := a.win
	time.AfterFunc(cinemaBridgeMountTimeout, func() {
		if win.IsDestroyed() {
			return
		}
		win.Update(func() {
			s := &a.cinema
			if win.IsDestroyed() || a.win != win || a.route.page != pageCinema || s.web != web || s.token != token ||
				s.endpoint != vcp.GetStationEndpoint() || s.episode != episode || s.line != line ||
				!s.playback.expireSilentAttempt(token, episode, line) {
				return
			}
			s.token = ""
			s.web = nil
			web.Destroy()
			s.status = "播放器页面未响应，请重试线路"
		})
	})
}

func (a *app) handleCinemaReport(report cinemaReport) {
	s := &a.cinema
	if report.Ready {
		s.updatePosition(report.Seconds)
	}
	switch report.Event {
	case "mounted":
		return
	case "ready":
		s.status = ""
	case "play":
		s.status = ""
		if !report.Ready {
			s.status = "正在连接线路…"
		}
	case "progress":
		if report.Playing && s.status != "" {
			s.status = ""
			a.redraw()
		}
		if time.Since(s.lastSave) >= 5*time.Second {
			s.flushProgress()
		}
		return
	case "pause":
		s.flushProgress()
		if !report.Ready {
			s.status = "已暂停，点击视频内的播放键继续"
			break
		}
		return
	case "seek":
		s.flushProgress()
		return
	case "manual":
		s.status = "点击视频内的播放键开始播放"
	case "unavailable":
		s.flushProgress()
		s.status = "当前线路不可用，已暂停，可重试线路"
	case "failed":
		s.flushProgress()
		if s.failed == nil {
			s.failed = make(map[int]bool)
		}
		s.failed[s.line] = true
		if next := s.nextLine(); next >= 0 {
			a.playCinemaLine(next)
		} else {
			s.status = "当前集的线路暂时不可用"
		}
	case "ended":
		for _, episode := range s.episodes() {
			if episode.Number > s.episode {
				a.selectCinemaEpisode(episode.Number, 0)
				return
			}
		}
		s.updatePosition(0)
		s.flushProgress()
		s.status = "播放完毕"
	}
	a.redraw()
}
