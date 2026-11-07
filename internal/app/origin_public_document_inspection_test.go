//go:build windows && fm_origin_acceptance

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"netease-music-mygo/internal/vcp"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func originPublicInspectionOutput(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	parent, err := os.Lstat(filepath.Dir(path))
	return err == nil && parent.IsDir() && parent.Mode()&os.ModeSymlink == 0
}

// Inspection artifacts require a new absolute directory under an existing parent.
func TestOriginPublicDocumentInspectionOutput(t *testing.T) {
	parent := t.TempDir()
	good := filepath.Join(parent, "new-inspection")
	if !originPublicInspectionOutput(good) {
		t.Fatal("new explicit inspection directory rejected")
	}
	for _, bad := range []string{"", "relative-inspection", parent, filepath.Join(parent, "missing", "new")} {
		if originPublicInspectionOutput(bad) {
			t.Fatal("unsafe inspection output accepted")
		}
	}
	file := filepath.Join(parent, "existing-file")
	if os.WriteFile(file, []byte("preserve"), 0600) != nil {
		t.Fatal("fixture write failed")
	}
	if originPublicInspectionOutput(file) {
		t.Fatal("inspection would overwrite an existing file")
	}
}

type originPublicDocumentInspectionEvidence struct {
	Protocol                      string                  `json:"protocol"`
	Runtime                       string                  `json:"runtime"`
	Delivery                      string                  `json:"delivery"`
	PlaybackAcceptance            bool                    `json:"playbackAcceptance"`
	PlaybackCapabilitiesInstalled bool                    `json:"playbackCapabilitiesInstalled"`
	DedicatedWebViewPlaced        bool                    `json:"dedicatedWebViewPlaced"`
	LoadRequested                 bool                    `json:"loadRequested"`
	Phase                         string                  `json:"phase"`
	ElapsedMilliseconds           int64                   `json:"elapsedMilliseconds"`
	PageEvents                    []originPublicPageEvent `json:"pageEvents"`
	Captures                      []string                `json:"captures"`
	CaptureSucceeded              bool                    `json:"captureSucceeded"`
}

// The fixed public document is inspected without registering playback services or authority.
func TestOriginPublicDocumentInspection(t *testing.T) {
	if os.Getenv("FLASHMUSIC_ORIGIN_PUBLIC_DOCUMENT_INSPECTION") != "1" {
		t.Skip("explicit static document inspection flag required")
	}
	if os.Getenv("FLASHMUSIC_ORIGIN_ACCEPTANCE") != "1" {
		t.Fatal("temporary native TestMain event loop required")
	}
	for _, name := range []string{"WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "SSLKEYLOGFILE", "FLASHMUSIC_ORIGIN_ACCEPTANCE_MANIFEST", "FLASHMUSIC_ORIGIN_ACCEPTANCE_FRONTEND", "FLASHMUSIC_ORIGIN_ACCEPTANCE_OUTPUT"} {
		if os.Getenv(name) != "" {
			t.Fatal("inspection refuses delivery or TLS logging overrides")
		}
	}
	profile, err := mygo.App.Path(mygo.PathUserData)
	if err != nil || !filepath.IsAbs(profile) || !strings.HasPrefix(filepath.Base(profile), "flashmusic-origin-acceptance-") {
		t.Fatal("temporary inspection profile unavailable")
	}
	output := os.Getenv("FLASHMUSIC_ORIGIN_PUBLIC_DOCUMENT_OUTPUT")
	if !originPublicInspectionOutput(output) || os.Mkdir(output, 0700) != nil {
		t.Fatal("inspection output must be an explicit new absolute directory")
	}
	started := time.Now()
	trace := &originPublicPageTrace{started: started}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	terminal := make(chan struct{}, 1)
	notify := func(address string) {
		if originPublicPageURLClass(address) == "blank" {
			return
		}
		select {
		case terminal <- struct{}{}:
		default:
		}
	}
	var window *mygo.Window
	var web *mygo.WebView
	var createErr, loadErr error
	mygo.RunOnMain(func() {
		window = mygo.NewWindow(mygo.WindowOptions{Title: "FlashMusic Public Document Inspection", Width: 1400, Height: 1000, Content: ui.View(func(c *ui.Context) {
			if web != nil {
				ui.WebView(c, web).Fill()
			}
		})})
		// External pages receive no TrustedOrigins grant and no playback binding.
		web, createErr = window.NewWebView(mygo.WebViewOptions{Page: mygo.PageOptions{}})
		if createErr != nil {
			return
		}
		page := web.Page()
		page.OnWillNavigate(func(e *mygo.NavigateEvent) { trace.record("will-navigate", e.URL, 0, "") })
		page.OnDidNavigate(func(address string) { trace.record("did-navigate", address, 0, "") })
		page.OnDOMReady(func() { trace.record("dom-ready", page.URL(), 0, "") })
		page.OnDidFinishLoad(func() { address := page.URL(); trace.record("did-finish-load", address, 0, ""); notify(address) })
		page.OnDidFailLoad(func(e *mygo.LoadError) {
			trace.record("did-fail-load", e.URL, e.Code, originPublicLoadErrorKind(e.Description, e.Code))
			notify(e.URL)
		})
		page.OnRenderProcessGone(func(reason string) {
			address := page.URL()
			trace.record("render-gone", address, 0, reason)
			notify(address)
		})
		window.Show()
		window.Invalidate()
		loadErr = page.LoadURL(vcp.OriginPlayerDocument)
	})
	defer mygo.RunOnMain(func() {
		if window != nil {
			window.Destroy()
		}
	})
	if createErr != nil || web == nil {
		t.Fatal("dedicated document WebView unavailable")
	}
	evidence := originPublicDocumentInspectionEvidence{Protocol: "public-document-inspection/v1", Runtime: runtime.Version() + "/" + runtime.GOOS + "/" + runtime.GOARCH, Delivery: "original Page.LoadURL; dedicated visible WebView; system TLS; no delivery overrides", DedicatedWebViewPlaced: true, LoadRequested: loadErr == nil, Phase: "load_request_rejected"}
	if loadErr == nil {
		select {
		case <-terminal:
			evidence.Phase = "load_event_observed"
			settle := time.NewTimer(750 * time.Millisecond)
			select {
			case <-settle.C:
			case <-ctx.Done():
			}
			settle.Stop()
		case <-ctx.Done():
			evidence.Phase = "inspection_deadline"
		}
	}
	// The page remains mounted after load failure until these observations finish.
	probeCtx, stop := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	snapshot := originPublicReadDocumentSnapshot(probeCtx, web.Page())
	stop()
	var address string
	mygo.RunOnMain(func() { address = web.Page().URL() })
	trace.recordDocument(address, snapshot)
	png, captureErr := web.CapturePage()
	if captureErr == nil && bytes.HasPrefix(png, []byte{137, 80, 78, 71, 13, 10, 26, 10}) {
		const captureName = "document-inspection.png"
		if os.WriteFile(filepath.Join(output, captureName), png, 0600) == nil {
			evidence.CaptureSucceeded = true
			evidence.Captures = []string{captureName}
		}
	}
	evidence.ElapsedMilliseconds = time.Since(started).Milliseconds()
	evidence.PageEvents = trace.snapshot()
	raw, writeErr := json.MarshalIndent(evidence, "", "  ")
	if writeErr == nil {
		writeErr = originPublicGuardEvidence(raw)
	}
	if writeErr == nil {
		writeErr = os.WriteFile(filepath.Join(output, "public-document-inspection-evidence.json"), raw, 0600)
	}
	if writeErr != nil {
		t.Fatal("safe document inspection evidence write failed")
	}
	t.Log("独立静态文档诊断已记录，未执行播放授权。")
}
