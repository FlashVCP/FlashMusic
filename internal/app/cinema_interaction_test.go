package app

import (
	"testing"

	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/vcp"
)

// Space on the cinema page must not toggle background music attached to the app.
func TestCinemaSpaceLeavesBackgroundMusicAlone(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.route = route{page: pageCinema}
	a.cinema.endpoint = vcp.GetStationEndpoint()
	music := audio.NewPlayer(&silence{})
	t.Cleanup(func() { music.Close() })
	music.SetVolume(0)
	music.Play()
	a.pl.Attach(music)
	if !a.pl.Playing() {
		t.Fatal("music fixture did not start")
	}

	tester := ui.NewTester(a.view, 1200, 800)
	tester.Key(0, ui.KeySpace)
	tester.Frame()
	if !a.pl.Playing() {
		t.Fatal("cinema space changed background music")
	}
}

// The cinema pauses music when video is confirmed, without toggling it back on.
func TestCinemaPausesMusicWhenVideoStarts(t *testing.T) {
	a := newTestApp()
	music := audio.NewPlayer(&silence{})
	t.Cleanup(func() { music.Close() })
	music.SetVolume(0)
	music.Play()
	a.pl.Attach(music)
	a.handleCinemaReport(cinemaReport{Event: "play", Playing: true})
	if !a.pl.Playing() {
		t.Fatal("buffering cinema paused music before it was ready")
	}
	a.handleCinemaReport(cinemaReport{Event: "ready", Ready: true, Playing: true})
	a.handleCinemaReport(cinemaReport{Event: "play", Ready: true, Playing: true})
	if a.pl.Playing() {
		t.Fatal("playing cinema left background music running")
	}
}

// A fullscreen key belongs to its current page and works before the first frame.
func TestCinemaFullscreenReportIsScopedToActivePlayback(t *testing.T) {
	binding := cinemaPlaybackBinding{token: "current", episode: 6, line: 1, paused: true}
	event := cinemaReport{Event: "toggle-fullscreen", Sequence: 1, Seconds: 10}
	if binding.acceptReport("old", 6, 1, event) || !binding.acceptReport("current", 6, 1, event) || !binding.paused {
		t.Fatal("fullscreen command changed the wrong playback or discarded pause")
	}
	event.Event, event.Sequence = "exit-fullscreen", 2
	if !binding.acceptReport("current", 6, 1, event) || binding.acceptReport("current", 6, 1, event) {
		t.Fatal("fullscreen exit was lost or a duplicate was accepted")
	}
	if !binding.acceptReport("current", 6, 1, cinemaReport{Event: "failed", Sequence: 3, Playing: true}) {
		t.Fatal("active failure should be accepted")
	}
	if !binding.acceptReport("current", 6, 1, cinemaReport{Event: "exit-fullscreen", Sequence: 4}) ||
		binding.acceptReport("current", 6, 1, cinemaReport{Event: "toggle-fullscreen", Sequence: 5}) {
		t.Fatal("the failed playback should allow fullscreen exit only")
	}
}

// A playback snapshot saves the exact time only after a frame of the current attempt.
func TestCinemaSnapshotKeepsProgressAcrossLineChanges(t *testing.T) {
	state := cinemaState{
		token: "current", episode: 6, line: 1, position: 25,
		detail:   &vcp.VodItem{ID: "film"},
		records:  make(map[string]cinemaResume),
		playback: cinemaPlaybackBinding{token: "current", episode: 6, line: 1},
	}
	for _, unsafe := range []cinemaProgressSnapshot{
		{Token: "old", Ready: true, Seconds: 90},
		{Token: "current", Seconds: 90},
		{Token: "current", Ready: true, Seeking: true, Seconds: 90},
	} {
		state.applyPlaybackSnapshot(unsafe)
	}
	if state.position != 25 || len(state.records) != 0 {
		t.Fatal("stale or unconfirmed snapshot overwrote progress")
	}
	snapshot := cinemaProgressSnapshot{Token: "current", Ready: true, Seconds: 31.625}
	state.applyPlaybackSnapshot(snapshot)
	if r := state.records[state.resumeKey()]; r.Episode != 6 || r.Seconds != 31.625 || !state.playback.paused {
		t.Fatalf("current snapshot did not save exact progress and pause: %+v", r)
	}
	state.playback.acceptReport("current", 6, 1, cinemaReport{Event: "ended", Ready: true, Sequence: 1})
	state.updatePosition(0)
	state.applyPlaybackSnapshot(snapshot)
	if state.position != 0 {
		t.Fatal("exiting after the end restored a completed time")
	}
}
