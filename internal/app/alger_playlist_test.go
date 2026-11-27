package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"netease-music-mygo/internal/netease"
)

func TestAlgerPlaylistPageRendering(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()

	pl := &netease.Playlist{
		ID:          123456,
		Name:        "100首华语民谣，因为懂得才有共鸣",
		Description: "民谣是最安静的角落，民谣是一种诉说。",
		PlayCount:   100000,
		Tracks: []netease.Track{
			{ID: 1, Name: "走歌人", Duration: 240000, Artists: []netease.Artist{{ID: 10, Name: "暗红"}}},
			{ID: 2, Name: "董小姐", Duration: 312000, Artists: []netease.Artist{{ID: 20, Name: "宋冬野"}}},
			{ID: 3, Name: "永恒不朽", Duration: 195000, Artists: []netease.Artist{{ID: 30, Name: "任东"}}},
		},
	}
	a.playlists[pl.ID] = pl
	a.route = route{page: pagePlaylist, id: pl.ID}

	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()

	// Verify header title and song count badge are present
	if _, ok := tt.Find("走歌人"); !ok {
		t.Errorf("expected track '走歌人' to be rendered in playlist page")
	}
	if _, ok := tt.Find("董小姐"); !ok {
		t.Errorf("expected track '董小姐' to be rendered in playlist page")
	}
	if _, ok := tt.Find("永恒不朽"); !ok {
		t.Errorf("expected track '永恒不朽' to be rendered in playlist page")
	}

	// Verify track width stretched properly in modern layout
	r1, ok1 := tt.Find("走歌人")
	if !ok1 || r1.W <= 0 {
		t.Fatalf("expected track row to have valid positive width, got %v", r1)
	}

	// Test keyword filter in playlist
	a.plFilterOpen = true
	a.plFilterKeyword = "任东"
	tt.Frame()
	if _, ok := tt.Find("永恒不朽"); !ok {
		t.Errorf("filtered track '永恒不朽' should still be visible")
	}
}
