package app

import (
	"fmt"
	"log"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo"

	"netease-music-mygo/internal/vcp"
)

// playVideo loads and starts playing the given media URL inside the embedded WebView2.
// It also pauses any playing music to prevent audio collision.
func (a *app) playVideo(rawURL string) error {
	if rawURL == "" {
		return nil
	}
	prevURL := a.videoWebURL
	if a.dramaPlayback.token != "" && rawURL != a.dramaPlayback.url {
		a.endDramaPlayback()
	}
	a.videoWebURL = rawURL

	// Pause background music
	if a.pl != nil && a.pl.Playing() {
		a.pl.TogglePlay()
	}

	if a.win == nil {
		return nil
	}

	if a.videoWeb == nil || a.videoWeb.IsDestroyed() {
		v, err := a.win.NewWebView(mygo.WebViewOptions{
			URL:             rawURL,
			BackgroundColor: "#0b0b0e",
			Page: mygo.PageOptions{
				TrustedOrigins: []string{vcp.GetLocalStreamServer().GetBaseURL()},
			},
		})
		if err != nil {
			log.Printf("FlashMusic: create WebView failed: %v", err)
			return err
		}
		a.videoWeb = v

		// Hook player actions & fullscreen messages from embedded player page via Title updates
		v.Page().OnPageTitleUpdated(func(e *mygo.TitleEvent) {
			if raw, ok := strings.CutPrefix(e.Title, dramaStateTitlePrefix); ok {
				e.PreventDefault()
				a.acceptDramaProgress(raw)
			} else if token, ok := strings.CutPrefix(e.Title, "mygo:drama-failed:"); ok {
				e.PreventDefault()
				a.failDramaPlayback(token)
			} else if strings.HasPrefix(e.Title, "mygo:toggle-fullscreen:") {
				e.PreventDefault()
				if a.win != nil {
					if a.win.IsFullScreen() {
						a.win.SetFullScreen(false)
					} else {
						a.win.SetFullScreen(true)
					}
					a.redraw()
				}
			} else if strings.HasPrefix(e.Title, "mygo:exit-mtv:") {
				e.PreventDefault()
				if a.win != nil && a.win.IsFullScreen() {
					a.win.SetFullScreen(false)
				}
				a.stopVideo()
				a.mtvPlaying = false
				a.redraw()
			} else if strings.HasPrefix(e.Title, "mygo:exit-fullscreen:") {
				e.PreventDefault()
				if a.win != nil && a.win.IsFullScreen() {
					a.win.SetFullScreen(false)
					a.redraw()
				}
			} else if strings.HasPrefix(e.Title, "mygo:mtv-ended:") {
				e.PreventDefault()
				if a.mtvPlaying {
					a.playNextMtv()
				}
			} else if epStr, ok := strings.CutPrefix(e.Title, "mygo:drama-switched:"); ok {
				e.PreventDefault()
				parts := strings.Split(epStr, ":")
				if len(parts) > 0 {
					if ep, err := strconv.Atoi(parts[0]); err == nil && ep > 0 {
						a.activeEpisodeIndex = ep - 1
						a.dramaPlaying = true
						a.revealDramaEpisode()
						a.markDramaEpisodeWatched(a.getActiveDrama(), ep-1)
						a.redraw()
					}
				}
			} else if strings.HasPrefix(e.Title, "mygo:drama-ended:") {
				e.PreventDefault()
				if a.dramaPlaying && a.dramaAutoNext {
					a.playNextDramaEpisode()
				}
			} else if token, ok := strings.CutPrefix(e.Title, "mygo:drama-next:"); ok {
				e.PreventDefault()
				if a.dramaPlaying && (token == "" || a.dramaPlayback.token == "" || token == a.dramaPlayback.token) {
					a.playNextDramaEpisode()
				}
			} else if token, ok := strings.CutPrefix(e.Title, "mygo:drama-prev:"); ok {
				e.PreventDefault()
				if a.dramaPlaying && (token == "" || a.dramaPlayback.token == "" || token == a.dramaPlayback.token) {
					a.dramaPrevEpisode()
				}
			} else if strings.HasPrefix(e.Title, "mygo:play-next-episode:") {
				e.PreventDefault()
				if a.dramaPlaying {
					a.playNextDramaEpisode()
				}
			} else if strings.HasPrefix(e.Title, "mygo:play-prev-episode:") {
				e.PreventDefault()
				if a.dramaPlaying {
					a.dramaPrevEpisode()
				}
			}
		})
	} else {
		// 只有当前页面确实是同一部短剧的剧场页面时，才走单页无感热切；跨剧或从 blank 恢复必须 LoadURL
		if a.dramaPlaying && a.videoWeb.Page() != nil && a.win != nil {
			if targetEp, newToken, newTicket, ok := canSmoothSwitchTheater(prevURL, rawURL); ok {
				w := a.videoWeb
				js := fmt.Sprintf("window.__fmPlayEpisode && window.__fmPlayEpisode(%d, %q, %q)", targetEp, newToken, newTicket)
				a.win.Update(func() {
					if w != nil && !w.IsDestroyed() && w.Page() != nil {
						_, _ = w.Page().Eval(js)
					}
				})
				a.redraw()
				return nil
			}
		}
		if err := a.videoWeb.Page().LoadURL(rawURL); err != nil {
			log.Printf("FlashMusic: WebView LoadURL failed: %v", err)
			return err
		}
	}

	a.redraw()
	return nil
}

func canSmoothSwitchTheater(prevURL, nextURL string) (int, string, string, bool) {
	if prevURL == "" || !strings.Contains(prevURL, "/player/theater?") || !strings.Contains(nextURL, "/player/theater?") {
		return 0, "", "", false
	}
	pu, err1 := url.Parse(prevURL)
	nu, err2 := url.Parse(nextURL)
	if err1 != nil || err2 != nil {
		return 0, "", "", false
	}
	pq := pu.Query()
	nq := nu.Query()
	if pq.Get("drama_id") == "" || pq.Get("drama_id") != nq.Get("drama_id") {
		return 0, "", "", false
	}
	ep, err := strconv.Atoi(nq.Get("ep"))
	if err != nil || ep < 1 {
		return 0, "", "", false
	}
	return ep, nq.Get("playback_token"), nq.Get("station_ticket"), true
}

// stopVideo stops the active video playback and resets the viewport.
func (a *app) stopVideo() {
	a.endDramaPlayback()
	a.svPlaying = false
	a.dramaPlaying = false
	a.videoWebURL = ""
	if a.dramaMPV != nil {
		a.dramaMPV.Stop()
	}
	vcp.GetLocalStreamServer().CancelPlaybackSession()
	if a.videoWeb != nil && !a.videoWeb.IsDestroyed() {
		_ = a.videoWeb.Page().LoadURL("about:blank")
	}
	a.redraw()
}

func (a *app) endDramaPlayback() {
	if a.dramaPlayback.token != "" {
		a.captureDramaProgress()
		a.flushDramaLibrary()
		a.dramaPlayback = dramaPlaybackSession{}
		a.dramaPlaying = false
	}
}
