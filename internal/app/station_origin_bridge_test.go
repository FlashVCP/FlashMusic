package app

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
	"netease-music-mygo/internal/vcp"
)

// The native gate must deny other pages, navigated documents and obsolete generations before I/O.
func TestStationPlaybackBridgeCallerGenerationGuard(t *testing.T) {
	page := new(mygo.Page)
	other := new(mygo.Page)
	gate := stationOriginGate{page: page, url: vcp.OriginPlayerDocument, selector: stationOriginContext{Generation: "7", SessionID: "born-1", AssetVersion: "asset-1", Profile: "full"}, active: true}
	if err := gate.check(page, vcp.OriginPlayerDocument, gate.selector); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		page    *mygo.Page
		url     string
		context stationOriginContext
	}{{other, vcp.OriginPlayerDocument, gate.selector}, {nil, vcp.OriginPlayerDocument, gate.selector}, {page, vcp.OriginPlayerDocument + "?token=x", gate.selector}, {page, vcp.OriginPlayerDocument + "#x", gate.selector}, {page, vcp.OriginPlayerDocument, stationOriginContext{Generation: "6", SessionID: "born-1", AssetVersion: "asset-1", Profile: "full"}}} {
		if err := gate.check(tc.page, tc.url, tc.context); err == nil {
			t.Fatal("untrusted bridge caller accepted")
		}
	}
	gate.active = false
	if err := gate.check(page, vcp.OriginPlayerDocument, gate.selector); err == nil {
		t.Fatal("retired generation accepted")
	}
	service := &stationOriginBridge{}
	if _, err := service.Bootstrap(context.Background()); err == nil {
		t.Fatal("non-MyGo caller accepted")
	}
}

// The production callback must fail closed without native deployment trust, not return a playable capability.
func TestStationPlaybackProductionOriginCallback(t *testing.T) {
	t.Setenv("FLASHMUSIC_ORIGIN_TRUST_FILE", "")
	vm := newStationCatalog()
	if vm.authorizeOrigin == nil {
		t.Fatal("production origin callback missing")
	}
	playback, err := vm.authorizeOrigin(context.Background(), vcp.GuestSessionCredential{}, vcp.OriginSelector{})
	if err == nil || playback != nil {
		t.Fatal("missing deployment trust returned playable capability")
	}
}

// An old Release admitted before remount must not disable or callback into the new generation.
func TestStationPlaybackBridgeReleaseOldGenerationCannotRetireNew(t *testing.T) {
	oldPage, newPage := new(mygo.Page), new(mygo.Page)
	oldSelector := stationOriginContext{Generation: "old", SessionID: "old-session", AssetVersion: "asset-old", Profile: "full"}
	newSelector := stationOriginContext{Generation: "new", SessionID: "new-session", AssetVersion: "asset-new", Profile: "full"}
	oldPlayback := new(vcp.NativeOriginPlayback)
	newPlayback := new(vcp.NativeOriginPlayback)
	bridge := &stationOriginBridge{gate: stationOriginGate{page: oldPage, url: vcp.OriginPlayerDocument, selector: oldSelector, active: true}, playback: oldPlayback}
	admitted, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var oldCallback, newCallback atomic.Int32
	bridge.onRelease = func() { oldCallback.Add(1) }
	go func() {
		defer close(done)
		bridge.mu.Lock()
		err := bridge.gate.check(oldPage, vcp.OriginPlayerDocument, oldSelector)
		p := bridge.playback
		bridge.mu.Unlock()
		if err != nil {
			t.Error("old caller not admitted")
			close(admitted)
			return
		}
		close(admitted)
		<-resume
		if callback := bridge.releaseCallback(p, oldSelector); callback != nil {
			callback()
		}
	}()
	<-admitted
	bridge.mu.Lock()
	bridge.gate = stationOriginGate{page: newPage, url: vcp.OriginPlayerDocument, selector: newSelector, active: true}
	bridge.playback = newPlayback
	bridge.onRelease = func() { newCallback.Add(1) }
	bridge.mu.Unlock()
	close(resume)
	<-done
	bridge.mu.Lock()
	unchanged := bridge.gate.selector == newSelector && bridge.playback == newPlayback && bridge.gate.active
	bridge.mu.Unlock()
	if !unchanged || oldCallback.Load() != 0 || newCallback.Load() != 0 {
		t.Fatal("admitted old release disabled or called back into new generation")
	}
	// Pointer and selector are independent fences, not alternative matches.
	if callback := bridge.releaseCallback(oldPlayback, newSelector); callback != nil {
		t.Fatal("obsolete pointer captured new callback")
	}
	if callback := bridge.releaseCallback(newPlayback, oldSelector); callback != nil {
		t.Fatal("obsolete selector captured new callback")
	}
	if callback := bridge.releaseCallback(newPlayback, newSelector); callback == nil {
		t.Fatal("current release lost callback")
	} else {
		callback()
	}
	bridge.mu.Lock()
	active := bridge.gate.active
	bridge.mu.Unlock()
	if active || oldCallback.Load() != 0 || newCallback.Load() != 1 {
		t.Fatal("current release did not retire its own generation exactly once")
	}
	if callback := bridge.releaseCallback(newPlayback, newSelector); callback != nil {
		t.Fatal("retired gate captured duplicate callback")
	}
}
