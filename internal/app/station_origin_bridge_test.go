package app

import (
	"context"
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
