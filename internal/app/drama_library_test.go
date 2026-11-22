package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/vcp"
)

// The same title can be followed and watched independently, including after a cold start.
func TestDramaLibraryPersistsFollowAndResumeSeparately(t *testing.T) {
	path := filepath.Join(t.TempDir(), "theater_library.json")
	drama := &vcp.DramaItem{ID: 42, CloudDramaID: "drama-42", Title: "测试剧", Description: "测试简介", EpisodeCount: 100}
	scope := "test-source"
	now := time.Unix(1400000000, 0)
	store := loadDramaLibrary(path)
	store.toggleFollow(scope, drama, now)
	if rec := store.lookup(scope, drama.ID); rec == nil || !rec.WatchedAt.IsZero() {
		t.Fatal("following should not create a watch event")
	}
	store.checkpoint(scope, drama, 84, 31.625, false, now.Add(time.Minute))
	if err := store.save(); err != nil {
		t.Fatal(err)
	}
	after := loadDramaLibrary(path)
	rec := after.lookup(scope, drama.ID)
	if rec == nil || rec.FollowedAt.IsZero() || rec.WatchedAt.IsZero() || rec.EpisodeIndex != 84 || rec.Second != 31.625 {
		t.Fatalf("history and follow did not survive reload: %+v", rec)
	}
	if rec.Drama.Description != drama.Description {
		t.Fatal("the theater lost its synopsis on cold resume")
	}
	if after.lookup("another-source", drama.ID) != nil {
		t.Fatal("a different source picked up this resume point")
	}
	after.removeHistory(scope, drama.ID)
	rec = after.lookup(scope, drama.ID)
	if rec == nil || rec.FollowedAt.IsZero() || !rec.WatchedAt.IsZero() {
		t.Fatalf("deleting the history affected follow state: %+v", rec)
	}
}

// A later episode page may finish processing a report after the user switches away.
func TestDramaProgressRejectsLateReports(t *testing.T) {
	a := newTestApp()
	first := &vcp.DramaItem{ID: 42, Title: "测试剧", EpisodeCount: 100}
	a.dramaPlayback = dramaPlaybackSession{token: "current", scope: "source", drama: first, episode: 83}
	if a.consumeDramaProgress(dramaPlaybackReport{Token: "old", Sequence: 3, Second: 50}) {
		t.Fatal("accepted a different player session")
	}
	if !a.consumeDramaProgress(dramaPlaybackReport{Token: "current", Sequence: 2, Second: 12.34}) {
		t.Fatal("rejected the active playhead")
	}
	a.consumeDramaProgress(dramaPlaybackReport{Token: "current", Sequence: 1, Second: 9})
	rec := a.dramaLibrary.lookup("source", first.ID)
	if rec == nil || rec.EpisodeIndex != 83 || rec.Second != 12.34 {
		t.Fatalf("late report overwrote the current playhead: %+v", rec)
	}
}

// Only the current player can mark its episode for retry, preserving the saved playhead.
func TestDramaFailureKeepsCurrentEpisodeAndPlayhead(t *testing.T) {
	a := newTestApp()
	a.dramaPlaying = true
	a.dramaPlayback = dramaPlaybackSession{
		token: "current", scope: "source", drama: &vcp.DramaItem{ID: 42},
		episode: 4, resume: 19.375,
	}
	a.failDramaPlayback("earlier")
	if !a.dramaPlaying || a.dramaPlayback.failed {
		t.Fatal("a previous player changed the current episode")
	}
	a.failDramaPlayback("current")
	if a.dramaPlaying || !a.dramaPlayback.failed || a.dramaPlayback.episode != 4 ||
		a.dramaPlayback.resume != 19.375 || a.dramaPlayback.token != "" {
		t.Fatalf("retry lost its episode or position: %+v", a.dramaPlayback)
	}
}

// Selecting a late episode reveals its row even if the drawer was showing an earlier range.
func TestDramaDrawerRevealsPlayingEpisode(t *testing.T) {
	a := newTestApp()
	a.activeEpisodeIndex = 158
	a.revealDramaEpisode()
	if a.dramaEpRangeStart != 80 || a.dramaDrawerScroll.Y < 500 {
		t.Fatalf("late episode row was not revealed: range=%d, offset=%g", a.dramaEpRangeStart, a.dramaDrawerScroll.Y)
	}
}

// Reopening the actual drawer on a short window places the playing episode inside the scroll viewport.
func TestDramaDrawerShowsCurrentRowWhenReopened(t *testing.T) {
	a := newTestApp()
	drama := &vcp.DramaItem{ID: 873915, Title: "长剧测试", EpisodeCount: 160}
	vcp.SaveDrama(drama)
	a.activeDramaID, a.activeDramaTab, a.activeEpisodeIndex = drama.ID, 1, 158
	a.dramaWidescreenMode = true
	a.dramaTheaterExpanded = true
	tester := ui.NewTester(func(c *ui.Context) {
		a.pal = paletteFor(c.Theme())
		ui.Column(c).Fill().Children(func() { a.dramasPage(c) })
	}, 1280, 720)
	tester.Frame()
	if err := tester.Click("展开选集"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	bounds, ok := tester.Find("第 159 集")
	if !ok || bounds.H < 24 || bounds.Y+bounds.H > 720 || a.dramaDrawerScroll.Y == 0 {
		t.Fatalf("the current episode is clipped: %+v; scroll=%f", bounds, a.dramaDrawerScroll.Y)
	}
}
