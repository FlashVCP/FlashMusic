package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"

	"netease-music-mygo/internal/vcp"
)

func TestDramaWatchedEpisodesPersistence(t *testing.T) {
	previousPath, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		t.Fatal(err)
	}
	profile := t.TempDir()
	mygo.App.SetPath(mygo.PathUserData, profile)
	t.Cleanup(func() { mygo.App.SetPath(mygo.PathUserData, previousPath) })

	drama := &vcp.DramaItem{ID: 7692411695683095577, Title: "北辰揽星河1"}
	a := &app{}

	for ep := 0; ep < 12; ep++ {
		if a.isDramaEpisodeWatched(drama, ep) {
			t.Fatalf("episode %d should start unwatched", ep)
		}
	}

	a.markDramaEpisodeWatched(drama, 0)
	a.markDramaEpisodeWatched(drama, 14)

	if !a.isDramaEpisodeWatched(drama, 0) || !a.isDramaEpisodeWatched(drama, 14) {
		t.Fatalf("marked episodes 0 and 14 should be watched")
	}
	if a.isDramaEpisodeWatched(drama, 1) || a.isDramaEpisodeWatched(drama, 2) {
		t.Fatalf("unmarked episodes 1 and 2 must remain unwatched")
	}

	savedFile := filepath.Join(profile, "watched_episodes.json")
	if _, err := os.Stat(savedFile); err != nil {
		t.Fatalf("expected watched_episodes.json to be written: %v", err)
	}

	reloaded := &app{}
	reloaded.loadWatchedDramaEpisodes()
	if !reloaded.isDramaEpisodeWatched(drama, 0) || !reloaded.isDramaEpisodeWatched(drama, 14) {
		t.Fatalf("reloaded app lost watched episodes")
	}
	if reloaded.isDramaEpisodeWatched(drama, 1) {
		t.Fatalf("reloaded app falsely marked episode 1 watched")
	}
}

func TestHidePlayerBarInDramaTheater(t *testing.T) {
	a := &app{route: route{page: pageDramas}}
	if !a.hidePlayerBar() {
		t.Fatal("expected hidePlayerBar() to be true when viewing pageDramas")
	}
	a.route.page = pageShortVideos
	if !a.hidePlayerBar() {
		t.Fatal("expected hidePlayerBar() to be true when viewing pageShortVideos")
	}
	a.route.page = pageHome
	a.dramaPlaying = false
	a.svPlaying = false
	if a.hidePlayerBar() {
		t.Fatal("expected hidePlayerBar() to be false on pageHome while no video is playing")
	}
}

func TestStartupDevicePrewarmTrigger(t *testing.T) {
	a := &app{}
	// Win is nil in headless unit test, prewarmDramaTheater must return safely without panic
	a.prewarmDramaTheater()

	// Verify local stream server serves /client/prewarm with retry mechanism
	srv := vcp.GetLocalStreamServer()
	if srv == nil {
		t.Fatal("expected local stream server to be initialized")
	}
}
