package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"netease-music-mygo/internal/vcp"
	"vcp/pkg/edgemedia"
)

var errStationBridge = errors.New("station origin caller rejected")

type stationOriginContext struct {
	Generation   string `json:"generation"`
	SessionID    string `json:"sessionId"`
	AssetVersion string `json:"assetVersion"`
	Profile      string `json:"profile"`
}
type stationOriginGate struct {
	page     *mygo.Page
	url      string
	selector stationOriginContext
	active   bool
}

func (g stationOriginGate) check(page *mygo.Page, committed string, input stationOriginContext) error {
	if !g.active || page == nil || page != g.page || g.url != vcp.OriginPlayerDocument || committed != vcp.OriginPlayerDocument || input != g.selector {
		return errStationBridge
	}
	return nil
}

type stationOriginBootstrap struct {
	Generation   string         `json:"generation"`
	SessionID    string         `json:"sessionId"`
	AssetVersion string         `json:"assetVersion"`
	Profile      string         `json:"profile"`
	ExpiresAt    string         `json:"expiresAt"`
	Identity     map[string]any `json:"identity"`
	MapRaw       string         `json:"mapRaw"`
	MapDigest    string         `json:"mapDigest"`
}
type stationOriginResource struct {
	Generation   string `json:"generation"`
	SessionID    string `json:"sessionId"`
	AssetVersion string `json:"assetVersion"`
	Profile      string `json:"profile"`
	Kind         string `json:"kind"`
	Suffix       string `json:"suffix"`
}

func (i stationOriginResource) selector() stationOriginContext {
	return stationOriginContext{i.Generation, i.SessionID, i.AssetVersion, i.Profile}
}

type stationOriginBlock struct {
	Generation   string `json:"generation"`
	SessionID    string `json:"sessionId"`
	AssetVersion string `json:"assetVersion"`
	Profile      string `json:"profile"`
	Kind         string `json:"kind"`
	Index        int    `json:"index"`
	BlockIndex   int    `json:"blockIndex"`
}

func (i stationOriginBlock) selector() stationOriginContext {
	return stationOriginContext{i.Generation, i.SessionID, i.AssetVersion, i.Profile}
}

type stationOriginKey struct {
	Generation   string `json:"generation"`
	SessionID    string `json:"sessionId"`
	AssetVersion string `json:"assetVersion"`
	Profile      string `json:"profile"`
	ContentKeyID string `json:"contentKeyId"`
	Envelope     string `json:"envelope"`
}

func (i stationOriginKey) selector() stationOriginContext {
	return stationOriginContext{i.Generation, i.SessionID, i.AssetVersion, i.Profile}
}

type stationOriginBytes struct {
	Data        string `json:"data"`
	ContentType string `json:"contentType"`
	SHA256      string `json:"sha256"`
}
type stationOriginOpenedKey struct {
	Data string `json:"data"`
}
type stationOriginMetrics struct {
	Generation       string  `json:"generation"`
	SessionID        string  `json:"sessionId"`
	AssetVersion     string  `json:"assetVersion"`
	Profile          string  `json:"profile"`
	State            string  `json:"state"`
	CurrentTime      float64 `json:"currentTime"`
	PresentedFrames  uint64  `json:"presentedFrames"`
	FrameCountSource string  `json:"frameCountSource"`
}

func (i stationOriginMetrics) selector() stationOriginContext {
	return stationOriginContext{i.Generation, i.SessionID, i.AssetVersion, i.Profile}
}

type stationOriginBridge struct {
	mu        sync.Mutex
	gate      stationOriginGate
	playback  *vcp.NativeOriginPlayback
	report    func(stationOriginMetrics)
	onRelease func()
}

func (b *stationOriginBridge) admit(ctx context.Context, input stationOriginContext) (*vcp.NativeOriginPlayback, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, errStationBridge
	}
	page := mygo.CallerPage(ctx)
	if page == nil {
		return nil, errStationBridge
	}
	committed := page.URL()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.gate.check(page, committed, input) != nil || b.playback == nil {
		return nil, errStationBridge
	}
	return b.playback, nil
}
func (b *stationOriginBridge) Bootstrap(ctx context.Context) (stationOriginBootstrap, error) {
	b.mu.Lock()
	selector := b.gate.selector
	b.mu.Unlock()
	p, err := b.admit(ctx, selector)
	if err != nil {
		return stationOriginBootstrap{}, err
	}
	if err = p.CheckCurrent(ctx); err != nil {
		return stationOriginBootstrap{}, err
	}
	d := p.Descriptor()
	m, err := edgemedia.DecodeSegmentTransportMap([]byte(d.MapRaw))
	if err != nil {
		return stationOriginBootstrap{}, errStationBridge
	}
	raw, _ := json.Marshal(m)
	identity := map[string]any{}
	if json.Unmarshal(raw, &identity) != nil {
		return stationOriginBootstrap{}, errStationBridge
	}
	delete(identity, "parents")
	if _, err = b.admit(ctx, selector); err != nil {
		return stationOriginBootstrap{}, err
	}
	return stationOriginBootstrap{selector.Generation, d.SessionID, d.AssetVersion, d.Profile, d.Window.ExpiresAt.UTC().Format(time.RFC3339Nano), identity, d.MapRaw, d.MapDigest}, nil
}
func bridgeBytes(data vcp.OriginPlaybackBytes) stationOriginBytes {
	defer clear(data.Bytes)
	return stationOriginBytes{base64.StdEncoding.EncodeToString(data.Bytes), data.ContentType, data.SHA256}
}
func (b *stationOriginBridge) LoadResource(ctx context.Context, input stationOriginResource) (stationOriginBytes, error) {
	p, err := b.admit(ctx, input.selector())
	if err != nil {
		return stationOriginBytes{}, err
	}
	data, err := p.LoadResource(ctx, input.Kind, input.Suffix)
	if err != nil {
		return stationOriginBytes{}, err
	}
	if _, err = b.admit(ctx, input.selector()); err != nil {
		clear(data.Bytes)
		return stationOriginBytes{}, err
	}
	return bridgeBytes(data), nil
}
func (b *stationOriginBridge) ReadBlock(ctx context.Context, input stationOriginBlock) (stationOriginBytes, error) {
	p, err := b.admit(ctx, input.selector())
	if err != nil {
		return stationOriginBytes{}, err
	}
	data, err := p.ReadBlock(ctx, input.Kind, input.Index, input.BlockIndex)
	if err != nil {
		return stationOriginBytes{}, err
	}
	if _, err = b.admit(ctx, input.selector()); err != nil {
		clear(data.Bytes)
		return stationOriginBytes{}, err
	}
	return bridgeBytes(data), nil
}
func (b *stationOriginBridge) CheckCurrent(ctx context.Context, input stationOriginContext) error {
	p, err := b.admit(ctx, input)
	if err != nil {
		return err
	}
	if err = p.CheckCurrent(ctx); err != nil {
		return err
	}
	_, err = b.admit(ctx, input)
	return err
}
func (b *stationOriginBridge) OpenKey(ctx context.Context, input stationOriginKey) (stationOriginOpenedKey, error) {
	var result stationOriginOpenedKey
	p, err := b.admit(ctx, input.selector())
	if err != nil {
		return result, err
	}
	if len(input.Envelope) > 4*((256*1024+2)/3) {
		return result, errStationBridge
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(input.Envelope)
	defer clear(raw)
	if err != nil || len(raw) > 256*1024 || base64.StdEncoding.EncodeToString(raw) != input.Envelope {
		return result, errStationBridge
	}
	err = p.OpenKey(ctx, input.ContentKeyID, raw, func(key []byte) error {
		if _, e := b.admit(ctx, input.selector()); e != nil {
			return e
		}
		result.Data = base64.StdEncoding.EncodeToString(key)
		return nil
	})
	if err != nil {
		return stationOriginOpenedKey{}, err
	}
	if _, err = b.admit(ctx, input.selector()); err != nil {
		return stationOriginOpenedKey{}, err
	}
	return result, nil
}
func (b *stationOriginBridge) ReportPlayback(ctx context.Context, input stationOriginMetrics) error {
	p, err := b.admit(ctx, input.selector())
	if err != nil {
		return err
	}
	if input.State != "playing" && input.State != "paused" && input.State != "ended" && input.State != "error" || math.IsNaN(input.CurrentTime) || math.IsInf(input.CurrentTime, 0) || input.CurrentTime < 0 || input.PresentedFrames > 9007199254740991 || input.FrameCountSource != "requestVideoFrameCallback" && input.FrameCountSource != "getVideoPlaybackQuality" && input.FrameCountSource != "unavailable" {
		return errStationBridge
	}
	if err = p.CheckCurrent(ctx); err != nil {
		return err
	}
	b.mu.Lock()
	if !b.gate.active || b.gate.selector != input.selector() || b.playback != p {
		b.mu.Unlock()
		return errStationBridge
	}
	report := b.report
	b.mu.Unlock()
	if report != nil {
		report(input)
	}
	return nil
}
func (b *stationOriginBridge) Release(ctx context.Context, input stationOriginContext) error {
	p, err := b.admit(ctx, input)
	if err != nil {
		return err
	}
	p.Invalidate()
	if onRelease := b.releaseCallback(p, input); onRelease != nil {
		onRelease()
	}
	releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return p.Release(releaseCtx)
}

func (b *stationOriginBridge) releaseCallback(p *vcp.NativeOriginPlayback, input stationOriginContext) func() {
	b.mu.Lock()
	defer b.mu.Unlock()
	// The caller may have been admitted before a remount. Only the still-current
	// pointer and exact selector may retire the gate or capture its callback.
	if !b.gate.active || b.playback != p || b.gate.selector != input {
		return nil
	}
	b.gate.active = false
	return b.onRelease
}

func (b *stationOriginBridge) retire() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.gate.active = false
	p := b.playback
	b.playback = nil
	b.mu.Unlock()
	if p != nil {
		p.Invalidate()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = p.Release(ctx)
		}()
	}
}

func stationOriginWebViewOptions() mygo.WebViewOptions {
	return mygo.WebViewOptions{
		Transparent:     false,
		BackgroundColor: "#000000",
		Page:            mygo.PageOptions{TrustedOrigins: []string{vcp.OriginMediaOrigin}},
	}
}

func (a *app) mountStationOrigin(p *vcp.NativeOriginPlayback, generation uint64) error {
	if a.win == nil || a.stationBridge == nil {
		return vcp.ErrOriginPlaybackUnavailable
	}
	a.stationBridge.retire()
	if a.stationWeb != nil {
		a.stationWeb.Destroy()
		a.stationWeb = nil
	}
	web, err := a.win.NewWebView(stationOriginWebViewOptions())
	if err != nil {
		return err
	}
	a.stationWeb = web
	d := p.Descriptor()
	selector := stationOriginContext{strconv.FormatUint(generation, 10), d.SessionID, d.AssetVersion, d.Profile}
	bridge := a.stationBridge
	bridge.mu.Lock()
	bridge.gate = stationOriginGate{page: web.Page(), selector: selector, active: true}
	bridge.playback = p
	bridge.report = func(metrics stationOriginMetrics) {
		a.post(func() {
			if a.stationCatalog == nil || a.stationCatalog.playbackGeneration != generation {
				return
			}
			a.stationCatalog.playbackMetrics = metrics
			a.dramaPlaying = metrics.State == "playing"
			if metrics.State == "error" {
				a.cancelStationPlayback()
				a.stationCatalog.notice = "播放校验失败，已停止本次会话。"
			}
			if metrics.State == "ended" && a.dramaAutoNext {
				old := a.stationCatalog.selectedEpisodeID
				a.stepStationEpisode(1)
				if a.stationCatalog.selectedEpisodeID != old {
					a.startStationPlayback()
				}
			}
		})
	}
	bridge.onRelease = func() {
		a.post(func() {
			if a.stationCatalog != nil && a.stationCatalog.playbackGeneration == generation {
				a.cancelStationPlayback()
			}
		})
	}
	bridge.mu.Unlock()
	web.Page().OnWillNavigate(func(e *mygo.NavigateEvent) {
		if e.URL != vcp.OriginPlayerDocument {
			e.PreventDefault()
			a.cancelStationPlayback()
		}
	})
	web.Page().OnDidNavigate(func(committed string) {
		bridge.mu.Lock()
		bridge.gate.url = committed
		bridge.mu.Unlock()
		if committed != vcp.OriginPlayerDocument {
			a.cancelStationPlayback()
		}
	})
	web.Page().OnDOMReady(func() {
		if web.Page().URL() != vcp.OriginPlayerDocument {
			return
		}
		if a.stationCatalog == nil || a.stationCatalog.playbackGeneration != generation {
			return
		}
		a.stationCatalog.playbackReady = true
		a.redraw()
	})
	web.Page().OnDidFailLoad(func(*mygo.LoadError) {
		if a.stationCatalog != nil && a.stationCatalog.playbackGeneration == generation {
			a.cancelStationPlayback()
			a.stationCatalog.notice = "固定播放器加载失败。"
		}
	})
	web.Page().OnRenderProcessGone(func(string) {
		if a.stationCatalog != nil && a.stationCatalog.playbackGeneration == generation {
			a.cancelStationPlayback()
		}
	})
	if err = stationOriginLoadDocument(web.Page()); err != nil {
		a.cancelStationPlayback()
		return err
	}
	go func() {
		timer := time.NewTimer(time.Until(d.Window.ExpiresAt))
		defer timer.Stop()
		<-timer.C
		p.Invalidate()
		a.post(func() {
			if a.stationCatalog != nil && a.stationCatalog.playbackGeneration == generation {
				a.cancelStationPlayback()
				a.stationCatalog.notice = "播放会话已到期。"
			}
		})
	}()
	return nil
}

// Only native-known commands can be sent to the fixed dedicated document.
func (a *app) stationPauseResume() {
	if a.stationCatalog != nil && a.stationCatalog.playbackReady {
		if a.stationCatalog.playbackMetrics.State == "playing" {
			a.stationMediaCommand("pause", 0)
		} else {
			a.stationMediaCommand("play", 0)
		}
	}
}
func (a *app) stationMediaCommand(command string, value float64) {
	if a.stationCatalog == nil || !a.stationCatalog.playbackReady || a.stationWeb == nil || a.stationWeb.Page().URL() != vcp.OriginPlayerDocument || math.IsNaN(value) || math.IsInf(value, 0) {
		return
	}
	var body string
	switch command {
	case "pause":
		body = "v.pause()"
	case "play":
		body = "void v.play().catch(()=>{})"
	case "seek":
		if value < 0 || value > 86400 {
			return
		}
		body = "v.currentTime=" + strconv.FormatFloat(value, 'f', 3, 64)
	case "rate":
		if value < 0.25 || value > 4 {
			return
		}
		body = "v.playbackRate=" + strconv.FormatFloat(value, 'f', 2, 64)
	default:
		return
	}
	code := "(()=>{if(location.href!==" + strconv.Quote(vcp.OriginPlayerDocument) + ")return;const v=document.querySelector('#origin-video');if(v){" + body + "}})()"
	page := a.stationWeb.Page()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, _ = page.EvalContext(ctx, code)
	}()
}

func (a *app) mountStationDirectEmbed(title string, epNum int, generation uint64) error {
	if a.win == nil {
		return vcp.ErrOriginPlaybackUnavailable
	}
	if a.stationBridge != nil {
		a.stationBridge.retire()
	}
	if a.stationWeb != nil {
		a.stationWeb.Destroy()
		a.stationWeb = nil
	}
	localBase := vcp.GetLocalStreamServer().GetBaseURL()
	opts := mygo.WebViewOptions{
		Transparent:     false,
		BackgroundColor: "#000000",
		Page:            mygo.PageOptions{TrustedOrigins: []string{localBase, vcp.OriginMediaOrigin}},
	}
	web, err := a.win.NewWebView(opts)
	if err != nil {
		return err
	}
	a.stationWeb = web

	web.Page().OnPageTitleUpdated(func(e *mygo.TitleEvent) {
		newTitle := e.Title
		if strings.HasPrefix(newTitle, "mygo:play-next-episode:") || strings.HasPrefix(newTitle, "mygo:drama-next:") {
			e.PreventDefault()
			a.post(func() {
				if a.stationCatalog != nil && a.stationCatalog.playbackGeneration == generation {
					a.stepStationEpisode(1)
					a.startStationPlayback()
				}
			})
		} else if strings.HasPrefix(newTitle, "mygo:play-prev-episode:") || strings.HasPrefix(newTitle, "mygo:drama-prev:") {
			e.PreventDefault()
			a.post(func() {
				if a.stationCatalog != nil && a.stationCatalog.playbackGeneration == generation {
					a.stepStationEpisode(-1)
					a.startStationPlayback()
				}
			})
		} else if strings.HasPrefix(newTitle, "mygo:toggle-fullscreen:") {
			e.PreventDefault()
			a.post(func() {
				if a.win != nil {
					if a.win.IsFullScreen() {
						a.win.SetFullScreen(false)
					} else {
						a.win.SetFullScreen(true)
					}
					a.redraw()
				}
			})
		} else if strings.HasPrefix(newTitle, "mygo:exit-fullscreen:") {
			e.PreventDefault()
			a.post(func() {
				if a.win != nil && a.win.IsFullScreen() {
					a.win.SetFullScreen(false)
					a.redraw()
				}
			})
		}
	})

	web.Page().OnDOMReady(func() {
		a.post(func() {
			if a.stationCatalog == nil || a.stationCatalog.playbackGeneration != generation {
				return
			}
			a.stationCatalog.playbackReady = true
			a.stationCatalog.playbackLoading = false
			a.stationCatalog.playbackMetrics.State = "playing"
			a.dramaPlaying = true
			a.stationCatalog.notice = ""
			a.redraw()
		})
	})

	web.Page().OnDidFailLoad(func(*mygo.LoadError) {
		a.post(func() {
			if a.stationCatalog != nil && a.stationCatalog.playbackGeneration == generation {
				a.cancelStationPlayback()
				a.stationCatalog.notice = "播放器加载失败，请检查网络。"
				a.redraw()
			}
		})
	})

	dramaID := ""
	if a.stationCatalog != nil {
		dramaID = strings.TrimSpace(a.stationCatalog.selectedID)
	}
	if dramaID == "" && a.activeDramaID > 0 {
		dramaID = strconv.FormatInt(a.activeDramaID, 10)
	}
	embedURL := fmt.Sprintf("%s/player/theater?drama_id=%s&ep=%d&title=%s&series_title=%s&autoplay=1",
		localBase,
		url.QueryEscape(dramaID),
		epNum,
		url.QueryEscape(fmt.Sprintf("%s - 第 %d 集", title, epNum)),
		url.QueryEscape(strings.TrimSpace(title)),
	)
	return web.Page().LoadURL(embedURL)
}
