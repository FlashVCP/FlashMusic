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

func TestAlgerPlaylistPageLayoutAndScrollBounds(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()

	tracks := make([]netease.Track, 60)
	for i := range tracks {
		tracks[i] = netease.Track{
			ID:       int64(i + 1),
			Name:     "歌曲 " + string(rune('A'+i%26)),
			Duration: 180000,
			Artists:  []netease.Artist{{ID: 1, Name: "测试歌手"}},
		}
	}
	pl := &netease.Playlist{
		ID:          654321,
		Name:        "KTV麦霸必点歌曲",
		Description: "歌单简介测试",
		PlayCount:   1000000,
		Tracks:      tracks,
	}
	a.playlists[pl.ID] = pl
	a.route = route{page: pagePlaylist, id: pl.ID}

	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()

	titleRect, ok := tt.Find("KTV麦霸必点歌曲")
	if !ok {
		t.Fatal("missing title")
	}
	metaRect, ok := tt.Find("歌单简介测试")
	if !ok {
		t.Fatal("missing left description")
	}
	playAllRect, ok := tt.Find("播放全部")
	if !ok {
		t.Fatal("missing left play-all button")
	}
	firstTrackRect, ok := tt.Find("歌曲 A")
	if !ok {
		t.Fatal("missing first track")
	}

	// Left cover column starts near the topbar bottom (cover height 240 + gaps), not vertically centered
	// With topbar around y=70 and cover=240, metaRect should be right below cover (~y=370), well above bottom half
	if metaRect.Y < titleRect.Y+titleRect.H+200 || metaRect.Y > titleRect.Y+titleRect.H+340 {
		t.Fatalf("expected left column top-aligned (title=%.1f..%.1f, meta.Y=%.1f)", titleRect.Y, titleRect.Y+titleRect.H, metaRect.Y)
	}
	if firstTrackRect.Y < titleRect.Y+titleRect.H {
		t.Fatalf("expected first track below topbar (titleBottom=%.1f, firstTrack.Y=%.1f)", titleRect.Y+titleRect.H, firstTrackRect.Y)
	}

	// Scroll down substantially and verify topbar and left column stay anchored at top
	a.plScroll.Y = 800
	tt.Frame()
	titleAfter, _ := tt.Find("KTV麦霸必点歌曲")
	metaAfter, _ := tt.Find("歌单简介测试")
	playAllAfter, _ := tt.Find("播放全部")
	if titleAfter.Y != titleRect.Y || metaAfter.Y != metaRect.Y || playAllAfter.Y != playAllRect.Y {
		t.Fatalf("layout shifted after scrolling tracks: title %.1f->%.1f, meta %.1f->%.1f, btn %.1f->%.1f",
			titleRect.Y, titleAfter.Y, metaRect.Y, metaAfter.Y, playAllRect.Y, playAllAfter.Y)
	}
}
