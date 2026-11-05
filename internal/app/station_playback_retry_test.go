package app

import (
	"context"
	"errors"
	"testing"

	"netease-music-mygo/internal/vcp"
)

// A lost preparation response followed by temporary identity outage must not create a second guest/action.
func TestStationPlaybackTransientVerificationPreservesAction(t *testing.T) {
	a, _, posted := stationPlaybackFixture(t)
	vm := a.stationCatalog
	var tokens, actions []string
	vm.prepareGuest = func(_ context.Context, _, token, _, _, action, _ string, _ bool) (*vcp.GuestPreparationResult, error) {
		tokens = append(tokens, token)
		actions = append(actions, action)
		return nil, errors.New("response lost after acceptance")
	}
	a.startStationPlayback()
	stationCatalogReceive(t, posted)()
	originalToken, originalAction := vm.guest.Token, vm.playbackAction
	vm.resolveGuest = func(context.Context, string, string) (vcp.GuestSessionInfo, error) {
		return vcp.GuestSessionInfo{}, errors.New("temporary outage")
	}
	a.startStationPlayback()
	stationCatalogReceive(t, posted)()
	if vm.guest.Token != originalToken || vm.playbackAction != originalAction || !vm.guestValid || len(actions) != 1 {
		t.Fatal("temporary verification failure discarded stable retry identity")
	}
	vm.resolveGuest = func(context.Context, string, string) (vcp.GuestSessionInfo, error) { return vm.guest.Session, nil }
	a.startStationPlayback()
	stationCatalogReceive(t, posted)()
	if len(actions) != 2 || actions[1] != originalAction || tokens[1] != originalToken {
		t.Fatal("recovered retry changed action/token")
	}
}
