package app

import (
	"fmt"
	"log"
	"strings"

	"github.com/egoist/mygo"

	"netease-music-mygo/internal/vcp"
)

// playVideo loads and starts playing the given media URL inside the embedded WebView2.
// It also pauses any playing music to prevent audio collision.
func (a *app) playVideo(url string) error {
	if url == "" {
		return nil
	}
	if a.dramaPlayback.token != "" && url != a.dramaPlayback.url {
		a.endDramaPlayback()
	}
	a.videoWebURL = url

	// Pause background music
	if a.pl != nil && a.pl.Playing() {
		a.pl.TogglePlay()
	}

	if a.win == nil {
		return nil
	}

	if a.videoWeb == nil || a.videoWeb.IsDestroyed() {
		v, err := a.win.NewWebView(mygo.WebViewOptions{
			URL:             url,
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
		// 若当前微短剧正在播放，且新目标仍然是同源影院播放页，优先尝试无刷新无缝切集 (SPA In-Page Seamless Switch)
		if a.dramaPlaying && strings.Contains(url, "/player/theater?") && a.videoWeb.Page() != nil {
			script := fmt.Sprintf(`(function(){
				if (typeof window.__fmSeamlessSwitch === 'function') {
					return window.__fmSeamlessSwitch(%q) ? 'ok' : 'fallback';
				}
				return 'fallback';
			})()`, url)
			if res, err := a.videoWeb.Page().Eval(script); err == nil && fmt.Sprint(res) == "ok" {
				a.redraw()
				return nil
			}
		}

		if err := a.videoWeb.Page().LoadURL(url); err != nil {
			log.Printf("FlashMusic: WebView LoadURL failed: %v", err)
			return err
		}
	}

	a.redraw()
	return nil
}

// stopVideo stops the active video playback and resets the viewport.
func (a *app) stopVideo() {
	a.endDramaPlayback()
	a.svPlaying = false
	a.dramaPlaying = false
	a.videoWebURL = ""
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
