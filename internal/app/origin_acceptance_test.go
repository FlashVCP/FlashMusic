//go:build windows && fm_origin_acceptance

package app

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"netease-music-mygo/internal/vcp"
)

type originAcceptanceSample struct {
	Seconds            float64                      `json:"seconds"`
	State              string                       `json:"state"`
	CurrentTime        float64                      `json:"currentTime"`
	PresentedFrames    uint64                       `json:"presentedFrames"`
	FrameCountSource   string                       `json:"frameCountSource"`
	Notice             string                       `json:"notice,omitempty"`
	PlaybackLoading    bool                         `json:"playbackLoading"`
	PlaybackGeneration uint64                       `json:"playbackGeneration"`
	HasOriginPlayback  bool                         `json:"hasOriginPlayback"`
	StationWeb         bool                         `json:"stationWeb"`
	Ready              bool                         `json:"documentReady"`
	Mounted            bool                         `json:"nativeStageMounted"`
	NativeDiagnostic   string                       `json:"nativeDiagnostic,omitempty"`
	SelectedNext       bool                         `json:"selectedNext"`
	Episodes           originAcceptanceEpisodeState `json:"episodes"`
}

type originAcceptanceEpisodeState struct {
	Count           int  `json:"count"`
	HasFirst        bool `json:"hasFirst"`
	HasNext         bool `json:"hasNext"`
	NextIsSuccessor bool `json:"nextIsSuccessor"`
	SelectedFirst   bool `json:"selectedFirst"`
	SelectedNext    bool `json:"selectedNext"`
}

func originAcceptanceEpisodes(episodes []vcp.StationCatalogEpisodeItem, selected, first, next string) originAcceptanceEpisodeState {
	state := originAcceptanceEpisodeState{Count: len(episodes), SelectedFirst: selected == first, SelectedNext: selected == next}
	for i, episode := range episodes {
		state.HasFirst = state.HasFirst || episode.EpisodeID == first
		state.HasNext = state.HasNext || episode.EpisodeID == next
		if episode.EpisodeID == first && i+1 < len(episodes) && episodes[i+1].EpisodeID == next {
			state.NextIsSuccessor = true
		}
	}
	return state
}

type originAcceptanceEpisodeEvent struct {
	Event       string                       `json:"event"`
	Generation  uint64                       `json:"generation"`
	Episodes    originAcceptanceEpisodeState `json:"episodes"`
	Loading     bool                         `json:"loading"`
	HasPlayback bool                         `json:"hasPlayback"`
}

// Actual episode order, not total metadata, determines the native next action.
func TestOriginAcceptanceEpisodeState(t *testing.T) {
	episodes := []vcp.StationCatalogEpisodeItem{{EpisodeID: "one"}, {EpisodeID: "two"}}
	first := originAcceptanceEpisodes(episodes, "one", "one", "two")
	if first.Count != 2 || !first.HasFirst || !first.HasNext || !first.NextIsSuccessor || !first.SelectedFirst || first.SelectedNext {
		t.Fatal("first selection/successor not observed")
	}
	second := originAcceptanceEpisodes(episodes, "two", "one", "two")
	if !second.SelectedNext || second.SelectedFirst {
		t.Fatal("second selection not observed")
	}
	if originAcceptanceEpisodes(episodes[:1], "one", "one", "two").NextIsSuccessor {
		t.Fatal("missing actual episode invented a successor")
	}
}

type originAcceptanceVideoState struct {
	Duration    float64 `json:"duration"`
	CurrentTime float64 `json:"currentTime"`
	Ended       bool    `json:"ended"`
	Paused      bool    `json:"paused"`
}

type originAcceptanceReport struct {
	At               time.Time                   `json:"at"`
	Generation       uint64                      `json:"generation"`
	State            string                      `json:"state"`
	CurrentTime      float64                     `json:"currentTime"`
	PresentedFrames  uint64                      `json:"presentedFrames"`
	FrameCountSource string                      `json:"frameCountSource"`
	Video            *originAcceptanceVideoState `json:"video,omitempty"`
}

func originAcceptanceNaturalEnd(report originAcceptanceReport, generation uint64, duration float64, framesBeforeSeek uint64) bool {
	return duration > 2 && report.Generation == generation && report.State == "ended" && report.FrameCountSource == "requestVideoFrameCallback" && report.CurrentTime >= duration-.25 && report.PresentedFrames > framesBeforeSeek+5 && report.Video != nil && report.Video.Ended && report.Video.CurrentTime >= duration-.25
}

// A synthetic terminal label or unrelated generation cannot substitute for actual ended DOM and frames.
func TestOriginAcceptanceNaturalEnd(t *testing.T) {
	report := originAcceptanceReport{Generation: 1, State: "ended", CurrentTime: 143.66, PresentedFrames: 110, FrameCountSource: "requestVideoFrameCallback", Video: &originAcceptanceVideoState{Duration: 143.66, CurrentTime: 143.66, Ended: true}}
	if !originAcceptanceNaturalEnd(report, 1, 143.66, 100) {
		t.Fatal("actual terminal snapshot rejected")
	}
	for _, mutate := range []func(*originAcceptanceReport){
		func(r *originAcceptanceReport) { r.Generation = 2 },
		func(r *originAcceptanceReport) { r.State = "playing" },
		func(r *originAcceptanceReport) { r.FrameCountSource = "getVideoPlaybackQuality" },
		func(r *originAcceptanceReport) { r.PresentedFrames = 105 },
		func(r *originAcceptanceReport) { r.CurrentTime = 100 },
		func(r *originAcceptanceReport) { r.Video = nil },
		func(r *originAcceptanceReport) { v := *r.Video; v.Ended = false; r.Video = &v },
	} {
		bad := report
		mutate(&bad)
		if originAcceptanceNaturalEnd(bad, 1, 143.66, 100) {
			t.Fatal("incomplete terminal evidence accepted")
		}
	}
}

func originAcceptanceReadVideo(ctx context.Context, page *mygo.Page) (originAcceptanceVideoState, error) {
	var state originAcceptanceVideoState
	value, err := page.EvalContext(ctx, `(()=>{const v=document.querySelector('#origin-video');return v?{duration:Number.isFinite(v.duration)?v.duration:0,currentTime:v.currentTime,ended:v.ended,paused:v.paused}:null})()`)
	if err != nil || value == nil {
		return state, errors.New("actual video state unavailable")
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return state, err
	}
	if err = json.Unmarshal(raw, &state); err != nil {
		return state, err
	}
	return state, nil
}

// Keep only locally fixed stage names and booleans, never wrapped error text.
func originAcceptanceSafeDiagnostic(err error) string {
	if err == nil {
		return ""
	}
	raw := err.Error()
	stage := regexp.MustCompile(`^origin admission (bornResolve|bornVerify): `)
	if match := stage.FindStringSubmatch(raw); match != nil {
		return "origin admission " + match[1]
	}
	comparison := regexp.MustCompile(`^(origin admission originalCompare immutableEqual=(?:true|false) sessionIdEqual=(?:true|false) windowStructEqual=(?:true|false) startsInstantEqual=(?:true|false) expiresInstantEqual=(?:true|false)): `)
	if match := comparison.FindStringSubmatch(raw); match != nil {
		return match[1]
	}
	return "native authorization failed (diagnostic withheld)"
}

// Unrecognized errors and wrapped remote details must never reach evidence.
func TestOriginAcceptanceSafeDiagnostic(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"origin admission bornResolve: remote token=secret", "origin admission bornResolve"},
		{"origin admission bornVerify: raw server error", "origin admission bornVerify"},
		{"origin admission originalCompare immutableEqual=true sessionIdEqual=true windowStructEqual=false startsInstantEqual=true expiresInstantEqual=true: secret", "origin admission originalCompare immutableEqual=true sessionIdEqual=true windowStructEqual=false startsInstantEqual=true expiresInstantEqual=true"},
		{"remote token=secret", "native authorization failed (diagnostic withheld)"},
		{"origin admission bornVerifyExtra: secret", "native authorization failed (diagnostic withheld)"},
		{"origin admission originalCompare immutableEqual=secret", "native authorization failed (diagnostic withheld)"},
	} {
		if got := originAcceptanceSafeDiagnostic(errors.New(tc.input)); got != tc.want {
			t.Fatalf("unexpected diagnostic sanitization: %q", got)
		}
	}
	if originAcceptanceSafeDiagnostic(nil) != "" {
		t.Fatal("successful authorization retained a diagnostic")
	}
}

type originAcceptanceEvidence struct {
	Protocol          string                         `json:"protocol"`
	Accepted          bool                           `json:"accepted"`
	Runtime           string                         `json:"runtime"`
	Document          string                         `json:"document"`
	Delivery          string                         `json:"delivery"`
	BundleSHA256      string                         `json:"bundleSha256"`
	TrustSHA256       string                         `json:"publicTrustSha256"`
	InitialAction     string                         `json:"initialAction"`
	GestureLimitation string                         `json:"gestureLimitation"`
	Controls          map[string]bool                `json:"controls"`
	Samples           []originAcceptanceSample       `json:"samples"`
	Routes            []originAcceptanceRoute        `json:"routes"`
	DeviceRouteCaveat string                         `json:"deviceRouteCaveat"`
	Capture           string                         `json:"capture"`
	CaptureSource     string                         `json:"captureSource,omitempty"`
	Blocker           string                         `json:"blocker,omitempty"`
	Reports           []originAcceptanceReport       `json:"reports"`
	EpisodeEvents     []originAcceptanceEpisodeEvent `json:"episodeEvents"`
	Duration          float64                        `json:"duration"`
	EndSeekTarget     float64                        `json:"endSeekTarget"`
	NaturalEnd        bool                           `json:"naturalEnd"`
	AutoNext          bool                           `json:"autoNext"`
	RevokeAck         *originAcceptanceRevokeAck     `json:"revokeAck,omitempty"`
	RevocationDenied  bool                           `json:"revocationDenied"`
	CapabilityDenied  bool                           `json:"capabilityDenied"`
	StageCeased       bool                           `json:"stageCeased"`
	NoLateFrames      bool                           `json:"noLateFrames"`
}

// A completed authorization with no native capability cannot produce a first frame.
func originAcceptanceStoppedBeforeMount(s originAcceptanceSample, intentionalRelease bool) bool {
	return !intentionalRelease && !s.PlaybackLoading && !s.HasOriginPlayback
}

// Early failure must not wait for frame timeout or mistake intentional teardown for authorization failure.
func TestOriginAcceptanceStoppedBeforeMount(t *testing.T) {
	for _, tc := range []struct {
		name      string
		sample    originAcceptanceSample
		releasing bool
		want      bool
	}{
		{"authorization-failed", originAcceptanceSample{}, false, true},
		{"authorization-pending", originAcceptanceSample{PlaybackLoading: true}, false, false},
		{"awaiting-document", originAcceptanceSample{HasOriginPlayback: true}, false, false},
		{"mounted-playing", originAcceptanceSample{HasOriginPlayback: true, Mounted: true}, false, false},
		{"intentional-release", originAcceptanceSample{}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := originAcceptanceStoppedBeforeMount(tc.sample, tc.releasing); got != tc.want {
				t.Fatalf("early stop = %v, want %v", got, tc.want)
			}
		})
	}
}

var originAcceptanceBindOnce sync.Once
var originAcceptanceBridge = &stationOriginBridge{}

// Real native theater playback must present compositor frames, advance for 30s, respond to controls, and release.
func TestOriginAcceptanceNativeFrames(t *testing.T) {
	if os.Getenv("FLASHMUSIC_ORIGIN_ACCEPTANCE") != "1" {
		t.Skip("explicit native origin acceptance only; backend must already be ready")
	}
	if os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS") != "" {
		t.Fatal("BLOCKED: browser argument overrides are forbidden")
	}
	manifest, err := originAcceptanceReadManifest(os.Getenv("FLASHMUSIC_ORIGIN_ACCEPTANCE_MANIFEST"), time.Now())
	if err != nil {
		t.Fatal("BLOCKED:", err)
	}
	out := os.Getenv("FLASHMUSIC_ORIGIN_ACCEPTANCE_OUTPUT")
	if !filepath.IsAbs(out) {
		t.Fatal("BLOCKED: FLASHMUSIC_ORIGIN_ACCEPTANCE_OUTPUT must name a new absolute directory")
	}
	if err = os.Mkdir(out, 0700); err != nil {
		t.Fatal("BLOCKED: output must be a new directory:", err)
	}
	started := time.Now()
	end := started.Add(120 * time.Second)
	if manifest.Deadline.Before(end) {
		end = manifest.Deadline
	}
	ctx, cancel := context.WithDeadline(context.Background(), end)
	defer cancel()
	evidence := originAcceptanceEvidence{
		Protocol: "flashmusic.native.origin.acceptance/v1", Runtime: runtime.Version() + "/" + runtime.GOOS + "/" + runtime.GOARCH,
		Document: vcp.OriginPlayerDocument, Delivery: "test-only Page.LoadHTML in-memory fixed-origin document; NOT real HTTPS CDN document delivery",
		InitialAction:     "ui.Tester click on original Station playback button; production startStationPlayback and mountStationOrigin",
		GestureLimitation: "native UI tester is not a trusted WebView user gesture; browser autoplay policy unchanged; interactive media play may be required",
		DeviceRouteCaveat: "reviewed native device client uses fixture CA and base; device HTTP statuses are not intercepted here and require backend receipt",
		Controls:          map[string]bool{},
	}
	routes := &originAcceptanceRoutes{}
	defer func() {
		evidence.Routes = routes.snapshot()
		raw, err := json.MarshalIndent(evidence, "", "  ")
		if err == nil {
			err = os.WriteFile(filepath.Join(out, "native-origin-evidence.json"), raw, 0600)
		}
		if err != nil {
			t.Error("write sanitized evidence:", err)
		}
	}()
	block := func(message string) {
		t.Helper()
		evidence.Blocker = message
		t.Fatal("BLOCKED: " + message + "; no native acceptance claimed")
	}
	ca, err := os.ReadFile(manifest.CAPEMFile)
	if err != nil {
		block("cannot read fixture CA")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		block("invalid fixture CA PEM")
	}
	// Production loading still validates the fixed station/media pins. Only this
	// test's construction seam changes the station registration realm to fixture IP.
	trust, err := vcp.LoadOriginPlaybackTrust(manifest.PublicTrustFile)
	if err != nil {
		block("public trust rejected by production fixed-origin loader")
	}
	trustRaw, err := os.ReadFile(manifest.PublicTrustFile)
	if err != nil {
		block("cannot hash public trust")
	}
	trustHash := sha256.Sum256(trustRaw)
	evidence.TrustSHA256 = fmt.Sprintf("%x", trustHash)
	trust.Realm.Origin = manifest.base()
	stationClient, mediaClient, closeClients := originAcceptanceClients(manifest, roots, routes)
	defer closeClients()
	adapter, err := vcp.NewStationAdapter(vcp.StationAdapterOptions{BaseURL: manifest.base(), TrustedOrigin: manifest.base(), HTTPClient: stationClient})
	if err != nil {
		block("cannot construct CA-verified fixture station adapter")
	}
	doc, bundleHash, err := originAcceptanceDocument(ctx, os.Getenv("FLASHMUSIC_ORIGIN_ACCEPTANCE_FRONTEND"), out)
	if err != nil {
		block(err.Error())
	}
	evidence.BundleSHA256 = bundleHash
	profile := t.TempDir()
	mygo.App.SetPath(mygo.PathUserData, profile)
	deviceDir := filepath.Join(profile, "origin-devices")
	oldAdapter, oldConfig, oldLoad, oldMount := stationPlaybackAdapter, stationOriginNativeConfig, stationOriginLoadDocument, stationOriginMount
	stationPlaybackAdapter = func() (*vcp.StationAdapter, error) { return adapter, nil }
	stationOriginNativeConfig = func() (stationOriginConfig, error) {
		return stationOriginConfig{trust: trust, deviceDir: deviceDir, roots: roots, mediaClient: mediaClient}, nil
	}
	stationOriginLoadDocument = func(page *mygo.Page) error {
		page.LoadHTML(doc, vcp.OriginPlayerDocument)
		return nil
	}
	defer func() {
		stationPlaybackAdapter, stationOriginNativeConfig, stationOriginLoadDocument, stationOriginMount = oldAdapter, oldConfig, oldLoad, oldMount
	}()

	// Real HTTP metadata is the only source of catalog/episode fields. Production
	// callbacks are untouched; do not use stationCatalogFixture (it fakes playback).
	items, _, err := adapter.FetchStationCatalogQuery(ctx, manifest.OperatorID, vcp.StationCatalogQuery{Page: 1, PageSize: 20, Sort: "recent"})
	if err != nil {
		block("real fixture catalog request failed")
	}
	var selected vcp.StationCatalogDramaItem
	for _, item := range items {
		if item.CloudDramaID == manifest.Drama {
			selected = item
		}
	}
	if selected.CloudDramaID == "" {
		block("explicit drama missing from real HTTP metadata")
	}
	episodes, err := adapter.FetchStationDramaEpisodes(ctx, manifest.OperatorID, selected.CloudDramaID)
	if err != nil {
		block("real fixture episode request failed")
	}
	if len(episodes) < 2 {
		block("real HTTP metadata returned fewer than two episodes")
	}
	found := false
	for _, episode := range episodes {
		found = found || episode.EpisodeID == manifest.Episode
	}
	if !found {
		block("explicit episode missing from real HTTP metadata")
	}
	nextFound := false
	for i, episode := range episodes {
		if episode.EpisodeID == manifest.Episode && i+1 < len(episodes) && episodes[i+1].EpisodeID == manifest.NextEpisode {
			nextFound = true
		}
	}
	if !nextFound {
		block("explicit next episode is not the actual metadata successor")
	}
	originAcceptanceBindOnce.Do(func() { mygo.BindAs("StationOriginPlayer", originAcceptanceBridge) })
	a := &app{route: route{page: pageDramas}, stationBridge: originAcceptanceBridge, dramaWidescreenMode: true}
	var diagnosticMu sync.Mutex
	var nativeDiagnostic string
	var reportsMu sync.Mutex
	var reports []originAcceptanceReport
	var episodeEvents []originAcceptanceEpisodeEvent

	stationOriginMount = func(mounted *app, playback *vcp.NativeOriginPlayback, generation uint64) error {
		if mountErr := oldMount(mounted, playback, generation); mountErr != nil {
			return mountErr
		}
		bridge := mounted.stationBridge
		page := mounted.stationWeb.Page()
		bridge.mu.Lock()
		originalReport := bridge.report
		bridge.report = func(metrics stationOriginMetrics) {
			report := originAcceptanceReport{At: time.Now().UTC(), Generation: generation, State: metrics.State, CurrentTime: metrics.CurrentTime, PresentedFrames: metrics.PresentedFrames, FrameCountSource: metrics.FrameCountSource}
			if metrics.State == "ended" {
				readCtx, stop := context.WithTimeout(ctx, time.Second)
				video, readErr := originAcceptanceReadVideo(readCtx, page)
				stop()
				if readErr == nil {
					report.Video = &video
				}
			}
			reportsMu.Lock()
			reports = append(reports, report)
			reportsMu.Unlock()
			// Record the actual terminal DOM before the untouched production callback
			// queues auto-next and destroys this page.
			if originalReport != nil {
				originalReport(metrics)
			}
			if metrics.State == "ended" || metrics.State == "error" {
				mounted.post(func() {
					vm := mounted.stationCatalog
					event := originAcceptanceEpisodeEvent{Event: "after-" + metrics.State + "-callback", Generation: vm.playbackGeneration, Episodes: originAcceptanceEpisodes(vm.episodes, vm.selectedEpisodeID, manifest.Episode, manifest.NextEpisode), Loading: vm.playbackLoading, HasPlayback: vm.originPlayback != nil}
					reportsMu.Lock()
					episodeEvents = append(episodeEvents, event)
					reportsMu.Unlock()
				})
			}
		}
		bridge.mu.Unlock()
		return nil
	}
	defer func() {
		reportsMu.Lock()
		evidence.Reports = append([]originAcceptanceReport(nil), reports...)
		evidence.EpisodeEvents = append([]originAcceptanceEpisodeEvent(nil), episodeEvents...)

		reportsMu.Unlock()
	}()
	mygo.RunOnMain(func() {
		a.art = newArtCache(a.post)
		a.stationCatalog = newStationCatalog()
		vm := a.stationCatalog
		authorize := vm.authorizeOrigin
		vm.authorizeOrigin = func(ctx context.Context, guest vcp.GuestSessionCredential, selector vcp.OriginSelector) (*vcp.NativeOriginPlayback, error) {
			playback, admissionErr := authorize(ctx, guest, selector)
			diagnosticMu.Lock()
			nativeDiagnostic = originAcceptanceSafeDiagnostic(admissionErr)
			diagnosticMu.Unlock()
			return playback, admissionErr
		}
		vm.operatorID, vm.selectedID, vm.selected = manifest.OperatorID, selected.CloudDramaID, selected
		vm.items, vm.episodes, vm.selectedEpisodeID = items, episodes, manifest.Episode
		episodeEvents = append(episodeEvents, originAcceptanceEpisodeEvent{Event: "initial", Generation: vm.playbackGeneration, Episodes: originAcceptanceEpisodes(vm.episodes, vm.selectedEpisodeID, manifest.Episode, manifest.NextEpisode), Loading: vm.playbackLoading, HasPlayback: vm.originPlayback != nil})
		vm.episodeLoader = func(operator, drama string) ([]vcp.StationCatalogEpisodeItem, error) {
			return adapter.FetchStationDramaEpisodes(ctx, operator, drama)
		}
		a.win = mygo.NewWindow(mygo.WindowOptions{Title: "FlashMusic Native Origin Frame Acceptance", Width: 1400, Height: 1000, Content: ui.View(func(c *ui.Context) {
			a.pal = paletteFor(c.Theme())
			a.stationTheater(c)
		})})
		a.win.Show()
		a.win.Focus()
	})
	defer mygo.RunOnMain(func() { a.cancelStationPlayback(); a.win.Destroy() })
	// ui.Tester cannot drive OS WebView input. It executes the original native
	// playback button on the UI thread; the visible real window hosts the stage.
	var clickErr error
	mygo.RunOnMain(func() {
		tester := stationTheaterTester(a)
		tester.Frame()
		clickErr = tester.Click("Station 播放")
		tester.Frame()
	})
	if clickErr != nil {
		mygo.RunOnMain(a.startStationPlayback)
		evidence.InitialAction = "UI-thread direct production startStationPlayback (native tester click unavailable); NOT trusted browser gesture"
	}
	t.Log("native original theater opened; fixed document is in-memory, no browser/security policy override; a real media gesture may be needed")
	capture := func(name string) bool {
		var web *mygo.WebView
		var window *mygo.Window
		mygo.RunOnMain(func() { web, window = a.stationWeb, a.win })
		var png []byte
		var captureErr error
		source := "stationWeb.CapturePage"
		if web != nil {
			png, captureErr = web.CapturePage()
		} else if window != nil {
			png, captureErr = window.CapturePage()
			source = "appWindow.CapturePage (no stationWeb; not player frame proof)"
		} else {
			return false
		}
		if captureErr != nil || len(png) == 0 {
			return false
		}
		if err = os.WriteFile(filepath.Join(out, name), png, 0600); err != nil {
			return false
		}
		evidence.Capture, evidence.CaptureSource = name, source
		return true
	}
	sample := func() originAcceptanceSample {
		s := originAcceptanceSample{Seconds: time.Since(started).Seconds()}
		mygo.RunOnMain(func() {
			vm := a.stationCatalog
			m := vm.playbackMetrics
			diagnosticMu.Lock()
			s.NativeDiagnostic = nativeDiagnostic
			diagnosticMu.Unlock()
			s.State, s.CurrentTime, s.PresentedFrames, s.FrameCountSource = m.State, m.CurrentTime, m.PresentedFrames, m.FrameCountSource
			s.Notice = vm.notice
			s.PlaybackLoading, s.PlaybackGeneration, s.HasOriginPlayback = vm.playbackLoading, vm.playbackGeneration, vm.originPlayback != nil
			s.SelectedNext = vm.selectedEpisodeID == manifest.NextEpisode
			s.Episodes = originAcceptanceEpisodes(vm.episodes, vm.selectedEpisodeID, manifest.Episode, manifest.NextEpisode)
			s.StationWeb = a.stationWeb != nil
			s.Ready = vm.playbackReady
			s.Mounted = a.stationWeb != nil && vm.originPlayback != nil && a.videoWeb == nil && a.stationWeb.Page().URL() == vcp.OriginPlayerDocument
		})
		return s
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	intentionalRelease := false
	allowEmptyPlayback := false
	expectedRevocationFailure := false
	autoNextStarted := 0.0

	wait := func(description string, predicate func(originAcceptanceSample) bool) originAcceptanceSample {
		t.Helper()
		for {
			select {
			case <-ctx.Done():
				capture("blocked.png")
				block("deadline waiting for " + description + "; possible trusted-gesture, native bridge, decode, or backend blocker")
			case <-ticker.C:
				s := sample()
				if len(evidence.Samples) == 0 || s.Seconds-evidence.Samples[len(evidence.Samples)-1].Seconds >= 1 || predicate(s) {
					evidence.Samples = append(evidence.Samples, s)
				}
				if s.State == "error" && !intentionalRelease && !expectedRevocationFailure {
					capture("media-error.png")
					block("production bridge reported media error")
				}
				if allowEmptyPlayback && s.SelectedNext && !s.PlaybackLoading && !s.HasOriginPlayback && s.NativeDiagnostic != "" {
					capture("blocked-next-authorization.png")
					block("next episode authorization finished without playback; see route status and sanitized diagnostic")
				}
				if autoNextStarted > 0 && s.Seconds-autoNextStarted > 15 && !s.Mounted {
					capture("blocked-next-transition.png")
					block("bounded auto-next transition did not mount; see episode state and route evidence")
				}
				if (!allowEmptyPlayback || !s.SelectedNext) && !expectedRevocationFailure && originAcceptanceStoppedBeforeMount(s, intentionalRelease) {
					if len(evidence.Samples) == 0 || evidence.Samples[len(evidence.Samples)-1].Seconds != s.Seconds {
						evidence.Samples = append(evidence.Samples, s)
					}
					capture("blocked-before-mount.png")
					block("production authorization finished without origin playback or native mount; see sanitized samples")
				}
				if predicate(s) {
					return s
				}
			}
		}
	}
	first := wait("actual presented frames", func(s originAcceptanceSample) bool {
		return s.Ready && s.Mounted && s.State == "playing" && s.PresentedFrames > 5 && s.FrameCountSource == "requestVideoFrameCallback"
	})
	if !capture("native-presented-frame.png") {
		block("native stationWeb.CapturePage failed")
	}
	continuousStart := time.Now()
	last := wait("30 seconds of actual 1x playback before any seek or speed command", func(s originAcceptanceSample) bool {
		return s.State == "playing" && s.Mounted && s.FrameCountSource == "requestVideoFrameCallback" && s.CurrentTime >= 30 && s.PresentedFrames > first.PresentedFrames && time.Since(continuousStart) >= 29*time.Second
	})
	mygo.RunOnMain(func() { a.stationMediaCommand("pause", 0) })
	paused := wait("production pause", func(s originAcceptanceSample) bool { return s.Mounted && s.State == "paused" })
	select {
	case <-ctx.Done():
		block("deadline during pause probe")
	case <-time.After(750 * time.Millisecond):
	}
	afterPause := sample()
	if afterPause.State != "paused" || afterPause.CurrentTime-paused.CurrentTime > .15 || afterPause.PresentedFrames > paused.PresentedFrames+1 {
		block("pause did not hold media time and presented frames")
	}
	evidence.Controls["pause"] = true
	mygo.RunOnMain(func() { a.stationMediaCommand("play", 0) })
	wait("production resume", func(s originAcceptanceSample) bool {
		return s.State == "playing" && s.CurrentTime > paused.CurrentTime+.5 && s.PresentedFrames > paused.PresentedFrames
	})
	evidence.Controls["resume"] = true
	seekTarget := last.CurrentTime + 5
	mygo.RunOnMain(func() { a.stationMediaCommand("seek", seekTarget) })
	seeked := wait("production seek", func(s originAcceptanceSample) bool {
		return s.State == "playing" && s.CurrentTime >= seekTarget-.25 && s.CurrentTime < seekTarget+5
	})
	evidence.Controls["seek"] = true
	mygo.RunOnMain(func() { a.stationMediaCommand("rate", 2) })
	rateStart := time.Now()
	rateSample := wait("production 2x speed advancement", func(s originAcceptanceSample) bool {
		elapsed := time.Since(rateStart).Seconds()
		return elapsed >= 3 && s.State == "playing" && s.CurrentTime-seeked.CurrentTime >= elapsed*1.5 && s.PresentedFrames > seeked.PresentedFrames
	})
	if rateSample.FrameCountSource != "requestVideoFrameCallback" {
		block("speed frame provenance changed")
	}
	evidence.Controls["speed"] = true
	mygo.RunOnMain(func() { a.stationMediaCommand("rate", 1) })
	if !capture("native-after-controls.png") {
		block("post-control native capture failed")
	}
	var firstPlayback *vcp.NativeOriginPlayback
	var firstPage *mygo.Page
	mygo.RunOnMain(func() { firstPlayback, firstPage = a.stationCatalog.originPlayback, a.stationWeb.Page() })
	video, err := originAcceptanceReadVideo(ctx, firstPage)
	if err != nil || video.Duration <= 40 {
		block("actual media duration unavailable or too short for retained 30s phase")
	}
	evidence.Duration, evidence.EndSeekTarget = video.Duration, video.Duration-2
	baselineRoutes := map[string]int{}
	for _, name := range []string{"prepare", "origin-birth", "media-playlist", "media-key", "media-init", "media-segment", "release"} {
		baselineRoutes[name] = routes.countSuccess(name)
	}
	mygo.RunOnMain(func() {
		a.dramaAutoNext = true
		a.stationMediaCommand("seek", evidence.EndSeekTarget)
	})
	mygo.RunOnMain(func() {
		vm := a.stationCatalog
		episodeEvents = append(episodeEvents, originAcceptanceEpisodeEvent{Event: "before-natural-end-seek", Generation: vm.playbackGeneration, Episodes: originAcceptanceEpisodes(vm.episodes, vm.selectedEpisodeID, manifest.Episode, manifest.NextEpisode), Loading: vm.playbackLoading, HasPlayback: vm.originPlayback != nil})
	})
	allowEmptyPlayback = true
	autoNextStarted = time.Since(started).Seconds()
	wait("actual natural ended event before auto-next", func(originAcceptanceSample) bool {
		reportsMu.Lock()
		defer reportsMu.Unlock()
		for _, report := range reports {
			if originAcceptanceNaturalEnd(report, first.PlaybackGeneration, video.Duration, rateSample.PresentedFrames) {
				return true
			}
		}
		return false
	})
	evidence.NaturalEnd = true
	second := wait("real auto-next second episode frames", func(s originAcceptanceSample) bool {
		return s.SelectedNext && s.PlaybackGeneration > first.PlaybackGeneration && s.Mounted && s.State == "playing" && s.FrameCountSource == "requestVideoFrameCallback" && s.PresentedFrames > 5 && s.CurrentTime >= 2
	})
	allowEmptyPlayback = false
	if firstPlayback == nil || firstPlayback.CheckCurrent(ctx) == nil {
		block("auto-next retained previous native capability")
	}
	for name, baseline := range baselineRoutes {
		if routes.countSuccess(name) <= baseline {
			block("auto-next missing new successful route class " + name)
		}
	}
	evidence.AutoNext = true
	if !capture("native-second-episode.png") {
		block("second episode native capture failed")
	}
	var secondPlayback *vcp.NativeOriginPlayback
	mygo.RunOnMain(func() { secondPlayback = a.stationCatalog.originPlayback })
	if secondPlayback == nil {
		block("second native capability disappeared before revocation")
	}
	revokeRouteStart := len(routes.snapshot())
	requested := time.Now().UTC()
	if err := originAcceptanceRequestRevoke(manifest.RevokeFile, manifest.RevokeAckFile); err != nil {
		block("cannot create new isolated revocation sentinel")
	}
	ackCtx, stopAck := context.WithTimeout(ctx, 10*time.Second)
	ack, ackErr := originAcceptanceWaitRevokeAck(ackCtx, manifest.RevokeAckFile, requested)
	stopAck()
	if ackErr != nil {
		block("isolated backend revocation acknowledgement missing or invalid")
	}
	evidence.RevokeAck = &ack
	// This is a real server currentness request, not local cancellation. The
	// controller/player must independently stop on its next authenticated check.
	// Do not probe CheckCurrent here: it cancels the playback lifetime on error
	// and would bias the product-originated denial/teardown evidence. Periodic
	// bridge currentness/resource checks must trigger the actual 401 path first.
	expectedRevocationFailure = true
	allowEmptyPlayback = true

	wait("actual 401 and product stage teardown after revocation", func(s originAcceptanceSample) bool {
		return routes.deniedSince(revokeRouteStart, manifest.RevokeDeniedStatus) && !s.HasOriginPlayback && !s.StationWeb && !s.Ready && !s.PlaybackLoading
	})
	evidence.RevocationDenied, evidence.StageCeased = true, true
	ceasedAt := time.Now()
	reportsMu.Lock()
	lastPresented := uint64(0)
	for _, report := range reports {
		if report.Generation == second.PlaybackGeneration && report.PresentedFrames > lastPresented {
			lastPresented = report.PresentedFrames
		}
	}
	reportsMu.Unlock()
	select {
	case <-ctx.Done():
		block("deadline during post-revocation quiet observation")
	case <-time.After(2 * time.Second):
	}
	quiet := sample()
	evidence.Samples = append(evidence.Samples, quiet)
	if quiet.HasOriginPlayback || quiet.StationWeb || quiet.Ready {
		block("revoked stage returned after teardown")
	}
	reportsMu.Lock()
	late := false
	for _, report := range reports {
		if report.Generation == second.PlaybackGeneration && report.At.After(ceasedAt) && (report.State == "playing" || report.PresentedFrames > lastPresented) {
			late = true
		}
	}
	reportsMu.Unlock()
	if late {
		block("late playback frames or playing reports after revocation teardown")
	}
	evidence.NoLateFrames = true
	// Only after product-originated denial, teardown and the quiet window may
	// the test explicitly probe the retired capability.
	if secondPlayback.CheckCurrent(ctx) == nil {
		block("retired native capability still admitted after observed revocation teardown")
	}
	evidence.CapabilityDenied = true
	if !capture("native-revoked-stage.png") {
		block("actual app screenshot unavailable after revoked stage teardown")
	}
	if !routes.succeeded("release") {
		block("missing product release receipt")
	}
	evidence.Controls["release"] = true
	for _, name := range []string{"catalog", "episodes", "guest-create", "guest-current", "prepare", "origin-intent", "origin-challenge", "origin-birth", "origin-current", "media-playlist", "media-key", "release"} {
		if !routes.succeeded(name) {
			block("missing successful actual HTTP route class " + name)
		}
	}
	if !routes.succeeded("media-init") && !routes.succeeded("media-block") {
		block("missing real init/block response")
	}
	if !routes.succeeded("media-segment") && !routes.succeeded("media-block") {
		block("missing real encrypted media response")
	}
	evidence.Accepted = true
	t.Log("native fixed-origin in-memory document acceptance passed: requestVideoFrameCallback frames, >=30s before seek, controls, actual ended DOM/report, real second-episode auto-next, isolated backend revocation with actual401 and teardown/no-late-frame observation; HTTPS CDN delivery and audio sync NOT certified")
}
