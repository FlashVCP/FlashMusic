//go:build windows && fm_origin_acceptance

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const originCompositionHTML = `<!doctype html><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; connect-src 'none'; frame-src 'none'; worker-src 'none'"><title>Local synthetic composition diagnostic</title><style>html,body{margin:0;width:100%;height:100%;overflow:hidden;background:transparent}body{display:flex;align-items:center;justify-content:center}#bar{width:25%;height:100%;background:#28a4e8}</style><div id="bar"></div>`

type originCompositionPixels struct {
	Corners            [4][4]uint8 `json:"cornersRGBA"`
	Sides              [2][4]uint8 `json:"sidesRGBA"`
	Center             [4]uint8    `json:"centerRGBA"`
	OutsideTransparent bool        `json:"outsideTransparent"`
	OutsideOpaqueBlack bool        `json:"outsideOpaqueBlack"`
	CenterOpaque       bool        `json:"centerOpaque"`
}
type originCompositionCapture struct {
	Kind   string                   `json:"kind"`
	File   string                   `json:"file,omitempty"`
	Width  int                      `json:"width"`
	Height int                      `json:"height"`
	Status string                   `json:"status"`
	Pixels *originCompositionPixels `json:"pixels,omitempty"`
}
type originCompositionState struct {
	State            string                     `json:"state"`
	Maximized        bool                       `json:"maximized"`
	WindowWidthDIP   int                        `json:"windowWidthDIP"`
	WindowHeightDIP  int                        `json:"windowHeightDIP"`
	DOMWidth         float64                    `json:"domWidth"`
	DOMHeight        float64                    `json:"domHeight"`
	DevicePixelRatio float64                    `json:"devicePixelRatio"`
	Captures         []originCompositionCapture `json:"captures"`
}
type originCompositionCase struct {
	Mode                 string                   `json:"mode"`
	Phase                string                   `json:"phase"`
	NativeMaterialActive bool                     `json:"nativeMaterialActive"`
	NativeBuilds         int                      `json:"nativeBuilds"`
	DOMLoaded            bool                     `json:"domLoaded"`
	States               []originCompositionState `json:"states"`
}

// Only the local about:blank diagnostic loses origin grants. Visual settings
// come from the actual production factory, without registering any binding.
func originCompositionOptions(legacy bool) mygo.WebViewOptions {
	opts := stationOriginWebViewOptions()
	opts.Page.TrustedOrigins = nil
	if legacy {
		opts.Transparent = true
		opts.BackgroundColor = ""
	}
	return opts
}
func originCompositionPixelsFromPNG(raw []byte) (*originCompositionPixels, bool) {
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil || img.Bounds().Dx() < 4 || img.Bounds().Dy() < 4 {
		return nil, false
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	rgba := func(x, y int) [4]uint8 {
		r, g, b, a := img.At(x, y).RGBA()
		return [4]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
	}
	p := &originCompositionPixels{Corners: [4][4]uint8{rgba(1, 1), rgba(w-2, 1), rgba(1, h-2), rgba(w-2, h-2)}, Sides: [2][4]uint8{rgba(1, h/2), rgba(w-2, h/2)}, Center: rgba(w/2, h/2), OutsideTransparent: true, OutsideOpaqueBlack: true}
	for _, v := range append(p.Corners[:], p.Sides[:]...) {
		p.OutsideTransparent = p.OutsideTransparent && v[3] == 0
		p.OutsideOpaqueBlack = p.OutsideOpaqueBlack && v == [4]uint8{0, 0, 0, 255}
	}
	p.CenterOpaque = p.Center[3] == 255
	return p, true
}
func TestOriginCompositionRGBAOutsideOpaqueBarrier(t *testing.T) {
	for _, opaque := range []bool{false, true} {
		img := image.NewRGBA(image.Rect(0, 0, 12, 8))
		if opaque {
			for y := 0; y < 8; y++ {
				for x := 0; x < 12; x++ {
					img.SetRGBA(x, y, color.RGBA{A: 255})
				}
			}
		}
		for y := 0; y < 8; y++ {
			for x := 5; x < 8; x++ {
				img.SetRGBA(x, y, color.RGBA{R: 40, G: 164, B: 232, A: 255})
			}
		}
		var raw bytes.Buffer
		if err := png.Encode(&raw, img); err != nil {
			t.Fatal(err)
		}
		p, ok := originCompositionPixelsFromPNG(raw.Bytes())
		if !ok || !p.CenterOpaque || p.OutsideOpaqueBlack != opaque || p.OutsideTransparent == opaque {
			t.Fatal("opaque barrier classification changed")
		}
	}
}
func TestOriginCompositionUsesProductionVisualOptions(t *testing.T) {
	production := stationOriginWebViewOptions()
	probe := originCompositionOptions(false)
	if probe.Transparent != production.Transparent || probe.BackgroundColor != production.BackgroundColor || len(probe.Page.TrustedOrigins) != 0 {
		t.Fatal("diagnostic stopped using production visual options")
	}
	control := originCompositionOptions(true)
	if !control.Transparent || control.BackgroundColor != "" || len(control.Page.TrustedOrigins) != 0 {
		t.Fatal("legacy transparent control or zero-trust boundary changed")
	}
}

func originCompositionOutputAllowed(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	parent, err := os.Lstat(filepath.Dir(path))
	return err == nil && parent.IsDir() && parent.Mode()&os.ModeSymlink == 0
}

func TestOriginCompositionOutputGuard(t *testing.T) {
	parent := t.TempDir()
	if !originCompositionOutputAllowed(filepath.Join(parent, "new")) {
		t.Fatal("new absolute diagnostic output rejected")
	}
	for _, path := range []string{"", "relative", parent, filepath.Join(parent, "absent", "new")} {
		if originCompositionOutputAllowed(path) {
			t.Fatal("diagnostic output could replace an existing path or escape its parent")
		}
	}
}

func originCompositionPNGSize(raw []byte) (int, int, bool) {
	config, err := png.DecodeConfig(bytes.NewReader(raw))
	return config.Width, config.Height, err == nil && config.Width > 0 && config.Height > 0
}

func TestOriginCompositionPNGSize(t *testing.T) {
	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewRGBA(image.Rect(0, 0, 23, 17))); err != nil {
		t.Fatal(err)
	}
	if width, height, ok := originCompositionPNGSize(raw.Bytes()); !ok || width != 23 || height != 17 {
		t.Fatal("actual PNG dimensions were not retained")
	}
	if _, _, ok := originCompositionPNGSize([]byte("not a PNG")); ok {
		t.Fatal("non-PNG accepted as capture evidence")
	}
}

func TestOriginCompositionCapturePreservesExistingOutput(t *testing.T) {
	output := t.TempDir()
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 23, 17))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(output, "capture.png")
	if os.WriteFile(path, []byte("preserve-existing"), 0600) != nil {
		t.Fatal("capture fixture unavailable")
	}
	result := originCompositionCapturePNG(context.Background(), output, "capture.png", "native-repaint", func() ([]byte, error) { return pngBytes.Bytes(), nil })
	raw, err := os.ReadFile(path)
	if result.Status != "output-rejected" || err != nil || string(raw) != "preserve-existing" {
		t.Fatal("diagnostic capture replaced an existing output")
	}
}

func TestOriginCompositionCaptureHasFiniteDeadline(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	stop()
	release := make(chan struct{})
	defer close(release)
	result := originCompositionCapturePNG(ctx, t.TempDir(), "not-written.png", "renderer-preview", func() ([]byte, error) { <-release; return nil, nil })
	if result.Status != "deadline" || result.File != "" {
		t.Fatal("capture deadline did not remain bounded without evidence")
	}
}

func originCompositionCapturePNG(ctx context.Context, output, name, kind string, capture func() ([]byte, error)) originCompositionCapture {
	result := originCompositionCapture{Kind: kind, Status: "unavailable"}
	type response struct {
		raw []byte
		err error
	}
	completed := make(chan response, 1)
	go func() { raw, err := capture(); completed <- response{raw, err} }()
	select {
	case <-ctx.Done():
		result.Status = "deadline"
		return result
	case value := <-completed:
		width, height, ok := originCompositionPNGSize(value.raw)
		if value.err != nil || !ok {
			return result
		}
		file, err := os.OpenFile(filepath.Join(output, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			result.Status = "output-rejected"
			return result
		}
		_, writeErr := file.Write(value.raw)
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			result.Status = "output-failed"
			return result
		}
		result.File, result.Width, result.Height, result.Status = name, width, height, "captured"
		if kind == "renderer-preview" {
			result.Pixels, _ = originCompositionPixelsFromPNG(value.raw)
		}
		return result
	}
}

// This creates no app, Station adapter, bindings, device or playback authority.
func TestOriginNativeCompositionInspection(t *testing.T) {
	if os.Getenv("FLASHMUSIC_ORIGIN_LOCAL_COMPOSITION_INSPECTION") != "1" {
		t.Skip("explicit zero-authority local composition diagnostic only")
	}
	if os.Getenv("FLASHMUSIC_ORIGIN_ACCEPTANCE") != "1" {
		t.Fatal("temporary native TestMain event loop required")
	}
	for _, name := range []string{"WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "SSLKEYLOGFILE", "FLASHMUSIC_ORIGIN_PUBLIC_CANARY", "FLASHMUSIC_ORIGIN_ACCEPTANCE_MANIFEST", "FLASHMUSIC_ORIGIN_PUBLIC_CANARY_MANIFEST"} {
		if os.Getenv(name) != "" {
			t.Fatal("local diagnostic refuses playback manifests or browser overrides")
		}
	}
	profile, err := mygo.App.Path(mygo.PathUserData)
	if err != nil || !filepath.IsAbs(profile) || !strings.HasPrefix(filepath.Base(profile), "flashmusic-origin-acceptance-") {
		t.Fatal("owned temporary profile required")
	}
	output := os.Getenv("FLASHMUSIC_ORIGIN_LOCAL_COMPOSITION_OUTPUT")
	if !originCompositionOutputAllowed(output) || os.Mkdir(output, 0700) != nil {
		t.Fatal("new absolute diagnostic output directory required")
	}
	ctx, stop := context.WithTimeout(context.Background(), 45*time.Second)
	defer stop()
	cases := []originCompositionCase{}
	defer func() {
		// Content CapturePage rasterizes the native scene; it does not capture
		// the desktop's final DirectComposition visual tree. CapturePreview is
		// only the renderer document. Neither proves actual displayed composition.
		evidence := struct {
			Protocol                         string                  `json:"protocol"`
			Runtime                          string                  `json:"runtime"`
			PlaybackAcceptance               bool                    `json:"playbackAcceptance"`
			PlaybackCapabilitiesInstalled    bool                    `json:"playbackCapabilitiesInstalled"`
			ActualDesktopCompositionObserved bool                    `json:"actualDesktopCompositionObserved"`
			ActualGPUFirstPaintObserved      bool                    `json:"actualGPUFirstPaintObserved"`
			SurfaceRenewInstrumented         bool                    `json:"surfaceRenewInstrumented"`
			CaptureLimit                     string                  `json:"captureLimit"`
			Cases                            []originCompositionCase `json:"cases"`
		}{"local-opacity-composition-diagnostic/v2", runtime.Version() + "/" + runtime.GOOS + "/" + runtime.GOARCH,
			false, false, false, false, false,
			"Window.CapturePage is native scene raster repaint; WebView.CapturePage is renderer CapturePreview; neither is the actual desktop DComp result", cases}
		raw, marshalErr := json.MarshalIndent(evidence, "", "  ")
		if marshalErr != nil {
			t.Error("diagnostic evidence encode failed")
			return
		}
		file, writeErr := os.OpenFile(filepath.Join(output, "composition-diagnostic.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if writeErr != nil {
			t.Error("diagnostic evidence output rejected")
			return
		}
		_, writeErr = file.Write(raw)
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			t.Error("diagnostic evidence write failed")
		}
	}()
	for _, legacy := range []bool{true, false} {
		caseCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		result := originCompositionInspectCase(t, caseCtx, output, legacy)
		cancel()
		cases = append(cases, result)
		if result.Phase != "rgba-verified-desktop-unobserved" {
			t.Error("local diagnostic phase incomplete: " + result.Phase)
		}
	}
}
func originCompositionInspectCase(t *testing.T, ctx context.Context, output string, legacy bool) originCompositionCase {
	t.Helper()
	result := originCompositionCase{Mode: "production-opaque"}
	if legacy {
		result.Mode = "legacy-transparent-control"
	}
	var window *mygo.Window
	var web *mygo.WebView
	var createErr error
	var mu sync.Mutex
	finish := func(phase string) originCompositionCase {
		mu.Lock()
		defer mu.Unlock()
		result.Phase = phase
		return result
	}
	built := make(chan struct{}, 1)
	mygo.RunOnMain(func() {
		window = mygo.NewWindow(mygo.WindowOptions{Title: "FlashMusic Local Opacity Diagnostic", Width: 1400, Height: 1000, Hidden: true, TitleBarStyle: mygo.TitleBarHidden, Vibrancy: mygo.VibrancySidebar, BackgroundColor: "light-dark(#ffffff, #141416)", Content: ui.View(func(c *ui.Context) {
			mu.Lock()
			result.NativeBuilds++
			result.NativeMaterialActive = c.Vibrancy()
			mu.Unlock()
			ui.Column(c).Fill().Background(ui.Hex("#192020")).Padding(14).Gap(14).Children(func() {
				ui.Text(c, "LOCAL SYNTHETIC DIAGNOSTIC - NO PLAYBACK AUTHORITY").TextColor(ui.Hex("#ffffff"))
				ui.Row(c).Grow(1).Gap(18).Children(func() {
					ui.Box(c).Grow(1).AspectRatio(16.0 / 9).Background(ui.Hex("#9933cc")).Clip().Children(func() {
						if web != nil {
							ui.WebView(c, web).Fill()
						} else {
							ui.Text(c, "NATIVE BEFORE WEBVIEW").TextColor(ui.Hex("#ffffff"))
						}
					})
					ui.Column(c).Width(350).Background(ui.Hex("#00cccc")).Padding(20).Gap(24).Children(func() {
						ui.Text(c, "NATIVE SIDEBAR").TextColor(ui.Hex("#000000"))
						for _, v := range []string{"#ff8800", "#cc00ff", "#ffffff", "#222222"} {
							ui.Box(c).Height(70).Background(ui.Hex(v))
						}
					})
				})
			})
			select {
			case built <- struct{}{}:
			default:
			}
		})})
		web, createErr = window.NewWebView(originCompositionOptions(legacy))
		if createErr != nil {
			return
		}
		web.Page().OnWillNavigate(func(e *mygo.NavigateEvent) {
			if e.URL != "about:blank" {
				e.PreventDefault()
			}
		})
		web.Page().LoadHTML(originCompositionHTML, "")
		window.Show()
		window.Invalidate()
	})
	defer mygo.RunOnMain(func() { window.Destroy() })
	if createErr != nil || web == nil {
		return finish("webview-unavailable")
	}
	for _, state := range []string{"normal", "maximized", "restored"} {
		for len(built) > 0 {
			<-built
		}
		mygo.RunOnMain(func() {
			if state == "maximized" {
				window.Maximize()
			} else if state == "restored" {
				window.Restore()
			}
			window.Invalidate()
		})
		var dom struct {
			Loaded bool    `json:"loaded"`
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
			DPR    float64 `json:"dpr"`
		}
		for {
			var maximized bool
			mygo.RunOnMain(func() { maximized = window.IsMaximized() })
			value, err := web.Page().EvalContext(ctx, `({loaded:document.title==="Local synthetic composition diagnostic"&&document.querySelectorAll("#bar").length===1&&location.href==="about:blank",width:innerWidth,height:innerHeight,dpr:devicePixelRatio})`)
			raw, marshalErr := json.Marshal(value)
			if err == nil && marshalErr == nil {
				_ = json.Unmarshal(raw, &dom)
			}
			if dom.Loaded && dom.Width > 4 && dom.Height > 4 && maximized == (state == "maximized") {
				break
			}
			select {
			case <-ctx.Done():
				return finish("local-document-or-window-state-deadline")
			case <-time.After(100 * time.Millisecond):
			}
		}
		result.DOMLoaded = true
		observation := originCompositionState{State: state, DOMWidth: dom.Width, DOMHeight: dom.Height, DevicePixelRatio: dom.DPR}
		mygo.RunOnMain(func() {
			observation.Maximized = window.IsMaximized()
			observation.WindowWidthDIP, observation.WindowHeightDIP = window.Size()
		})
		for _, capture := range []struct {
			kind string
			fn   func() ([]byte, error)
		}{{"native-repaint", window.CapturePage}, {"renderer-preview", web.CapturePage}} {
			captureCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			observation.Captures = append(observation.Captures, originCompositionCapturePNG(captureCtx, output, result.Mode+"-"+state+"-"+capture.kind+".png", capture.kind, capture.fn))
			cancel()
		}
		result.States = append(result.States, observation)
		for _, capture := range observation.Captures {
			if capture.Status != "captured" {
				return finish("capture-unavailable")
			}
			if capture.Kind == "renderer-preview" && (capture.Pixels == nil || !capture.Pixels.CenterOpaque || legacy && !capture.Pixels.OutsideTransparent || !legacy && !capture.Pixels.OutsideOpaqueBlack) {
				return finish("rgba-barrier-mismatch")
			}
		}
	}
	return finish("rgba-verified-desktop-unobserved")
}
