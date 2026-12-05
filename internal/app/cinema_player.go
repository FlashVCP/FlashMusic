package app

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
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
	if !a.captureCinemaProgress() {
		return
	}
	s.flushProgress()
	if !validCinemaPosition(seconds) {
		seconds = 0
	}
	introSec, _ := s.skipConfig()
	if seconds <= 1 && introSec > 0 && s.detail != nil && s.detail.Category != "电视直播" {
		seconds = float64(introSec)
		a.toast = fmt.Sprintf("已自动跳过片头 %ds", introSec)
	}
	s.episode, s.position, s.failed, s.lineLocked, s.slowPrompt, s.outroSkipped = number, seconds, make(map[int]bool), false, false, false
	s.playback = cinemaPlaybackBinding{}
	a.playCinemaLine(line)
}

func (a *app) playCinemaLine(line int) {
	s := &a.cinema
	stream := s.stream(line, s.episode)
	if stream == "" || s.endpoint != vcp.GetStationEndpoint() || a.win == nil {
		return
	}
	if !a.captureCinemaProgress() {
		return
	}

	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		s.status = "无法启动播放器"
		return
	}
	token := hex.EncodeToString(nonce[:])
	paused := s.playback.episode == s.episode && s.playback.paused

	if !paused {
		a.stopOtherAudioSources("cinema")
	}

	// Prefer native libmpv dual-slot player (HEVC/4K/fast HLS seek & standby preloading)
	if a.cinemaMPV == nil {
		if p, err := newDramaMPVPlayer(a); err == nil {
			a.cinemaMPV = p
		}
	}
	if a.cinemaMPV != nil {
		if s.web != nil {
			s.web.Destroy()
			s.web = nil
		}
		s.flushProgress()
		s.token = token
		s.line, s.status, s.slowPrompt = line, "正在连接线路…", false
		if paused {
			s.status = "已暂停，点击视频内的播放键继续"
		}
		s.playback = cinemaPlaybackBinding{token: token, episode: s.episode, line: line, paused: paused}
		win := a.win
		epNum := s.episode
		endpoint := s.endpoint
		a.cinemaMPV.PlayDirectStream(
			s.selected.ID,
			stream,
			epNum,
			s.position,
			token,
			paused,
			func(curEp int) (int, string) {
				var nextEp int
				var nextURL string
				if win != nil && !win.IsDestroyed() {
					done := make(chan struct{})
					win.Update(func() {
						defer close(done)
						cs := &a.cinema
						if cs.endpoint != endpoint || cs.line != line {
							return
						}
						for _, ep := range cs.episodes() {
							if ep.Number > curEp {
								if u := cs.stream(line, ep.Number); u != "" {
									nextEp = ep.Number
									nextURL = u
								}
								break
							}
						}
					})
					<-done
				}
				return nextEp, nextURL
			},
			func(ev string, tok string, pos float64, ready bool, isPaused bool) {
				if win == nil || win.IsDestroyed() {
					return
				}
				win.Update(func() {
					cs := &a.cinema
					if a.win != win || win.IsDestroyed() || a.route.page != pageCinema || cs.token != tok ||
						cs.endpoint != vcp.GetStationEndpoint() || cs.line != line {
						return
					}
					if ev == "slow_prompt" {
						if !cs.slowPrompt {
							cs.slowPrompt = true
							a.redraw()
						}
						return
					}
					if ev == "slow_failover" || ev == "slow" {
						if cs.lineLocked {
							cs.slowPrompt = true
							a.redraw()
							return
						}
						if cs.failed == nil {
							cs.failed = make(map[int]bool)
						}
						cs.failed[cs.line] = true
						if next := cs.nextLine(); next >= 0 && cs.detail != nil && next < len(cs.detail.Sources) {
							if pos > 0 {
								cs.updatePosition(pos)
							}
							name := cs.detail.Sources[next].Name
							if name == "" {
								name = fmt.Sprintf("线路 %d", next+1)
							}
							a.toast = "当前线路长时间无响应，已切换至 " + name
							a.playCinemaLine(next)
						} else {
							cs.slowPrompt = true
							a.redraw()
						}
						return
					}
					report := cinemaReport{Event: ev, Seconds: pos, Ready: ready, Playing: !isPaused}
					if cs.playback.acceptReport(tok, cs.episode, cs.line, report) {
						a.handleCinemaReport(report)
					}
				})
			},
		)
		a.redraw()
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
			a.setCinemaFullscreen(false)
			web.Destroy()
			s.status = "播放器页面未响应，请重试线路"
		})
	})
}

// captureCinemaProgress reports whether the caller still owns playback after EvalContext pumps UI events.
func (a *app) captureCinemaProgress() bool {
	s := &a.cinema
	if a.cinemaMPV != nil && s.token != "" {
		snap := a.cinemaMPV.snapshot()
		if snap.position > 0 {
			s.updatePosition(snap.position)
		}
		return true
	}
	if s.snapshotting || s.web == nil || s.web.IsDestroyed() || !s.canSnapshotProgress() {
		return true
	}
	web, token, endpoint := s.web, s.token, s.endpoint
	episode, line, sequence := s.episode, s.line, s.playback.lastSequence
	selected, route := s.selected, a.route
	s.snapshotting = true
	defer func() { s.snapshotting = false }()
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	value, err := web.Page().EvalContext(ctx, "window.__fmCinemaState?.()")
	if a.route != route || s.selected != selected || s.web != web || s.token != token ||
		s.episode != episode || s.line != line || s.endpoint != endpoint || endpoint != vcp.GetStationEndpoint() {
		return false
	}
	if err == nil && sequence == s.playback.lastSequence {
		raw, ok := value.(string)
		var snapshot cinemaProgressSnapshot
		if ok && json.Unmarshal([]byte(raw), &snapshot) == nil {
			s.applyPlaybackSnapshot(snapshot)
		}
	}
	return true
}

func (a *app) stepCinemaEpisode(delta int) {
	s := &a.cinema
	eps := s.episodes()
	for i, ep := range eps {
		if ep.Number == s.episode {
			target := i + delta
			if target >= 0 && target < len(eps) {
				a.selectCinemaEpisode(eps[target].Number, 0)
				a.redraw()
			}
			return
		}
	}
}

func (a *app) setCinemaFullscreen(full bool) {
	s := &a.cinema
	hasWeb := s.web != nil && !s.web.IsDestroyed()
	hasMPV := a.cinemaMPV != nil && s.token != ""
	if full && (a.route.page != pageCinema || (!hasWeb && !hasMPV)) {
		return
	}
	s.fullscreen = full
	if a.win != nil && !a.win.IsDestroyed() {
		a.win.SetFullScreen(full)
		if s.web != nil && !s.web.IsDestroyed() && s.token != "" {
			s.web.Focus()
		}
		a.redraw()
	}
}

func (a *app) requestCinemaFullscreen(event string) {
	win, web, token := a.win, a.cinema.web, a.cinema.token
	if win == nil || web == nil || token == "" {
		return
	}
	win.Update(func() {
		s := &a.cinema
		if a.win != win || win.IsDestroyed() || a.route.page != pageCinema || s.web != web ||
			s.token != token || s.endpoint != vcp.GetStationEndpoint() {
			return
		}
		if event == "exit-fullscreen" {
			a.setCinemaFullscreen(false)
		} else {
			a.setCinemaFullscreen(!s.fullscreen || !win.IsFullScreen())
		}
	})
}

func (a *app) handleCinemaReport(report cinemaReport) {
	s := &a.cinema
	if report.Event == "toggle-fullscreen" || report.Event == "exit-fullscreen" {
		a.requestCinemaFullscreen(report.Event)
		return
	}
	if report.Ready && report.Playing && (report.Event == "ready" || report.Event == "play") &&
		a.pl != nil && a.pl.Playing() {
		a.pl.TogglePlay()
	}
	if report.Ready {
		s.updatePosition(report.Seconds)
	}
	switch report.Event {
	case "mounted":
		return
	case "ready":
		s.status = ""
		s.slowPrompt = false
		a.prefetchCinemaAdjacentEpisodes()
	case "play":
		s.status = ""
		s.slowPrompt = false
		if !report.Ready {
			s.status = "正在连接线路…"
		} else {
			a.prefetchCinemaAdjacentEpisodes()
		}
	case "progress":
		if report.Playing && (s.status != "" || s.slowPrompt) {
			s.status = ""
			s.slowPrompt = false
			a.redraw()
		}
		if report.Playing && !s.outroSkipped && s.detail != nil && s.detail.Category != "电视直播" && len(s.episodes()) > 1 && a.cinemaMPV != nil {
			if _, outroSec := s.skipConfig(); outroSec > 0 {
				snap := a.cinemaMPV.snapshot()
				if snap.duration > float64(outroSec+60) && report.Seconds >= snap.duration-float64(outroSec) {
					for _, ep := range s.episodes() {
						if ep.Number > s.episode {
							s.outroSkipped = true
							a.toast = fmt.Sprintf("已跳过片尾，自动播放第 %d 集", ep.Number)
							a.selectCinemaEpisode(ep.Number, 0)
							a.redraw()
							return
						}
					}
				}
			}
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
			a.setCinemaFullscreen(false)
			s.status = "当前集的线路暂时不可用"
		}
	case "ended":
		for _, episode := range s.episodes() {
			if episode.Number > s.episode {
				a.toast = fmt.Sprintf("自动播放第 %d 集", episode.Number)
				a.selectCinemaEpisode(episode.Number, 0)
				a.redraw()
				return
			}
		}
		s.updatePosition(0)
		s.flushProgress()
		s.status = "播放完毕"
	}
	a.redraw()
}

func (a *app) prefetchCinemaAdjacentEpisodes() {
	s := &a.cinema
	if a.cinemaMPV == nil || s.detail == nil || s.line < 0 || s.line >= len(s.detail.Sources) {
		return
	}
	eps := s.episodes()
	if len(eps) <= 1 {
		return
	}
	var urls []string
	for _, ep := range eps {
		if ep.Number > s.episode {
			if u := s.stream(s.line, ep.Number); u != "" {
				urls = append(urls, u)
				if len(urls) >= 10 {
					break
				}
			}
		}
	}
	if len(urls) > 0 {
		a.cinemaMPV.PrefetchDirectStreams(urls)
	}
}
