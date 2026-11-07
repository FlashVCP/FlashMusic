//go:build windows && fm_origin_acceptance

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"netease-music-mygo/internal/vcp"
)

type originPublicDOM struct {
	Location              string  `json:"location"`
	Duration              float64 `json:"duration"`
	CurrentTime           float64 `json:"currentTime"`
	PlaybackRate          float64 `json:"playbackRate"`
	MonotonicMilliseconds float64 `json:"monotonicMilliseconds"`
	Ended                 bool    `json:"ended"`
	Paused                bool    `json:"paused"`
}

func originPublicReadDOM(ctx context.Context, page *mygo.Page) (originPublicDOM, error) {
	var dom originPublicDOM
	// Read only a fixed allowlist. Never inspect bootstrap, key data, storage,
	// resource URLs, network bodies, console messages, or renderer objects.
	value, err := page.EvalContext(ctx, `(()=>{const v=document.querySelector('#origin-video');return v?{location:location.href,duration:Number.isFinite(v.duration)?v.duration:0,currentTime:v.currentTime,playbackRate:v.playbackRate,monotonicMilliseconds:performance.now(),ended:v.ended,paused:v.paused}:null})()`)
	if err != nil || value == nil {
		return dom, errors.New("public canary DOM probe unavailable")
	}
	raw, err := json.Marshal(value)
	if err != nil || json.Unmarshal(raw, &dom) != nil || dom.Location != vcp.OriginPlayerDocument {
		return originPublicDOM{}, errors.New("public canary DOM location pin rejected")
	}
	return dom, nil
}

func originPublicOneXDOMContinues(previous, current originPublicDOM) bool {
	for _, value := range []float64{previous.CurrentTime, current.CurrentTime, previous.MonotonicMilliseconds, current.MonotonicMilliseconds} {
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			return false
		}
	}
	seconds := (current.MonotonicMilliseconds - previous.MonotonicMilliseconds) / 1000
	return previous.PlaybackRate == 1 && current.PlaybackRate == 1 &&
		!previous.Paused && !current.Paused && !previous.Ended && !current.Ended && seconds > 0 &&
		current.CurrentTime >= previous.CurrentTime-.1 && current.CurrentTime-previous.CurrentTime <= seconds*1.5+.75
}

func originPublicOneXComplete(wall time.Duration, start, current float64, firstFrames, currentFrames uint64) bool {
	return wall >= 30*time.Second && !math.IsNaN(start) && !math.IsInf(start, 0) &&
		!math.IsNaN(current) && !math.IsInf(current, 0) && current-start >= 30 && currentFrames > firstFrames
}

type originPublicSample struct {
	Seconds                float64 `json:"seconds"`
	State                  string  `json:"state"`
	CurrentTime            float64 `json:"currentTime"`
	PresentedFrames        uint64  `json:"presentedFrames"`
	FrameCountSource       string  `json:"frameCountSource"`
	Generation             uint64  `json:"generation"`
	Loading                bool    `json:"loading"`
	HasPlayback            bool    `json:"hasPlayback"`
	HasStage               bool    `json:"hasStage"`
	Ready                  bool    `json:"ready"`
	Mounted                bool    `json:"mounted"`
	SelectedCanary         bool    `json:"selectedCanary"`
	SelectedEpisodeMatches bool    `json:"selectedEpisodeMatches"`
	SelectedDramaMatches   bool    `json:"selectedDramaMatches"`
	AutoNextDisabled       bool    `json:"autoNextDisabled"`
	Diagnostic             string  `json:"diagnostic,omitempty"`
	Notice                 string  `json:"notice,omitempty"`
}

func (s *originPublicSample) recordSelection(episode, drama, expectedEpisode, expectedDrama string, autoNext bool) {
	s.SelectedEpisodeMatches = episode == expectedEpisode
	s.SelectedDramaMatches = drama == expectedDrama
	s.AutoNextDisabled = !autoNext
	s.SelectedCanary = s.SelectedEpisodeMatches && s.SelectedDramaMatches && s.AutoNextDisabled
}

type originPublicEvidence struct {
	Protocol                          string                   `json:"protocol"`
	Accepted                          bool                     `json:"accepted"`
	Runtime                           string                   `json:"runtime"`
	StationOrigin                     string                   `json:"stationOrigin"`
	Document                          string                   `json:"document"`
	Delivery                          string                   `json:"delivery"`
	OperatorID                        string                   `json:"operatorId"`
	Drama                             string                   `json:"cloudDramaId"`
	Episode                           string                   `json:"episodeId"`
	TrustSHA256                       string                   `json:"publicTrustSha256"`
	InitialAction                     string                   `json:"initialAction"`
	ClickSucceeded                    bool                     `json:"clickSucceeded"`
	FreshDeviceProfile                bool                     `json:"freshDeviceProfile"`
	ProductionAdmission               bool                     `json:"productionAdmission"`
	DeviceTraceScope                  string                   `json:"deviceTraceScope"`
	TraceScope                        string                   `json:"traceScope"`
	PayloadGuard                      string                   `json:"payloadGuard"`
	DOM                               *originPublicDOM         `json:"dom,omitempty"`
	OneXDOMSamples                    []originPublicDOM        `json:"oneXDomSamples,omitempty"`
	OneXWallSeconds                   float64                  `json:"oneXWallSeconds"`
	OneXMediaSeconds                  float64                  `json:"oneXMediaSeconds"`
	Controls                          map[string]bool          `json:"controls"`
	Duration                          float64                  `json:"duration"`
	NaturalEnd                        bool                     `json:"naturalEnd"`
	StageCeased                       bool                     `json:"stageCeased"`
	NoLateFrames                      bool                     `json:"noLateFrames"`
	CapabilityRetired                 bool                     `json:"capabilityRetired"`
	Captures                          []string                 `json:"captures"`
	CaptureSource                     string                   `json:"captureSource"`
	Samples                           []originPublicSample     `json:"samples"`
	Reports                           []originAcceptanceReport `json:"reports"`
	Routes                            []originPublicRoute      `json:"routes"`
	PageEvents                        []originPublicPageEvent  `json:"pageEvents"`
	MountSessionRemainingMilliseconds *int64                   `json:"mountSessionRemainingMilliseconds,omitempty"`
	Blocker                           string                   `json:"blocker,omitempty"`
}

// An explicitly authorized single public HTTPS episode must show real native frames,
// >=30 seconds at 1x, native controls, natural end, and release without expanding scope.
func TestOriginPublicCanaryNative(t *testing.T) {
	if os.Getenv("FLASHMUSIC_ORIGIN_PUBLIC_CANARY") != "1" {
		t.Skip("explicit public canary authorization and manifest required")
	}
	if os.Getenv("FLASHMUSIC_ORIGIN_ACCEPTANCE") != "1" {
		t.Fatal("BLOCKED: existing native acceptance TestMain must own the temporary event loop/profile")
	}
	if os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS") != "" {
		t.Fatal("BLOCKED: browser argument overrides are forbidden")
	}
	for _, name := range []string{"FLASHMUSIC_ORIGIN_ACCEPTANCE_MANIFEST", "FLASHMUSIC_ORIGIN_ACCEPTANCE_FRONTEND", "FLASHMUSIC_ORIGIN_ACCEPTANCE_OUTPUT", "SSLKEYLOGFILE"} {
		if os.Getenv(name) != "" {
			t.Fatal("BLOCKED: fixture delivery or TLS key logging environment is forbidden")
		}
	}
	m, err := originPublicReadManifest(os.Getenv("FLASHMUSIC_ORIGIN_PUBLIC_CANARY_MANIFEST"), time.Now())
	if err != nil {
		t.Fatal("BLOCKED:", err)
	}
	if err = os.Mkdir(m.OutputDirectory, 0700); err != nil {
		t.Fatal("BLOCKED: public canary output must be a new directory")
	}
	started := time.Now()
	ctx, cancel := context.WithDeadline(context.Background(), m.Deadline)
	defer cancel()
	evidence := originPublicEvidence{
		Protocol: "public-canary/v1", Runtime: runtime.Version() + "/" + runtime.GOOS + "/" + runtime.GOARCH,
		StationOrigin: vcp.OriginStationOrigin, Document: vcp.OriginPlayerDocument,
		Delivery:   "unchanged production Page.LoadURL; fixed real HTTPS; system TLS; no CA/Dial/DNS/hosts/browser overrides",
		OperatorID: m.OperatorID, Drama: m.Drama, Episode: m.Episode, TrustSHA256: m.PublicTrustSHA256,
		InitialAction:    `ui.Tester.Click("Station 播放"); original production start/mount/controller`,
		DeviceTraceScope: "production device client owns its system-TLS transport; statuses/CF-Ray are not intercepted; fresh DPAPI custody and successful verified admission are local evidence; server receipt is separate",
		TraceScope:       "native station/media client route classes only; renderer document/static JS requests are outside this trace; cacheStatus is the actual CF-Cache-Status, never inferred from no-store or static JS",
		PayloadGuard:     "typed allowlist plus recursive output guard; no credentials, keys, proofs, envelopes, bodies, raw descriptors or remote diagnostics are exported",
		Controls:         map[string]bool{}, CaptureSource: "stationWeb.CapturePage for player evidence; appWindow.CapturePage for native shell diagnostics only (may omit composed WebView content)",
	}
	trace := &originPublicTrace{}
	pageTrace := &originPublicPageTrace{started: started}
	var documentProbes sync.WaitGroup
	var reportsMu sync.Mutex
	var reports []originAcceptanceReport
	defer func() {
		documentProbes.Wait()
		evidence.Routes = trace.snapshot()
		evidence.PageEvents = pageTrace.snapshot()
		reportsMu.Lock()
		evidence.Reports = append([]originAcceptanceReport(nil), reports...)
		reportsMu.Unlock()
		raw, writeErr := json.MarshalIndent(evidence, "", "  ")
		if writeErr == nil {
			writeErr = originPublicGuardEvidence(raw)
		}
		if writeErr == nil {
			writeErr = os.WriteFile(filepath.Join(m.OutputDirectory, "public-canary-evidence.json"), raw, 0600)
		}
		if writeErr != nil {
			t.Error("sanitized public evidence write rejected")
		}
	}()
	block := func(message string) {
		t.Helper()
		evidence.Blocker = message
		t.Fatal("BLOCKED: " + message + "; public canary not accepted")
	}
	trust, err := originPublicReadTrust(m)
	if err != nil {
		block("public trust SHA256 or production realm validation failed")
	}
	// Reuse normal native configuration and the TestMain-owned temporary profile.
	// Only clients gain read-only response metadata; trust, device custody, roots,
	// origin pins, document loading, production callbacks and TLS remain native.
	t.Setenv("FLASHMUSIC_ORIGIN_TRUST_FILE", m.PublicTrustFile)
	profile, err := mygo.App.Path(mygo.PathUserData)
	if err != nil || !filepath.IsAbs(profile) || !strings.HasPrefix(filepath.Base(profile), "flashmusic-origin-acceptance-") {
		block("temporary native profile ownership was not established")
	}
	oldAdapter, oldConfig, oldMount := stationPlaybackAdapter, stationOriginNativeConfig, stationOriginMount
	oldLoadDocument := stationOriginLoadDocument
	var pageObservers []func()
	nativeConfig, err := oldConfig()
	expectedDeviceDir := filepath.Join(profile, "FlashMusic", "origin-devices")
	if err != nil || nativeConfig.roots != nil || !strings.EqualFold(filepath.Clean(nativeConfig.deviceDir), filepath.Clean(expectedDeviceDir)) {
		block("normal production native custody configuration unavailable")
	}
	if _, statErr := os.Lstat(expectedDeviceDir); !errors.Is(statErr, os.ErrNotExist) {
		block("public canary device custody must start empty")
	}
	evidence.FreshDeviceProfile = true
	newClient := func() (*http.Client, *http.Transport) {
		transport := &http.Transport{Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true}
		return &http.Client{Transport: originPublicTransport{transport, trace}, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, transport
	}
	stationClient, stationTransport := newClient()
	mediaClient, mediaTransport := newClient()
	mediaClient.Timeout = 0 // Match normal production media configuration; native applies its bounded budget.
	defer stationTransport.CloseIdleConnections()
	defer mediaTransport.CloseIdleConnections()
	adapter, err := vcp.NewStationAdapter(vcp.StationAdapterOptions{BaseURL: vcp.OriginStationOrigin, TrustedOrigin: vcp.OriginStationOrigin, HTTPClient: stationClient})
	if err != nil {
		block("fixed public station adapter unavailable")
	}
	stationPlaybackAdapter = func() (*vcp.StationAdapter, error) { return adapter, nil }
	stationOriginNativeConfig = func() (stationOriginConfig, error) {
		config, configErr := oldConfig()
		if configErr != nil || config.roots != nil || config.deviceDir != expectedDeviceDir || config.trust.Realm != trust.Realm || config.trust.StationOrigin != trust.StationOrigin || config.trust.MediaOrigin != trust.MediaOrigin || !bytes.Equal(config.trust.Source.PublicKey, trust.Source.PublicKey) || !bytes.Equal(config.trust.Key.PublicKey, trust.Key.PublicKey) || config.trust.Source.IssuerID != trust.Source.IssuerID || config.trust.Source.SigningKeyID != trust.Source.SigningKeyID || config.trust.Key.IssuerID != trust.Key.IssuerID || config.trust.Key.SigningKeyID != trust.Key.SigningKeyID {
			return stationOriginConfig{}, errors.New("public native configuration changed")
		}
		config.mediaClient = mediaClient
		return config, nil
	}
	stationOriginLoadDocument = func(page *mygo.Page) error {
		pageObservers = append(pageObservers,
			page.OnWillNavigate(func(e *mygo.NavigateEvent) { pageTrace.record("will-navigate", e.URL, 0, "") }),
			page.OnDidNavigate(func(address string) { pageTrace.record("did-navigate", address, 0, "") }),
			page.OnDOMReady(func() {
				address := page.URL()
				pageTrace.record("dom-ready", address, 0, "")
				documentProbes.Add(1)
				go func() {
					defer documentProbes.Done()
					probeCtx, stop := context.WithTimeout(ctx, 300*time.Millisecond)
					defer stop()
					pageTrace.recordDocument(address, originPublicReadDocumentSnapshot(probeCtx, page))
				}()
			}),
			page.OnDidFinishLoad(func() { pageTrace.record("did-finish-load", page.URL(), 0, "") }),
			page.OnDidFailLoad(func(e *mygo.LoadError) {
				pageTrace.record("did-fail-load", e.URL, e.Code, originPublicLoadErrorKind(e.Description, e.Code))
			}),
			page.OnRenderProcessGone(func(reason string) { pageTrace.record("render-gone", page.URL(), 0, reason) }),
		)
		return oldLoadDocument(page)
	}
	defer func() {
		stationPlaybackAdapter, stationOriginNativeConfig, stationOriginMount = oldAdapter, oldConfig, oldMount
		stationOriginLoadDocument = oldLoadDocument
		for _, remove := range pageObservers {
			remove()
		}
	}()
	var selected vcp.StationCatalogDramaItem
	var items []vcp.StationCatalogDramaItem
	for page := 1; page <= 30 && selected.CloudDramaID == ""; page++ {
		var total int64
		items, total, err = adapter.FetchStationCatalogQuery(ctx, m.OperatorID, vcp.StationCatalogQuery{Page: page, PageSize: 20, Sort: "recent"})
		if err != nil {
			block("public HTTPS catalog request failed")
		}
		for _, item := range items {
			if item.CloudDramaID == m.Drama {
				selected = item
			}
		}
		if int64(page*20) >= total {
			break
		}
	}
	if selected.CloudDramaID == "" {
		block("fixed canary drama missing from public metadata")
	}
	episodes, err := adapter.FetchStationDramaEpisodes(ctx, m.OperatorID, m.Drama)
	if err != nil {
		block("public HTTPS episode request failed")
	}
	found := false
	for _, episode := range episodes {
		found = found || episode.EpisodeID == m.Episode
	}
	if !found {
		block("fixed canary episode missing from public metadata")
	}
	originAcceptanceBindOnce.Do(func() { mygo.BindAs("StationOriginPlayer", originAcceptanceBridge) })
	a := &app{route: route{page: pageDramas}, stationBridge: originAcceptanceBridge, dramaWidescreenMode: true}
	var diagnosticMu sync.Mutex
	diagnostic := ""
	stationOriginMount = func(mounted *app, playback *vcp.NativeOriginPlayback, generation uint64) error {
		d := playback.Descriptor()
		remaining := time.Until(d.Window.ExpiresAt).Milliseconds()
		evidence.MountSessionRemainingMilliseconds = &remaining
		if d.Environment != "production" || d.AuthorityDomainID != trust.Realm.AuthorityDomainID || d.Intent.OperatorID != m.OperatorID || d.Intent.CloudEpisodeID != m.Episode {
			return errors.New("public native admission scope rejected")
		}
		if mountErr := oldMount(mounted, playback, generation); mountErr != nil {
			return mountErr
		}
		bridge, page := mounted.stationBridge, mounted.stationWeb.Page()
		bridge.mu.Lock()
		originalReport := bridge.report
		bridge.report = func(metrics stationOriginMetrics) {
			r := originAcceptanceReport{At: time.Now().UTC(), Generation: generation, State: metrics.State, CurrentTime: metrics.CurrentTime, PresentedFrames: metrics.PresentedFrames, FrameCountSource: metrics.FrameCountSource}
			if metrics.State == "ended" {
				probeCtx, stop := context.WithTimeout(ctx, time.Second)
				video, probeErr := originAcceptanceReadVideo(probeCtx, page)
				stop()
				if probeErr == nil {
					r.Video = &video
				}
			}
			reportsMu.Lock()
			reports = append(reports, r)
			reportsMu.Unlock()
			if originalReport != nil {
				originalReport(metrics)
			}
		}
		bridge.mu.Unlock()
		return nil
	}
	mygo.RunOnMain(func() {
		a.art = newArtCache(a.post)
		a.stationCatalog = newStationCatalog()
		vm := a.stationCatalog
		authorize := vm.authorizeOrigin
		vm.authorizeOrigin = func(ctx context.Context, guest vcp.GuestSessionCredential, selector vcp.OriginSelector) (*vcp.NativeOriginPlayback, error) {
			p, admissionErr := authorize(ctx, guest, selector)
			diagnosticMu.Lock()
			diagnostic = originAcceptanceSafeDiagnostic(admissionErr)
			diagnosticMu.Unlock()
			return p, admissionErr
		}
		vm.operatorID, vm.selectedID, vm.selected = m.OperatorID, m.Drama, selected
		vm.items, vm.episodes, vm.selectedEpisodeID = items, episodes, m.Episode
		vm.episodeLoader = func(operator, drama string) ([]vcp.StationCatalogEpisodeItem, error) {
			return adapter.FetchStationDramaEpisodes(ctx, operator, drama)
		}
		a.dramaAutoNext = false
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title: "FlashMusic Public HTTPS Single-Episode Canary", Width: 1400, Height: 1000,
			TitleBarStyle:   mygo.TitleBarHidden,
			Vibrancy:        mygo.VibrancySidebar,
			BackgroundColor: "light-dark(#ffffff, #141416)",
			Content:         ui.View(func(c *ui.Context) { a.pal = paletteFor(c.Theme()); a.stationTheater(c) }),
		})
		a.win.Show()
		a.win.Focus()
	})
	defer mygo.RunOnMain(func() { a.cancelStationPlayback(); a.win.Destroy() })
	capture := func(name string, playerRequired bool) bool {
		var web *mygo.WebView
		var window *mygo.Window
		mygo.RunOnMain(func() { web, window = a.stationWeb, a.win })
		var png []byte
		var captureErr error
		if web != nil {
			png, captureErr = web.CapturePage()
		} else if !playerRequired && window != nil {
			png, captureErr = window.CapturePage()
		} else {
			return false
		}
		if captureErr != nil || !bytes.HasPrefix(png, []byte{137, 80, 78, 71, 13, 10, 26, 10}) {
			return false
		}
		if os.WriteFile(filepath.Join(m.OutputDirectory, name), png, 0600) != nil {
			return false
		}
		evidence.Captures = append(evidence.Captures, name)
		return true
	}
	captureNativeShell := func(name string) {
		var window *mygo.Window
		mygo.RunOnMain(func() { window = a.win })
		if window == nil {
			return
		}
		png, captureErr := window.CapturePage()
		if captureErr == nil && bytes.HasPrefix(png, []byte{137, 80, 78, 71, 13, 10, 26, 10}) &&
			os.WriteFile(filepath.Join(m.OutputDirectory, name), png, 0600) == nil {
			evidence.Captures = append(evidence.Captures, name)
		}
	}
	var clickErr error
	mygo.RunOnMain(func() {
		tester := stationTheaterTester(a)
		tester.Frame()
		clickErr = tester.Click("Station 播放")
		tester.Frame()
	})
	if clickErr != nil {
		capture("blocked-click.png", false)
		block("original native Station playback click failed; no direct-start fallback")
	}
	evidence.ClickSucceeded = true
	t.Log("正式 HTTPS 原剧场已通过原生 Station 播放按钮启动；等待准备及真实帧，浏览器自动播放策略保持原样")
	sample := func() originPublicSample {
		s := originPublicSample{Seconds: time.Since(started).Seconds()}
		mygo.RunOnMain(func() {
			vm, metrics := a.stationCatalog, a.stationCatalog.playbackMetrics
			s.State, s.CurrentTime, s.PresentedFrames, s.FrameCountSource = metrics.State, metrics.CurrentTime, metrics.PresentedFrames, metrics.FrameCountSource
			s.Notice = originPublicNotice(vm.notice)
			s.Generation, s.Loading, s.HasPlayback, s.HasStage, s.Ready = vm.playbackGeneration, vm.playbackLoading, vm.originPlayback != nil, a.stationWeb != nil, vm.playbackReady
			s.Mounted = s.HasStage && s.HasPlayback && a.videoWeb == nil && a.stationWeb.Page().URL() == vcp.OriginPlayerDocument
			s.recordSelection(vm.selectedEpisodeID, vm.selectedID, m.Episode, m.Drama, a.dramaAutoNext)
			diagnosticMu.Lock()
			s.Diagnostic = diagnostic
			diagnosticMu.Unlock()
		})
		return s
	}
	readDOM := func() originPublicDOM {
		var page *mygo.Page
		mygo.RunOnMain(func() {
			if a.stationWeb != nil {
				page = a.stationWeb.Page()
			}
		})
		if page == nil {
			block("real HTTPS native stage unavailable for DOM probe")
		}
		probeCtx, stop := context.WithTimeout(ctx, 2*time.Second)
		dom, probeErr := originPublicReadDOM(probeCtx, page)
		stop()
		if probeErr != nil {
			block("real DOM location or video probe failed")
		}
		return dom
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	releasing := false
	wait := func(description string, predicate func(originPublicSample) bool) originPublicSample {
		t.Helper()
		for {
			select {
			case <-ctx.Done():
				capture("blocked-deadline.png", false)
				block("deadline waiting for " + description)
			case <-ticker.C:
				s := sample()
				recorded := len(evidence.Samples) == 0 || s.Seconds-evidence.Samples[len(evidence.Samples)-1].Seconds >= 1
				if recorded {
					evidence.Samples = append(evidence.Samples, s)
				}
				if !s.SelectedCanary {
					if !recorded {
						evidence.Samples = append(evidence.Samples, s)
					}
					block("single-episode selection or disabled auto-next scope changed")
				}
				if !releasing && (s.State == "error" || (!s.Loading && !s.HasPlayback)) {
					if !recorded {
						evidence.Samples = append(evidence.Samples, s)
					}
					capture("blocked-native-stage.png", false)
					block("native authorization, document, or playback failed; see sanitized route/status and diagnostic")
				}
				done := predicate(s)
				if done && !recorded {
					evidence.Samples = append(evidence.Samples, s)
				}
				if done {
					return s
				}
			}
		}
	}
	first := wait("actual requestVideoFrameCallback frames", func(s originPublicSample) bool {
		return s.Ready && s.Mounted && s.State == "playing" && s.PresentedFrames > 5 && s.FrameCountSource == "requestVideoFrameCallback"
	})
	dom := readDOM()
	if dom.Duration < 47 || dom.Duration > 50 || dom.PlaybackRate != 1 || dom.Paused {
		block("canary duration or initial actual 1x playback differs")
	}
	evidence.DOM, evidence.Duration, evidence.ProductionAdmission = &dom, dom.Duration, true
	if !capture("public-native-presented-frame.png", true) {
		block("native CapturePage frame PNG unavailable")
	}
	captureNativeShell("public-native-window-presented-frame.png")
	// Align the timed baseline after native capture: capture may take longer
	// than one telemetry interval and must not look like a forward seek.
	dom = readDOM()
	oneXStart, oneXMediaStart := time.Now(), dom.CurrentTime
	lastDOM, lastProbe := dom, oneXStart
	evidence.OneXDOMSamples = append(evidence.OneXDOMSamples, dom)
	wait("30 seconds of true 1x progression before controls", func(s originPublicSample) bool {
		if s.Generation != first.Generation || s.State != "playing" || s.FrameCountSource != "requestVideoFrameCallback" {
			block("1x phase generation or frame provenance changed")
		}
		if time.Since(lastProbe) < time.Second {
			return false
		}
		current := readDOM()
		if !originPublicOneXDOMContinues(lastDOM, current) {
			block("1x renderer DOM rate, playing state, or continuous progression changed before controls")
		}
		lastDOM, lastProbe = current, time.Now()
		evidence.OneXDOMSamples = append(evidence.OneXDOMSamples, current)
		return originPublicOneXComplete(time.Since(oneXStart), oneXMediaStart, current.CurrentTime, first.PresentedFrames, s.PresentedFrames)
	})
	evidence.OneXWallSeconds, evidence.OneXMediaSeconds = time.Since(oneXStart).Seconds(), lastDOM.CurrentTime-oneXMediaStart
	evidence.Controls["initial-30s-1x"] = true
	mygo.RunOnMain(func() { a.stationMediaCommand("pause", 0) })
	paused := wait("production pause", func(s originPublicSample) bool { return s.Mounted && s.State == "paused" })
	select {
	case <-ctx.Done():
		block("deadline during pause observation")
	case <-time.After(750 * time.Millisecond):
	}
	afterPause := sample()
	if afterPause.State != "paused" || math.Abs(afterPause.CurrentTime-paused.CurrentTime) > .15 || afterPause.PresentedFrames > paused.PresentedFrames+1 {
		block("pause did not hold media time and frames")
	}
	evidence.Controls["pause"] = true
	mygo.RunOnMain(func() { a.stationMediaCommand("play", 0) })
	resumed := wait("production resume", func(s originPublicSample) bool {
		return s.State == "playing" && s.CurrentTime > paused.CurrentTime+.5 && s.PresentedFrames > paused.PresentedFrames
	})
	evidence.Controls["resume"] = true
	seekTarget := math.Max(1, resumed.CurrentTime-3)
	mygo.RunOnMain(func() { a.stationMediaCommand("seek", seekTarget) })
	seeked := wait("production backward seek", func(s originPublicSample) bool {
		return s.State == "playing" && s.CurrentTime >= seekTarget-.25 && s.CurrentTime < seekTarget+1.5 && s.PresentedFrames > resumed.PresentedFrames
	})
	evidence.Controls["seek"] = true
	mygo.RunOnMain(func() { a.stationMediaCommand("rate", 2) })
	rateStart := time.Now()
	rateSample := wait("production 2x progression", func(s originPublicSample) bool {
		elapsed := time.Since(rateStart).Seconds()
		return elapsed >= 3 && s.State == "playing" && s.CurrentTime-seeked.CurrentTime >= elapsed*1.5 && s.PresentedFrames > seeked.PresentedFrames
	})
	if current := readDOM(); current.PlaybackRate != 2 || rateSample.FrameCountSource != "requestVideoFrameCallback" {
		block("actual 2x rate or frame provenance missing")
	}
	evidence.Controls["rate2x"] = true
	mygo.RunOnMain(func() { a.stationMediaCommand("rate", 1) })
	if !capture("public-native-after-controls.png", true) {
		block("post-control native frame capture unavailable")
	}
	wait("natural single-episode end without another end seek", func(s originPublicSample) bool {
		reportsMu.Lock()
		defer reportsMu.Unlock()
		for _, r := range reports {
			if originAcceptanceNaturalEnd(r, first.Generation, dom.Duration, rateSample.PresentedFrames) {
				return s.Generation == first.Generation && s.Mounted
			}
		}
		return false
	})
	terminal := readDOM()
	if !terminal.Ended || terminal.CurrentTime < dom.Duration-.25 {
		block("natural terminal DOM evidence missing")
	}
	evidence.NaturalEnd = true
	if !capture("public-native-natural-end.png", true) {
		block("terminal native capture unavailable")
	}
	var playback *vcp.NativeOriginPlayback
	mygo.RunOnMain(func() { playback = a.stationCatalog.originPlayback })
	releasing = true
	mygo.RunOnMain(a.cancelStationPlayback)
	wait("actual release and native stage teardown", func(s originPublicSample) bool {
		if s.HasPlayback || s.HasStage || s.Ready || s.Loading {
			return false
		}
		for _, event := range trace.snapshot() {
			if event.Route == "release" && event.Status >= 200 && event.Status < 300 {
				return true
			}
		}
		return false
	})
	evidence.Controls["release"], evidence.StageCeased = true, true
	ceasedAt := time.Now()
	reportsMu.Lock()
	lastPresented := uint64(0)
	for _, r := range reports {
		if r.Generation == first.Generation && r.PresentedFrames > lastPresented {
			lastPresented = r.PresentedFrames
		}
	}
	reportsMu.Unlock()
	select {
	case <-ctx.Done():
		block("deadline during post-release quiet observation")
	case <-time.After(2 * time.Second):
	}
	quiet := sample()
	evidence.Samples = append(evidence.Samples, quiet)
	if quiet.HasPlayback || quiet.HasStage || quiet.Ready || !quiet.SelectedCanary {
		block("stage or another episode returned after release")
	}
	reportsMu.Lock()
	late := false
	for _, r := range reports {
		if r.Generation == first.Generation && r.At.After(ceasedAt) && (r.State == "playing" || r.PresentedFrames > lastPresented) {
			late = true
		}
	}
	reportsMu.Unlock()
	if late {
		block("late playing report or frame after release")
	}
	evidence.NoLateFrames = true
	if playback == nil || playback.CheckCurrent(ctx) == nil {
		block("released native capability still admitted")
	}
	evidence.CapabilityRetired = true
	if !capture("public-native-released-stage.png", false) {
		block("released-stage diagnostic screenshot unavailable")
	}
	for _, required := range []string{"catalog", "episodes", "guest-create", "guest-current", "prepare", "origin-intent", "origin-challenge", "origin-birth", "origin-current", "media-playlist", "media-key", "media-init", "media-segment", "release"} {
		ok := false
		for _, event := range trace.snapshot() {
			ok = ok || event.Route == required && event.Status >= 200 && event.Status < 300
		}
		if !ok {
			block("missing actual successful public HTTP route class " + required)
		}
	}
	evidence.Accepted = true
	t.Log("public-canary/v1：真实 HTTPS DOM、原生帧、30秒1x、暂停恢复/seek/2x、自然结束与release/2秒无迟到帧通过；范围仅指定单集，设备HTTP服务端回执另核")
}
