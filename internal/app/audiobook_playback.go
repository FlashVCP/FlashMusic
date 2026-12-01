package app

import (
	"fmt"
	"log"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"netease-music-mygo/internal/vcp"
)

// AudiobookPlaybackInfo keeps the metadata of the currently playing audiobook or novel chapter.
type AudiobookPlaybackInfo struct {
	BookID       string
	BookTitle    string
	Author       string
	CoverURL     string
	ChapterID    string
	ChapterTitle string
	ChapterIndex int
	Type         string // "audiobook" or "novel"
	PlayURL      string // Direct CENC source URL
	KeyHex       string // AES-128-CTR decryption key
	BackupURL    string // Optional backup CDN URL
}

// ensureAudiobookWeb initializes or returns the background audio playback WebView.
func (a *app) ensureAudiobookWeb() (*mygo.WebView, error) {
	if a.audiobookWeb != nil && !a.audiobookWeb.IsDestroyed() {
		return a.audiobookWeb, nil
	}
	if a.win == nil {
		return nil, fmt.Errorf("main window not initialized")
	}

	initialURL := fmt.Sprintf("%s/player/audiobook", vcp.GetLocalStreamServer().GetBaseURL())
	v, err := a.win.NewWebView(mygo.WebViewOptions{
		URL:             initialURL,
		BackgroundColor: "#0b0b0e",
		Page: mygo.PageOptions{
			TrustedOrigins: []string{vcp.GetLocalStreamServer().GetBaseURL()},
		},
	})
	if err != nil {
		log.Printf("FlashMusic: failed to create audiobook web view: %v", err)
		return nil, err
	}

	v.Page().OnPageTitleUpdated(func(e *mygo.TitleEvent) {
		title := e.Title
		if raw, ok := strings.CutPrefix(title, "mygo:ab-state:"); ok {
			e.PreventDefault()
			// format: curSec:durSec:isPaused
			parts := strings.Split(raw, ":")
			if len(parts) >= 3 {
				cur, _ := strconv.ParseFloat(parts[0], 64)
				dur, _ := strconv.ParseFloat(parts[1], 64)
				paused := parts[2] == "1"
				a.audiobookCurrentSec = cur
				if dur > 0 {
					a.audiobookDurationSec = dur
				}
				a.audiobookIsPaused = paused
				a.redraw()
			}
		} else if strings.HasPrefix(title, "mygo:ab-ended:") {
			e.PreventDefault()
			a.audiobookNextChapter()
		} else if rawErr, ok := strings.CutPrefix(title, "mygo:ab-error:"); ok {
			e.PreventDefault()
			log.Printf("FlashMusic: audiobook playback error: %s", rawErr)
		}
	})

	a.audiobookWeb = v
	return v, nil
}

// stopOtherAudioSources ensures strict single-channel audio isolation across music, radio, live, audiobook, short drama, mtv, and cinema.
func (a *app) stopOtherAudioSources(keep string) {
	if keep != "music" && a.pl != nil && a.pl.Playing() {
		a.pl.Pause()
	}
	if keep != "radio" && a.radio.playing != nil {
		a.radio.playing = nil
		a.radio.token = ""
		a.radio.status = ""
		a.radio.paused = false
		if keep != "cinema" && keep != "live" && a.cinemaMPV != nil {
			a.cinemaMPV.Stop()
		}
	}
	if keep != "live" && (a.live.selected != nil || a.live.token != "") {
		a.live.selected = nil
		a.live.token = ""
		a.live.streamURL = ""
		a.live.paused = false
		a.live.streamBusy = false
		if keep != "cinema" && keep != "radio" && a.cinemaMPV != nil {
			a.cinemaMPV.Stop()
		}
	}
	if keep != "audiobook" && a.audiobookPlaying {
		a.stopAudiobook()
	}
	if keep != "drama" && (a.dramaPlaying || a.svPlaying || a.dramaMiniPiP) {
		a.dramaMiniPiP = false
		a.stopVideo()
	}
	if keep != "mtv" && a.mtvPlaying {
		a.mtvPlaying = false
		a.stopVideo()
	}
	if keep != "cinema" && (a.cinema.selected != nil || a.cinema.token != "") {
		a.captureCinemaProgress()
		a.cinema.token = ""
		if a.cinema.web != nil {
			a.cinema.web.Destroy()
			a.cinema.web = nil
		}
		if keep != "live" && keep != "radio" && a.cinemaMPV != nil {
			a.cinemaMPV.Stop()
		}
	}
}

// playAudiobookTrack begins playback of an audiobook or novel chapter via in-process local CENC decrypt loopback.
func (a *app) playAudiobookTrack(info AudiobookPlaybackInfo, resumeSec float64) {
	// 1. Stop/pause all other audio/video sources to prevent mixing
	a.stopOtherAudioSources("audiobook")

	// 2. Set active audiobook state
	a.audiobookPlaying = true
	a.audiobookIsPaused = false
	a.audiobookTrack = &info
	a.audiobookCurrentSec = resumeSec
	a.audiobookDurationSec = 0

	// 3. Construct local CENC decrypted stream URL
	baseLocal := vcp.GetLocalStreamServer().GetBaseURL()
	streamURL := fmt.Sprintf("%s/stream/cenc?url=%s&key=%s",
		baseLocal,
		url.QueryEscape(info.PlayURL),
		url.QueryEscape(info.KeyHex),
	)
	if info.BackupURL != "" {
		streamURL += "&bu=" + url.QueryEscape(info.BackupURL)
	}

	playerURL := fmt.Sprintf("%s/player/audiobook?src=%s&resume=%.2f&title=%s",
		baseLocal,
		url.QueryEscape(streamURL),
		resumeSec,
		url.QueryEscape(info.ChapterTitle),
	)

	web, err := a.ensureAudiobookWeb()
	if err != nil {
		a.toast = "初始化听书音频引擎失败"
		return
	}

	if err := web.Page().LoadURL(playerURL); err != nil {
		log.Printf("FlashMusic: audiobook web LoadURL failed: %v", err)
	}

	badge := "听书"
	if info.Type == "novel" {
		badge = "小说朗读"
	}
	a.toast = fmt.Sprintf("正在播放%s《%s》%s", badge, info.BookTitle, info.ChapterTitle)
	a.redraw()
}

// toggleAudiobookPlay toggles pause/resume on the active audiobook stream.
func (a *app) toggleAudiobookPlay() {
	if a.audiobookWeb == nil || a.audiobookWeb.IsDestroyed() {
		return
	}
	a.audiobookIsPaused = !a.audiobookIsPaused
	if !a.audiobookIsPaused {
		a.stopOtherAudioSources("audiobook")
	}
	_, _ = a.audiobookWeb.Page().Eval("window.togglePlay()")
	a.redraw()
}

// seekAudiobook jumps to target second within the active audiobook chapter.
func (a *app) seekAudiobook(sec float64) {
	if a.audiobookWeb == nil || a.audiobookWeb.IsDestroyed() {
		return
	}
	a.audiobookCurrentSec = sec
	_, _ = a.audiobookWeb.Page().Eval(fmt.Sprintf("window.seekAudio(%.2f)", sec))
	a.redraw()
}

// stopAudiobook stops any active audiobook playback.
func (a *app) stopAudiobook() {
	a.audiobookPlaying = false
	a.audiobookTrack = nil
	if a.audiobookWeb != nil && !a.audiobookWeb.IsDestroyed() {
		_ = a.audiobookWeb.Page().LoadURL("about:blank")
	}
	a.redraw()
}

// audiobookNextChapter switches to the next chapter in the current book.
func (a *app) audiobookNextChapter() {
	if a.audiobookTrack == nil {
		return
	}
	track := *a.audiobookTrack
	if track.Type == "audiobook" {
		if a.audiobookActiveBook != nil && len(a.audiobookChapters) > 0 {
			nextIdx := a.currentChapterIdx + 1
			if nextIdx < len(a.audiobookChapters) {
				a.playAudiobook(*a.audiobookActiveBook, nextIdx)
			}
		}
	} else if track.Type == "novel" {
		if a.novelActiveBook != nil && len(a.novelChapters) > 0 && a.novelActiveChapter != nil {
			for i, ch := range a.novelChapters {
				if ch.ItemID == a.novelActiveChapter.ItemID && i+1 < len(a.novelChapters) {
					a.openNovelReader(*a.novelActiveBook, i+1)
					// auto-start reading next chapter
					time.AfterFunc(600*time.Millisecond, func() {
						a.post(func() {
							a.playCurrentNovelChapterAudio()
						})
					})
					break
				}
			}
		}
	}
}

// audiobookPrevChapter switches to the previous chapter in the current book.
func (a *app) audiobookPrevChapter() {
	if a.audiobookTrack == nil {
		return
	}
	track := *a.audiobookTrack
	if track.Type == "audiobook" {
		if a.audiobookActiveBook != nil && a.currentChapterIdx > 0 {
			a.playAudiobook(*a.audiobookActiveBook, a.currentChapterIdx-1)
		}
	} else if track.Type == "novel" {
		if a.novelActiveBook != nil && len(a.novelChapters) > 0 && a.novelActiveChapter != nil {
			for i, ch := range a.novelChapters {
				if ch.ItemID == a.novelActiveChapter.ItemID && i > 0 {
					a.openNovelReader(*a.novelActiveBook, i-1)
					time.AfterFunc(600*time.Millisecond, func() {
						a.post(func() {
							a.playCurrentNovelChapterAudio()
						})
					})
					break
				}
			}
		}
	}
}
