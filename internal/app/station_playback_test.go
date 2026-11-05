package app

import (
	"context"
	"errors"
	"testing"

	"netease-music-mygo/internal/vcp"
)

type stationPrepareCall struct {
	ctx                                            context.Context
	operator, token, drama, episode, action, codec string
	hevc                                           bool
	answer                                         chan *vcp.GuestPreparationResult
}

func stationPlaybackFixture(t *testing.T) (*app, <-chan stationPrepareCall, <-chan func()) {
	t.Helper()
	a, _, posted := stationCatalogFixture(t)
	vm := a.stationCatalog
	a.selectStationDrama(stationCatalogItems(1, 1)[0])
	vm.episodes = []vcp.StationCatalogEpisodeItem{{EpisodeID: "real-one", EpisodeNumber: 1}, {EpisodeID: "real-two", EpisodeNumber: 2}}
	vm.selectedEpisodeID = "real-one"
	vm.createGuest = func(context.Context, string) (vcp.GuestSessionCredential, error) {
		return vcp.GuestSessionCredential{Token: "test-memory-only", Session: vcp.GuestSessionInfo{OperatorID: "tenant-ui", SessionID: "guest-one", AudienceID: "aud-one"}}, nil
	}
	vm.resolveGuest = func(context.Context, string, string) (vcp.GuestSessionInfo, error) {
		return vcp.GuestSessionInfo{OperatorID: "tenant-ui", SessionID: "guest-one", AudienceID: "aud-one"}, nil
	}
	calls := make(chan stationPrepareCall, 4)
	vm.prepareGuest = func(ctx context.Context, op, token, drama, episode, action, codec string, hevc bool) (*vcp.GuestPreparationResult, error) {
		call := stationPrepareCall{ctx, op, token, drama, episode, action, codec, hevc, make(chan *vcp.GuestPreparationResult, 1)}
		calls <- call
		select {
		case result := <-call.answer:
			return result, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return a, calls, posted
}

func preparationAnswer(call stationPrepareCall) *vcp.GuestPreparationResult {
	number := 1
	if call.episode == "real-two" {
		number = 2
	}
	return &vcp.GuestPreparationResult{OperatorID: call.operator, IntentID: "intent-one", CloudDramaID: call.drama, EpisodeID: call.episode, EpisodeNumber: number, State: "preparing", SelectedCodec: "h264", PreparationAuthorized: true, PlaybackEnabled: false}
}

// Both native play controls now call the real preparation boundary, never open a player on pending.
func TestStationPlaybackButtonsRequestPreparation(t *testing.T) {
	for _, label := range []string{"Station 播放", "Station 舞台播放"} {
		t.Run(label, func(t *testing.T) {
			a, calls, posted := stationPlaybackFixture(t)
			tt := stationTheaterTester(a)
			tt.Frame()
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			call := stationCatalogReceive(t, calls)
			if call.operator != "tenant-ui" || call.drama != "cloud-1-0" || call.episode != "real-one" || call.action == "" || call.codec != "h264" || call.hevc {
				t.Fatal("wrong selected preparation binding")
			}
			call.answer <- preparationAnswer(call)
			stationCatalogReceive(t, posted)()
			if a.stationCatalog.preparation == nil || a.stationCatalog.playbackLoading || a.videoWeb != nil || a.videoWebURL != "" || a.dramaPlaying {
				t.Fatal("pending preparation did not remain pending")
			}
		})
	}
}

// Retry keeps its action, duplicate clicks do not multiply requests, and switching cancels old work.
func TestStationPlaybackRetryAndSelectionCancellation(t *testing.T) {
	a, calls, posted := stationPlaybackFixture(t)
	a.startStationPlayback()
	first := stationCatalogReceive(t, calls)
	a.startStationPlayback()
	if len(calls) != 0 {
		t.Fatal("duplicate click started another request")
	}
	first.answer <- preparationAnswer(first)
	stationCatalogReceive(t, posted)()
	a.startStationPlayback()
	retry := stationCatalogReceive(t, calls)
	if retry.action != first.action {
		t.Fatal("retry replaced action")
	}
	a.selectStationEpisode("real-two")
	if retry.ctx.Err() == nil {
		t.Fatal("selection did not cancel request")
	}
	stationCatalogReceive(t, posted)()
	if a.stationCatalog.preparation != nil || a.stationCatalog.playbackLoading {
		t.Fatal("late old result survived selection")
	}
	a.startStationPlayback()
	second := stationCatalogReceive(t, calls)
	if second.action == first.action || second.episode != "real-two" {
		t.Fatal("selection retained old action/target")
	}
	a.closeStationTheater()
	if second.ctx.Err() == nil {
		t.Fatal("back did not cancel")
	}
	stationCatalogReceive(t, posted)()
	if a.stationCatalog.preparation != nil || a.stationCatalog.selectedID != "" || a.videoWeb != nil {
		t.Fatal("back allowed stale playback state")
	}
}

// Leaving Station through application navigation cancels the pending request, not just its UI result.
func TestStationPlaybackNavigationCancels(t *testing.T) {
	a, calls, posted := stationPlaybackFixture(t)
	a.startStationPlayback()
	call := stationCatalogReceive(t, calls)
	a.show(route{page: pageNodeBoard})
	if call.ctx.Err() == nil {
		t.Fatal("leaving Station retained preparation request")
	}
	stationCatalogReceive(t, posted)()
	if a.stationCatalog.playbackLoading || a.stationCatalog.preparation != nil {
		t.Fatal("navigation retained pending state")
	}
}

// Missing selection and rejected/mismatched responses cannot acquire or imply playback authority.
func TestStationPlaybackDenialsStayClosed(t *testing.T) {
	a, calls, posted := stationPlaybackFixture(t)
	a.stationCatalog.selectedEpisodeID = ""
	a.startStationPlayback()
	if len(calls) != 0 || a.stationCatalog.playbackLoading {
		t.Fatal("unselected metadata triggered preparation")
	}
	a.stationCatalog.selectedEpisodeID = "real-one"
	a.stationCatalog.createGuest = func(context.Context, string) (vcp.GuestSessionCredential, error) {
		return vcp.GuestSessionCredential{}, errors.New("denied")
	}
	a.startStationPlayback()
	stationCatalogReceive(t, posted)()
	if len(calls) != 0 || a.stationCatalog.playbackLoading || a.stationCatalog.preparation != nil {
		t.Fatal("guest failure reached preparation")
	}
	a, calls, posted = stationPlaybackFixture(t)
	a.startStationPlayback()
	call := stationCatalogReceive(t, calls)
	bad := preparationAnswer(call)
	bad.PlaybackEnabled = true
	call.answer <- bad
	stationCatalogReceive(t, posted)()
	if a.stationCatalog.preparation != nil || a.videoWeb != nil || a.dramaPlaying {
		t.Fatal("unsafe response enabled playback")
	}
}
