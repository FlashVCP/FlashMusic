package app

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/mpv"
	"netease-music-mygo/internal/vcp"
)

const (
	mpvMainCacheBytes    int64 = 128 * 1024 * 1024
	mpvStandbyCacheBytes int64 = 8 * 1024 * 1024
	mpvMaxRenderDim            = 1920
	mpvStallDebounce           = 1000 * time.Millisecond
	mpvAutoRetryMax            = 2
)

// redactURLForLog 仅保留协议与主机名，避免把令牌/签名写进日志。
func redactURLForLog(raw string) string {
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		if j := strings.IndexAny(rest, "/?"); j >= 0 {
			rest = rest[:j]
		}
		return raw[:i+3] + rest
	}
	return "(local-or-unknown)"
}

type mpvSlot struct {
	id         int
	client     *mpv.Client
	rc         *mpv.RenderContext
	frameWake  chan struct{}
	closed     atomic.Bool

	// Double-buffered RGBA frames rendered off the UI thread
	bufMu     sync.Mutex
	frontRGBA *image.RGBA
	backRGBA  *image.RGBA
	hasNew    bool
	bitmap    *ui.Bitmap
	hasFrame  bool

	mu          sync.Mutex
	episode     int
	downloadKey string
	token       string
	url         string
	isLocal     bool
	plan        *vcp.TheaterStreamPlan
	quality  string
	ready    bool
	videoW   int
	videoH   int
	position float64
	duration float64
	ahead    float64
	paused   bool
	caching  bool
}

type dramaMPVPlayer struct {
	app *app

	mu           sync.Mutex
	slots        [2]*mpvSlot
	activeIdx    int
	generation   uint64
	closed       bool
	loading      bool
	loadingMsg   string
	stalled      bool
	stallTimer     *time.Timer
	stallFailTimer *time.Timer
	loadWatchdog   *time.Timer
	loadFailTimer  *time.Timer
	stallHits      []time.Time
	prefetchCancel context.CancelFunc
	errorMsg     string
	drama        *vcp.DramaItem
	episodeIndex int
	volume       float64
	muted        bool
	speed        float64
	coverFill    bool
	sleepTimer   *time.Timer
	sleepEndEp   bool
	sleepLabel   string

	// 加载失败自动重试：同一集最多 mpvAutoRetryMax 次，成功加载后清零
	autoRetryEp int
	autoRetryN  int

	// Standby preloading state
	standbyLoading bool
	standbyFailed  bool
	standbyCancel  context.CancelFunc
	hlsProxy       *hlsStreamProxy

	// Direct stream mode callbacks (for cinema long-form / HLS playback)
	directMode     bool
	directVodID    string
	resolveNextURL func(curEp int) (int, string)
	onDirectEvent   func(event string, token string, pos float64, ready bool, paused bool)

	// UI state
	controlsVisible bool
	controlsHover   bool
	lastMoveAt      time.Time
	openMenu        string
	lastUITickAt    time.Time
	lastReportSec   float64
	lastReportAt    time.Time
}

func newDramaMPVPlayer(a *app) (*dramaMPVPlayer, error) {
	if !mpv.Available() {
		return nil, fmt.Errorf("libmpv unavailable")
	}
	p := &dramaMPVPlayer{
		app:             a,
		volume:          100,
		speed:           1.0,
		controlsVisible: true,
		lastMoveAt:      time.Now(),
	}
	if proxy, err := newHLSStreamProxy(); err == nil {
		p.hlsProxy = proxy
	}
	for i := 0; i < 2; i++ {
		slot, err := p.initSlot(i)
		if err != nil {
			p.Close()
			return nil, err
		}
		p.slots[i] = slot
	}
	return p, nil
}

func (p *dramaMPVPlayer) initSlot(id int) (*mpvSlot, error) {
	c, err := mpv.New()
	if err != nil {
		return nil, err
	}
	s := &mpvSlot{
		id:        id,
		client:    c,
		frameWake: make(chan struct{}, 1),
		episode:   -1,
		paused:    true,
	}
	rc, err := c.CreateSWRenderContext(func() {
		select {
		case s.frameWake <- struct{}{}:
		default:
		}
	})
	if err != nil {
		c.Close()
		return nil, err
	}
	s.rc = rc

	_ = c.ObserveProperty("time-pos", 1, mpv.FormatDouble)
	_ = c.ObserveProperty("duration", 2, mpv.FormatDouble)
	_ = c.ObserveProperty("demuxer-cache-duration", 3, mpv.FormatDouble)
	_ = c.ObserveProperty("pause", 4, mpv.FormatFlag)
	_ = c.ObserveProperty("paused-for-cache", 5, mpv.FormatFlag)
	_ = c.ObserveProperty("eof-reached", 6, mpv.FormatFlag)
	_ = c.ObserveProperty("video-params/w", 7, mpv.FormatInt64)
	_ = c.ObserveProperty("video-params/h", 8, mpv.FormatInt64)

	go p.renderLoop(s)
	go p.eventLoop(s)
	return s, nil
}

// renderLoop decodes RGBA frames off the main UI thread into a back buffer,
// then swaps front/back buffers so the UI thread only uploads the ready texture.
func (p *dramaMPVPlayer) renderLoop(s *mpvSlot) {
	for {
		select {
		case <-s.frameWake:
			if s.closed.Load() {
				return
			}
			if !s.rc.NeedsRender() {
				continue
			}
			s.mu.Lock()
			vw, vh := s.videoW, s.videoH
			s.mu.Unlock()
			if vw <= 0 || vh <= 0 {
				vw, vh = 720, 1280
			}
			rw, rh := fitRenderBounds(vw, vh, mpvMaxRenderDim)

			s.bufMu.Lock()
			back := s.backRGBA
			s.bufMu.Unlock()
			if back == nil || back.Bounds().Dx() != rw || back.Bounds().Dy() != rh {
				back = image.NewRGBA(image.Rect(0, 0, rw, rh))
			}
			if err := s.rc.RenderSW(back); err != nil {
				continue
			}

			s.bufMu.Lock()
			s.backRGBA = s.frontRGBA
			s.frontRGBA = back
			s.hasNew = true
			s.hasFrame = true
			s.bufMu.Unlock()

			p.mu.Lock()
			isActive := !p.closed && p.slots[p.activeIdx] == s
			p.mu.Unlock()
			if isActive {
				p.requestRedraw()
			}
		}
	}
}

func (p *dramaMPVPlayer) requestRedraw() {
	if p.app != nil && p.app.win != nil {
		p.app.win.Update(func() {
			p.app.redraw()
		})
	}
}

func (p *dramaMPVPlayer) eventLoop(s *mpvSlot) {
	for !s.closed.Load() {
		ev := s.client.WaitEvent(0.2)
		if s.closed.Load() || ev.ID == mpv.EventShutdown {
			return
		}
		switch ev.ID {
		case mpv.EventFileLoaded, mpv.EventPlaybackRestart:
			p.onSlotLoaded(s)
		case mpv.EventEndFile:
			p.onSlotEndFile(s, ev.EndReason, ev.EndError)
		case mpv.EventPropertyChange:
			p.onSlotProperty(s, ev)
		}
	}
}

func (p *dramaMPVPlayer) onSlotLoaded(s *mpvSlot) {
	s.mu.Lock()
	ep := s.episode
	token := s.token
	s.mu.Unlock()

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	isActive := p.slots[p.activeIdx] == s
	if isActive {
		p.loading = false
		p.loadingMsg = ""
		p.errorMsg = ""
		p.autoRetryN = 0
		p.cancelWatchdogLocked()
		p.cancelStallLocked()
		directCb := p.onDirectEvent
		paused := s.paused
		pos := s.position
		p.mu.Unlock()
		if directCb != nil && token != "" {
			directCb("ready", token, pos, true, paused)
		}
		select {
		case s.frameWake <- struct{}{}:
		default:
		}
		p.requestRedraw()
		return
	}
	if ep >= 0 && token != "" {
		s.mu.Lock()
		s.ready = true
		s.mu.Unlock()
		p.standbyLoading = false
		p.mu.Unlock()
		select {
		case s.frameWake <- struct{}{}:
		default:
		}
		return
	}
	p.mu.Unlock()
}

func (p *dramaMPVPlayer) onSlotEndFile(s *mpvSlot, reason mpv.EndFileReason, code int32) {
	p.mu.Lock()
	if p.closed || p.slots[p.activeIdx] != s {
		p.mu.Unlock()
		return
	}
	drama := p.drama
	ep := p.episodeIndex
	sleepEnd := p.sleepEndEp
	directCb := p.onDirectEvent
	autoNext := p.app != nil && p.app.dramaAutoNext
	p.mu.Unlock()

	s.mu.Lock()
	dur := s.duration
	tok := s.token
	s.mu.Unlock()

	if reason == mpv.EndFileError {
		s.mu.Lock()
		failURL := s.url
		isLocal := s.isLocal
		failPos := s.position
		s.mu.Unlock()
		log.Printf("[drama-mpv] end-file error code=%d ep=%d local=%v url=%s", code, ep, isLocal, redactURLForLog(failURL))

		p.mu.Lock()
		p.cancelStallLocked()
		if p.autoRetryEp != ep {
			p.autoRetryEp = ep
			p.autoRetryN = 0
		}
		if directCb == nil && !isLocal && drama != nil && p.autoRetryN < mpvAutoRetryMax {
			p.autoRetryN++
			attempt := p.autoRetryN
			gen := p.generation
			p.loading = true
			p.loadingMsg = fmt.Sprintf("网络波动，正在重试 (%d/%d)", attempt, mpvAutoRetryMax)
			p.errorMsg = ""
			p.mu.Unlock()
			p.requestRedraw()
			time.AfterFunc(time.Duration(attempt)*700*time.Millisecond, func() {
				p.mu.Lock()
				stale := p.closed || p.generation != gen
				p.mu.Unlock()
				if stale {
					return
				}
				p.PlayEpisode(drama, ep, failPos, tok)
			})
			return
		}
		p.loading = false
		p.errorMsg = fmt.Sprintf("视频播放失败 (code %d)", code)
		p.mu.Unlock()
		if directCb != nil && tok != "" {
			directCb("failed", tok, dur, false, true)
		}
		p.requestRedraw()
		return
	}
	if reason != mpv.EndFileEOF {
		return
	}

	if directCb != nil && tok != "" {
		directCb("ended", tok, dur, true, false)
		return
	}

	if p.app != nil && p.app.win != nil {
		p.app.win.Update(func() {
			p.app.consumeDramaProgress(dramaPlaybackReport{
				Token:    tok,
				Sequence: uint64(time.Now().UnixNano()),
				Second:   dur,
				Ended:    true,
			})
		})
	}

	if sleepEnd {
		p.mu.Lock()
		p.sleepEndEp = false
		p.sleepLabel = ""
		p.mu.Unlock()
		_ = s.client.SetPropertyFlag("pause", true)
		p.requestRedraw()
		return
	}

	if autoNext && drama != nil && ep+1 < dramaEpisodeCount(drama) {
		p.app.win.Update(func() {
			p.app.playNextDramaEpisode()
		})
	}
}

func (p *dramaMPVPlayer) onSlotProperty(s *mpvSlot, ev mpv.Event) {
	s.mu.Lock()
	switch ev.PropName {
	case "time-pos":
		if ev.PropDouble >= 0 && !math.IsNaN(ev.PropDouble) {
			s.position = ev.PropDouble
		}
	case "duration":
		if ev.PropDouble > 0 && !math.IsNaN(ev.PropDouble) {
			s.duration = ev.PropDouble
		}
	case "demuxer-cache-duration":
		if ev.PropDouble >= 0 && !math.IsNaN(ev.PropDouble) {
			s.ahead = ev.PropDouble
		}
	case "pause":
		s.paused = ev.PropBool
	case "paused-for-cache":
		s.caching = ev.PropBool
	case "video-params/w":
		if ev.PropInt64 > 0 {
			s.videoW = int(ev.PropInt64)
		}
	case "video-params/h":
		if ev.PropInt64 > 0 {
			s.videoH = int(ev.PropInt64)
		}
	case "eof-reached":
		if ev.PropBool {
			s.mu.Unlock()
			p.onSlotEndFile(s, mpv.EndFileEOF, 0)
			return
		}
	}
	pos, dur, ahead, caching := s.position, s.duration, s.ahead, s.caching
	tok := s.token
	s.mu.Unlock()

	p.mu.Lock()
	if p.closed || p.slots[p.activeIdx] != s {
		p.mu.Unlock()
		return
	}
	if ev.PropName == "paused-for-cache" {
		p.handleBufferingLocked(caching)
	}
	shouldRedraw := ev.PropName == "pause" || (ev.PropName == "time-pos" && time.Since(p.lastUITickAt) >= 250*time.Millisecond)
	if shouldRedraw {
		p.lastUITickAt = time.Now()
	}
	shouldSyncProgress := ev.PropName == "time-pos" && pos > 0 && (time.Since(p.lastReportAt) >= 2*time.Second || math.Abs(pos-p.lastReportSec) >= 3)
	if shouldSyncProgress {
		p.lastReportAt = time.Now()
		p.lastReportSec = pos
	}
	p.mu.Unlock()

	if shouldRedraw {
		p.requestRedraw()
	}
	if shouldSyncProgress && tok != "" {
		if p.onDirectEvent != nil {
			cb := p.onDirectEvent
			paused := s.paused
			go cb("progress", tok, pos, true, paused)
		} else if p.app != nil && p.app.win != nil {
			p.app.win.Update(func() {
				p.app.consumeDramaProgress(dramaPlaybackReport{
					Token:    tok,
					Sequence: uint64(time.Now().UnixNano()),
					Second:   pos,
					Ended:    false,
				})
			})
		}
	}
	if ev.PropName == "time-pos" {
		p.maybePreloadNext(pos, dur, ahead)
	}
}

func (p *dramaMPVPlayer) cancelWatchdogLocked() {
	if p.loadWatchdog != nil {
		p.loadWatchdog.Stop()
		p.loadWatchdog = nil
	}
	if p.loadFailTimer != nil {
		p.loadFailTimer.Stop()
		p.loadFailTimer = nil
	}
}

func (p *dramaMPVPlayer) armLoadWatchdogLocked(gen uint64, tok string, resumeSec float64) {
	p.cancelWatchdogLocked()
	p.loadWatchdog = time.AfterFunc(15*time.Second, func() {
		p.mu.Lock()
		if p.closed || p.generation != gen || !p.loading || !p.directMode || p.onDirectEvent == nil {
			p.mu.Unlock()
			return
		}
		cb := p.onDirectEvent
		p.mu.Unlock()
		cb("slow_prompt", tok, resumeSec, false, false)
	})
	p.loadFailTimer = time.AfterFunc(60*time.Second, func() {
		p.mu.Lock()
		if p.closed || p.generation != gen || !p.loading || !p.directMode || p.onDirectEvent == nil {
			p.mu.Unlock()
			return
		}
		cb := p.onDirectEvent
		p.mu.Unlock()
		cb("slow_failover", tok, resumeSec, false, false)
	})
}

func (p *dramaMPVPlayer) handleBufferingLocked(buffering bool) {
	if buffering {
		if p.stallTimer != nil {
			return
		}
		p.stallTimer = time.AfterFunc(15*time.Second, func() {
			p.mu.Lock()
			if p.closed {
				p.mu.Unlock()
				return
			}
			active := p.slots[p.activeIdx]
			active.mu.Lock()
			stillCaching := active.caching
			isLocal := active.isLocal
			pos := active.position
			tok := active.token
			active.mu.Unlock()
			var cb func(string, string, float64, bool, bool)
			if stillCaching && !p.loading {
				p.stalled = true
				if p.directMode && !isLocal && p.onDirectEvent != nil && tok != "" {
					cb = p.onDirectEvent
				}
			}
			p.mu.Unlock()
			p.requestRedraw()
			if cb != nil {
				cb("slow_prompt", tok, pos, false, false)
			}
		})
		if p.stallFailTimer == nil {
			p.stallFailTimer = time.AfterFunc(60*time.Second, func() {
				p.mu.Lock()
				if p.closed {
					p.mu.Unlock()
					return
				}
				active := p.slots[p.activeIdx]
				active.mu.Lock()
				stillCaching := active.caching
				isLocal := active.isLocal
				pos := active.position
				tok := active.token
				active.mu.Unlock()
				var cb func(string, string, float64, bool, bool)
				if stillCaching && !p.loading && p.directMode && !isLocal && p.onDirectEvent != nil && tok != "" {
					cb = p.onDirectEvent
				}
				p.mu.Unlock()
				if cb != nil {
					cb("slow_failover", tok, pos, false, false)
				}
			})
		}
		return
	}
	p.cancelStallLocked()
}

func (p *dramaMPVPlayer) cancelStallLocked() {
	if p.stallTimer != nil {
		p.stallTimer.Stop()
		p.stallTimer = nil
	}
	if p.stallFailTimer != nil {
		p.stallFailTimer.Stop()
		p.stallFailTimer = nil
	}
	if p.stalled {
		p.stalled = false
		p.requestRedraw()
	}
}

func (p *dramaMPVPlayer) maybePreloadNext(pos, dur, ahead float64) {
	p.mu.Lock()
	if p.closed || p.loading || p.standbyLoading || p.standbyFailed {
		p.mu.Unlock()
		return
	}
	if !p.directMode {
		if p.drama == nil {
			p.mu.Unlock()
			return
		}
		nextEp := p.episodeIndex + 1
		if nextEp >= dramaEpisodeCount(p.drama) {
			p.mu.Unlock()
			return
		}
	} else if p.resolveNextURL == nil {
		p.mu.Unlock()
		return
	}
	nextEp := p.episodeIndex + 1
	standby := p.slots[1-p.activeIdx]
	standby.mu.Lock()
	alreadyReady := standby.ready && standby.episode == nextEp
	standby.mu.Unlock()
	if alreadyReady {
		p.mu.Unlock()
		return
	}
	if dur <= 0 || ahead < 3.0 || (dur-pos > 45.0 && pos < 2.0) {
		p.mu.Unlock()
		return
	}
	p.standbyLoading = true
	if p.standbyCancel != nil {
		p.standbyCancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	p.standbyCancel = cancel
	drama := p.drama
	curEp := p.episodeIndex
	direct := p.directMode
	resolveNext := p.resolveNextURL
	gen := p.generation
	p.mu.Unlock()

	go func() {
		defer cancel()
		var nextURL string
		var plan *vcp.TheaterStreamPlan
		targetEp := nextEp
		if direct {
			ep, u := resolveNext(curEp)
			if u == "" {
				p.mu.Lock()
				if p.generation == gen {
					p.standbyLoading = false
					p.standbyFailed = true
				}
				p.mu.Unlock()
				return
			}
			targetEp = ep
			nextURL = u
		} else {
			var err error
			plan, err = vcp.ResolveTheaterEpisodeStream(ctx, drama, nextEp)
			if err != nil {
				p.mu.Lock()
				if p.generation == gen {
					p.standbyLoading = false
					p.standbyFailed = true
				}
				p.mu.Unlock()
				log.Printf("FlashMusic MPV: standby resolve ep %d failed: %v", nextEp+1, err)
				return
			}
			nextURL = plan.URL
		}
		p.mu.Lock()
		if p.closed || p.generation != gen || p.slots[1-p.activeIdx] != standby {
			p.mu.Unlock()
			return
		}
		p.mu.Unlock()

		standby.mu.Lock()
		standby.episode = targetEp
		standby.token = fmt.Sprintf("standby-%d-%d", gen, targetEp)
		standby.url = nextURL
		standby.plan = plan
		if plan != nil {
			standby.quality = plan.DefaultQuality
		}
		standby.ready = false
		standby.mu.Unlock()

		standby.bufMu.Lock()
		standby.hasFrame = false
		standby.hasNew = false
		standby.bufMu.Unlock()

		_ = standby.client.SetPropertyInt64("demuxer-max-bytes", mpvStandbyCacheBytes)
		_ = standby.client.SetPropertyFlag("mute", true)
		_ = standby.client.SetPropertyFlag("pause", true)
		if err := standby.client.Command("loadfile", nextURL, "replace"); err != nil {
			p.mu.Lock()
			if p.generation == gen {
				p.standbyLoading = false
			}
			p.mu.Unlock()
		}
	}()
}

// PlayDirectStream loads and plays a direct stream URL (e.g. HLS m3u8 / MP4 for Cinema),
// supporting instant standby swap when the preloaded URL matches.
func (p *dramaMPVPlayer) PlayDirectStream(
	vodID string,
	streamURL string,
	epNum int,
	resumeSec float64,
	token string,
	paused bool,
	resolveNext func(curEp int) (int, string),
	onEvent func(event string, token string, pos float64, ready bool, paused bool),
) {
	if streamURL == "" {
		return
	}
	dlKey := fmt.Sprintf("cinema_%s_ep%d", vodID, epNum)
	localPath := FindLocalVideo(dlKey)
	playTarget := streamURL
	isLocal := false
	if localPath != "" {
		playTarget = localPath
		isLocal = true
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.generation++
	gen := p.generation
	p.directMode = true
	p.directVodID = vodID
	p.drama = nil
	p.episodeIndex = epNum
	p.standbyFailed = false
	p.openMenu = ""
	p.resolveNextURL = resolveNext
	p.onDirectEvent = onEvent

	standby := p.slots[1-p.activeIdx]
	standby.mu.Lock()
	canSwap := resumeSec <= 0.1 && !paused && standby.ready && standby.episode == epNum && (standby.url == streamURL || standby.url == playTarget)
	standby.mu.Unlock()

	if canSwap {
		p.swapToStandbyLocked(token)
		p.mu.Unlock()
		if onEvent != nil {
			go onEvent("ready", token, 0, true, false)
		}
		p.requestRedraw()
		return
	}

	if p.standbyCancel != nil {
		p.standbyCancel()
		p.standbyCancel = nil
	}
	if p.prefetchCancel != nil {
		p.prefetchCancel()
		p.prefetchCancel = nil
	}
	p.standbyLoading = false
	p.dropStandbyLocked()

	p.loading = true
	p.loadingMsg = "正在缓存"
	p.errorMsg = ""
	p.stallHits = nil
	p.cancelStallLocked()
	if !paused && !isLocal {
		p.armLoadWatchdogLocked(gen, token, resumeSec)
	} else {
		p.cancelWatchdogLocked()
	}

	active := p.slots[p.activeIdx]
	active.mu.Lock()
	active.episode = epNum
	active.downloadKey = dlKey
	active.token = token
	active.url = streamURL
	active.isLocal = isLocal
	active.plan = nil
	active.quality = ""
	active.ready = false
	active.position = resumeSec
	active.duration = 0
	active.mu.Unlock()

	active.bufMu.Lock()
	active.hasFrame = false
	active.hasNew = false
	active.bufMu.Unlock()

	vol, muted, spd := p.volume, p.muted, p.speed
	hlsProxy := p.hlsProxy
	p.mu.Unlock()

	p.requestRedraw()
	go func() {
		p.mu.Lock()
		stillValid := !p.closed && p.generation == gen && p.slots[p.activeIdx] == active
		p.mu.Unlock()
		if !stillValid {
			return
		}
		finalTarget := playTarget
		isLiveStream := strings.HasPrefix(vodID, "live-") || strings.HasPrefix(vodID, "live:") || strings.HasPrefix(vodID, "radio-")
		if !isLocal && !isLiveStream && hlsProxy != nil && strings.Contains(strings.ToLower(playTarget), ".m3u8") {
			pctx, pcancel := context.WithTimeout(context.Background(), 12*time.Second)
			proxied, pErr := hlsProxy.Prepare(pctx, playTarget)
			pcancel()
			if pErr == nil && proxied != "" {
				finalTarget = proxied
			} else if pErr != nil && (strings.Contains(pErr.Error(), "HTTP 404") || strings.Contains(pErr.Error(), "HTTP 410")) {
				p.mu.Lock()
				if p.generation == gen {
					p.cancelWatchdogLocked()
					p.loading = false
					p.loadingMsg = ""
					p.errorMsg = "当前线路片源已失效 (" + pErr.Error() + ")"
				}
				p.mu.Unlock()
				if onEvent != nil {
					onEvent("failed", token, resumeSec, false, true)
				}
				p.requestRedraw()
				return
			}
		}
		p.mu.Lock()
		stillValid = !p.closed && p.generation == gen && p.slots[p.activeIdx] == active
		p.mu.Unlock()
		if !stillValid {
			return
		}
		if strings.Contains(playTarget, "bilivideo.com") || strings.Contains(playTarget, "bilivideo.cn") {
			ref := "https://www.bilibili.com/"
			if isLiveStream {
				ref = "https://live.bilibili.com/"
			}
			_ = active.client.SetPropertyString("referrer", ref)
			_ = active.client.SetPropertyString("user-agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
		} else {
			_ = active.client.SetPropertyString("referrer", "")
		}
		_ = active.client.SetPropertyInt64("demuxer-max-bytes", mpvMainCacheBytes)
		_ = active.client.SetPropertyDouble("volume", vol)
		_ = active.client.SetPropertyFlag("mute", muted)
		_ = active.client.SetPropertyDouble("speed", spd)
		_ = active.client.SetPropertyFlag("pause", paused)
		if resumeSec > 0.5 {
			_ = active.client.SetPropertyString("start", fmt.Sprintf("%.3f", resumeSec))
		} else {
			_ = active.client.SetPropertyString("start", "none")
		}
		if err := active.client.Command("loadfile", finalTarget, "replace"); err != nil {
			p.mu.Lock()
			if p.generation == gen {
				p.loading = false
				p.errorMsg = "播放器打开失败，请重试"
			}
			p.mu.Unlock()
			if onEvent != nil {
				onEvent("failed", token, resumeSec, false, true)
			}
			p.requestRedraw()
		}
	}()
}

func (p *dramaMPVPlayer) PlayEpisode(drama *vcp.DramaItem, epIndex int, resumeSec float64, token string) {
	if drama == nil || epIndex < 0 {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.generation++
	gen := p.generation
	p.drama = drama
	p.episodeIndex = epIndex
	p.standbyFailed = false
	p.openMenu = ""

	standby := p.slots[1-p.activeIdx]
	standby.mu.Lock()
	canSwap := resumeSec <= 0.1 && standby.ready && standby.episode == epIndex && standby.url != ""
	standby.mu.Unlock()

	if canSwap {
		p.swapToStandbyLocked(token)
		p.mu.Unlock()
		p.requestRedraw()
		return
	}

	if p.standbyCancel != nil {
		p.standbyCancel()
		p.standbyCancel = nil
	}
	if p.prefetchCancel != nil {
		p.prefetchCancel()
		p.prefetchCancel = nil
	}
	p.standbyLoading = false
	p.dropStandbyLocked()

	p.loading = true
	p.loadingMsg = "正在缓存"
	p.errorMsg = ""
	p.stallHits = nil
	p.cancelStallLocked()
	p.cancelWatchdogLocked()

	dlKey := fmt.Sprintf("drama_%d_ep%d", drama.ID, epIndex+1)
	localPath := FindLocalVideo(dlKey)

	active := p.slots[p.activeIdx]
	active.mu.Lock()
	active.episode = epIndex
	active.downloadKey = dlKey
	active.token = token
	active.isLocal = localPath != ""
	active.ready = false
	active.position = resumeSec
	active.duration = 0
	active.mu.Unlock()

	active.bufMu.Lock()
	active.hasFrame = false
	active.hasNew = false
	active.bufMu.Unlock()
	p.mu.Unlock()

	_ = active.client.CommandAsync(0, "stop")
	p.requestRedraw()

	go func() {
		var playURL string
		var plan *vcp.TheaterStreamPlan
		if localPath != "" {
			playURL = localPath
		} else {
			var resolved *vcp.TheaterStreamPlan
			var resolveErr error
			for attempt := 0; attempt <= 2; attempt++ {
				if attempt > 0 {
					p.mu.Lock()
					if p.closed || p.generation != gen || p.slots[p.activeIdx] != active {
						p.mu.Unlock()
						return
					}
					p.loadingMsg = fmt.Sprintf("线路切换中，正在重试 (%d/2)...", attempt)
					p.mu.Unlock()
					p.requestRedraw()
					time.Sleep(time.Duration(attempt) * 700 * time.Millisecond)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
				resolved, resolveErr = vcp.ResolveTheaterEpisodeStream(ctx, drama, epIndex)
				cancel()
				if resolveErr == nil && resolved != nil && resolved.URL != "" {
					break
				}
				if errors.Is(resolveErr, vcp.ErrDramaUnavailable) {
					break
				}
			}
			if resolveErr != nil || resolved == nil || resolved.URL == "" {
				p.mu.Lock()
				if !p.closed && p.generation == gen && p.slots[p.activeIdx] == active {
					p.loading = false
					if errors.Is(resolveErr, vcp.ErrDramaUnavailable) {
						p.errorMsg = "该集暂无可用片源，请换一集或稍后再试"
					} else {
						p.errorMsg = "无法获取播放地址，请重试或换一集"
					}
					p.mu.Unlock()
					p.requestRedraw()
					return
				}
				p.mu.Unlock()
				return
			}
			plan = resolved
			playURL = resolved.URL
		}

		p.mu.Lock()
		if p.closed || p.generation != gen || p.slots[p.activeIdx] != active {
			p.mu.Unlock()
			return
		}
		vol, muted, spd := p.volume, p.muted, p.speed
		p.mu.Unlock()

		active.mu.Lock()
		active.url = playURL
		active.plan = plan
		if plan != nil {
			active.quality = plan.DefaultQuality
		} else {
			active.quality = "本地"
		}
		active.mu.Unlock()

		_ = active.client.SetPropertyInt64("demuxer-max-bytes", mpvMainCacheBytes)
		_ = active.client.SetPropertyDouble("volume", vol)
		_ = active.client.SetPropertyFlag("mute", muted)
		_ = active.client.SetPropertyDouble("speed", spd)
		_ = active.client.SetPropertyFlag("pause", false)
		if resumeSec > 0.5 {
			_ = active.client.SetPropertyString("start", fmt.Sprintf("%.3f", resumeSec))
		} else {
			_ = active.client.SetPropertyString("start", "none")
		}
		if err := active.client.Command("loadfile", playURL, "replace"); err != nil {
			p.mu.Lock()
			if p.generation == gen {
				p.loading = false
				p.errorMsg = "播放器打开失败，请重试"
			}
			p.mu.Unlock()
			p.requestRedraw()
		}
	}()
}

func (p *dramaMPVPlayer) swapToStandbyLocked(newToken string) {
	prev := p.slots[p.activeIdx]
	nextIdx := 1 - p.activeIdx
	next := p.slots[nextIdx]
	p.activeIdx = nextIdx

	next.mu.Lock()
	next.token = newToken
	next.ready = false
	next.mu.Unlock()

	p.loading = false
	p.loadingMsg = ""
	p.errorMsg = ""
	p.standbyLoading = false
	p.cancelStallLocked()

	vol, muted, spd := p.volume, p.muted, p.speed
	go func() {
		_ = next.client.SetPropertyInt64("demuxer-max-bytes", mpvMainCacheBytes)
		_ = next.client.SetPropertyDouble("volume", vol)
		_ = next.client.SetPropertyFlag("mute", muted)
		_ = next.client.SetPropertyDouble("speed", spd)
		_ = next.client.SetPropertyFlag("pause", false)

		prev.mu.Lock()
		prev.episode = -1
		prev.token = ""
		prev.url = ""
		prev.plan = nil
		prev.ready = false
		prev.position = 0
		prev.duration = 0
		prev.mu.Unlock()

		prev.bufMu.Lock()
		prev.hasFrame = false
		prev.hasNew = false
		prev.bufMu.Unlock()
		_ = prev.client.Command("stop")
	}()
}

func (p *dramaMPVPlayer) dropStandbyLocked() {
	standby := p.slots[1-p.activeIdx]
	if standby == nil {
		return
	}
	standby.mu.Lock()
	had := standby.episode >= 0 || standby.url != ""
	standby.episode = -1
	standby.token = ""
	standby.url = ""
	standby.plan = nil
	standby.ready = false
	standby.mu.Unlock()
	standby.bufMu.Lock()
	standby.hasFrame = false
	standby.hasNew = false
	standby.bufMu.Unlock()
	if had {
		_ = standby.client.CommandAsync(0, "stop")
	}
}

func (p *dramaMPVPlayer) Stop() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.generation++
	if p.standbyCancel != nil {
		p.standbyCancel()
		p.standbyCancel = nil
	}
	if p.prefetchCancel != nil {
		p.prefetchCancel()
		p.prefetchCancel = nil
	}
	p.standbyLoading = false
	p.loading = false
	p.errorMsg = ""
	p.stallHits = nil
	p.cancelWatchdogLocked()
	p.cancelStallLocked()
	p.dropStandbyLocked()
	active := p.slots[p.activeIdx]
	if active != nil {
		active.mu.Lock()
		active.episode = -1
		active.token = ""
		active.url = ""
		active.plan = nil
		active.ready = false
		active.mu.Unlock()
		active.bufMu.Lock()
		active.hasFrame = false
		active.hasNew = false
		active.bufMu.Unlock()
		_ = active.client.CommandAsync(0, "stop")
	}
	p.mu.Unlock()
}

// syncFrame uploads the latest pre-rendered RGBA frame of the active slot to its GPU Bitmap on the main thread.
func (p *dramaMPVPlayer) syncFrame() (*ui.Bitmap, bool) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, false
	}
	active := p.slots[p.activeIdx]
	p.mu.Unlock()
	if active == nil {
		return nil, false
	}

	active.bufMu.Lock()
	if active.hasNew && active.frontRGBA != nil {
		active.hasNew = false
		if active.bitmap == nil {
			active.bitmap = ui.NewBitmap(active.frontRGBA)
		} else {
			active.bitmap.Update(active.frontRGBA)
		}
	}
	bmp := active.bitmap
	has := active.hasFrame
	active.bufMu.Unlock()
	return bmp, has
}

func fitRenderBounds(vw, vh, maxDim int) (int, int) {
	if vw <= 0 || vh <= 0 {
		return 720, 1280
	}
	if vw <= maxDim && vh <= maxDim {
		return vw, vh
	}
	if vw >= vh {
		return maxDim, max(2, vh*maxDim/vw)
	}
	return max(2, vw*maxDim/vh), maxDim
}

func (p *dramaMPVPlayer) TogglePause() {
	p.mu.Lock()
	active := p.slots[p.activeIdx]
	p.mu.Unlock()
	if active == nil {
		return
	}
	active.mu.Lock()
	paused := active.paused
	active.mu.Unlock()
	_ = active.client.SetPropertyFlag("pause", !paused)
	p.requestRedraw()
}

func (p *dramaMPVPlayer) SeekAbsolute(sec float64) {
	p.mu.Lock()
	active := p.slots[p.activeIdx]
	p.mu.Unlock()
	if active == nil {
		return
	}
	active.mu.Lock()
	dur := active.duration
	active.mu.Unlock()
	if dur > 0 {
		sec = max(0, min(dur, sec))
	} else {
		sec = max(0, sec)
	}
	_ = active.client.CommandAsync(0, "seek", fmt.Sprintf("%.3f", sec), "absolute")
}

func (p *dramaMPVPlayer) SeekRelative(delta float64) {
	p.mu.Lock()
	active := p.slots[p.activeIdx]
	p.mu.Unlock()
	if active == nil {
		return
	}
	_ = active.client.CommandAsync(0, "seek", fmt.Sprintf("%.3f", delta), "relative")
}

func (p *dramaMPVPlayer) SetSpeed(rate float64) {
	p.mu.Lock()
	p.speed = rate
	active := p.slots[p.activeIdx]
	p.openMenu = ""
	p.mu.Unlock()
	if active != nil {
		_ = active.client.SetPropertyDouble("speed", rate)
	}
	p.requestRedraw()
}

func (p *dramaMPVPlayer) ToggleMute() {
	p.mu.Lock()
	p.muted = !p.muted
	muted := p.muted
	active := p.slots[p.activeIdx]
	p.mu.Unlock()
	if active != nil {
		_ = active.client.SetPropertyFlag("mute", muted)
	}
	p.requestRedraw()
}

func (p *dramaMPVPlayer) ToggleCoverFill() {
	p.mu.Lock()
	p.coverFill = !p.coverFill
	p.mu.Unlock()
	p.requestRedraw()
}

func (p *dramaMPVPlayer) SetQuality(q string) {
	p.mu.Lock()
	active := p.slots[p.activeIdx]
	if active == nil {
		p.mu.Unlock()
		return
	}
	active.mu.Lock()
	plan := active.plan
	pos := active.position
	url := ""
	if plan != nil {
		url = plan.Streams[q]
	}
	if url != "" {
		active.quality = q
		active.url = url
	}
	active.mu.Unlock()
	p.openMenu = ""
	p.mu.Unlock()

	if url != "" {
		_ = active.client.SetPropertyString("start", fmt.Sprintf("%.3f", pos))
		_ = active.client.Command("loadfile", url, "replace")
	}
	p.requestRedraw()
}

func (p *dramaMPVPlayer) SetSleepMode(minutes int, endOfEpisode bool) {
	p.mu.Lock()
	if p.sleepTimer != nil {
		p.sleepTimer.Stop()
		p.sleepTimer = nil
	}
	p.sleepEndEp = endOfEpisode
	p.openMenu = ""
	if endOfEpisode {
		p.sleepLabel = "播完本集"
	} else if minutes > 0 {
		p.sleepLabel = fmt.Sprintf("%d分", minutes)
		p.sleepTimer = time.AfterFunc(time.Duration(minutes)*time.Minute, func() {
			p.mu.Lock()
			p.sleepLabel = ""
			active := p.slots[p.activeIdx]
			p.mu.Unlock()
			if active != nil {
				_ = active.client.SetPropertyFlag("pause", true)
			}
			p.requestRedraw()
		})
	} else {
		p.sleepLabel = ""
	}
	p.mu.Unlock()
	p.requestRedraw()
}

func (p *dramaMPVPlayer) WakeControls() {
	p.mu.Lock()
	needRedraw := !p.controlsVisible
	p.controlsVisible = true
	p.lastMoveAt = time.Now()
	p.mu.Unlock()
	if needRedraw {
		p.requestRedraw()
	}
}

func (p *dramaMPVPlayer) SetControlsHover(hover bool) {
	p.mu.Lock()
	p.controlsHover = hover
	if hover {
		p.controlsVisible = true
		p.lastMoveAt = time.Now()
	}
	p.mu.Unlock()
}

type dramaMPVSnapshot struct {
	loading         bool
	loadingMsg      string
	stalled         bool
	errorMsg        string
	paused          bool
	position        float64
	duration        float64
	speed           float64
	muted           bool
	quality         string
	qualities       []string
	coverFill       bool
	sleepLabel      string
	controlsVisible bool
	openMenu        string
	downloadKey     string
	streamURL       string
	isLocal         bool
}

func (p *dramaMPVPlayer) snapshot() dramaMPVSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.controlsVisible && !p.controlsHover && p.openMenu == "" && time.Since(p.lastMoveAt) > 2500*time.Millisecond {
		active := p.slots[p.activeIdx]
		if active != nil {
			active.mu.Lock()
			isPlaying := !active.paused
			active.mu.Unlock()
			if isPlaying && !p.loading && !p.stalled {
				p.controlsVisible = false
			}
		}
	}

	snap := dramaMPVSnapshot{
		loading:         p.loading,
		loadingMsg:      p.loadingMsg,
		stalled:         p.stalled,
		errorMsg:        p.errorMsg,
		speed:           p.speed,
		muted:           p.muted,
		coverFill:       p.coverFill,
		sleepLabel:      p.sleepLabel,
		controlsVisible: p.controlsVisible,
		openMenu:        p.openMenu,
	}
	if active := p.slots[p.activeIdx]; active != nil {
		active.mu.Lock()
		snap.paused = active.paused
		snap.position = active.position
		snap.duration = active.duration
		snap.quality = active.quality
		snap.downloadKey = active.downloadKey
		snap.streamURL = active.url
		snap.isLocal = active.isLocal
		if active.plan != nil {
			for _, q := range []string{"1080P", "720P", "540P", "480P", "360P"} {
				if _, ok := active.plan.Streams[q]; ok {
					snap.qualities = append(snap.qualities, q)
				}
			}
			for q := range active.plan.Streams {
				switch q {
				case "1080P", "720P", "540P", "480P", "360P":
				default:
					snap.qualities = append(snap.qualities, q)
				}
			}
		}
		active.mu.Unlock()
	}
	return snap
}

func (p *dramaMPVPlayer) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	if p.standbyCancel != nil {
		p.standbyCancel()
	}
	if p.prefetchCancel != nil {
		p.prefetchCancel()
		p.prefetchCancel = nil
	}
	if p.stallTimer != nil {
		p.stallTimer.Stop()
	}
	if p.stallFailTimer != nil {
		p.stallFailTimer.Stop()
	}
	p.cancelWatchdogLocked()
	if p.sleepTimer != nil {
		p.sleepTimer.Stop()
	}
	if p.hlsProxy != nil {
		p.hlsProxy.Close()
		p.hlsProxy = nil
	}
	slots := p.slots
	p.slots = [2]*mpvSlot{}
	p.mu.Unlock()

	for _, s := range slots {
		if s == nil {
			continue
		}
		s.closed.Store(true)
		close(s.frameWake)
		if s.rc != nil {
			s.rc.Close()
		}
		if s.client != nil {
			s.client.Close()
		}
	}
}

// PrefetchDirectStreams warms up the playlist and first 2 segments of N+1..N+10 episodes
// in the background after the current episode starts playing smoothly.
func (p *dramaMPVPlayer) PrefetchDirectStreams(urls []string) {
	p.mu.Lock()
	if p.closed || p.hlsProxy == nil {
		p.mu.Unlock()
		return
	}
	if p.prefetchCancel != nil {
		p.prefetchCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.prefetchCancel = cancel
	proxy := p.hlsProxy
	p.mu.Unlock()

	var list []string
	for _, u := range urls {
		u = strings.TrimSpace(u)
		if u != "" && len(list) < 10 {
			list = append(list, u)
		}
	}
	if len(list) == 0 {
		return
	}
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(1500 * time.Millisecond):
		}
		for _, u := range list {
			if ctx.Err() != nil {
				return
			}
			tctx, tcancel := context.WithTimeout(ctx, 8*time.Second)
			_ = proxy.Prefetch(tctx, u)
			tcancel()
		}
	}()
}
