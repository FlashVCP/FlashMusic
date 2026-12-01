package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"netease-music-mygo/internal/netease"
)

func TestDesktopLyricViewAndPresets(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()

	tt := ui.NewTester(a.desktopLyricView, 780, 196)
	tt.Frame()
	if _, ok := tt.Find("FlashMusic 桌面歌词"); !ok {
		t.Fatalf("expected idle desktop lyric text")
	}

	// Test font size & highlight color settings
	a.settings.DesktopLyricFontSize = 32
	a.settings.DesktopLyricColor = "#1ED760"
	if got := a.desktopLyricSize(); got != 32 {
		t.Fatalf("expected font size 32, got %v", got)
	}
	if got := a.desktopLyricHighlightColor(); got != ui.RGB(30, 215, 96) {
		t.Fatalf("expected green highlight color, got %+v", got)
	}
}

func TestPlaylistDrawerRenderingAndQueueOps(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	tracks := []netease.Track{
		{ID: 101, Name: "一千年以后", Duration: 220000, Artists: []netease.Artist{{ID: 1, Name: "林俊杰"}}},
		{ID: 102, Name: "旅行的意义", Duration: 245000, Artists: []netease.Artist{{ID: 2, Name: "陈绮贞"}}},
		{ID: 103, Name: "睫毛弯弯", Duration: 210000, Artists: []netease.Artist{{ID: 3, Name: "王心凌"}}},
	}
	a.pl.PlayQueue(tracks, 2)
	a.playlistDrawerOpen = true

	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()

	if _, ok := tt.Find("播放列表"); !ok {
		t.Fatalf("expected playlist drawer title '播放列表'")
	}
	if _, ok := tt.Find("睫毛弯弯"); !ok {
		t.Fatalf("expected active track '睫毛弯弯' in drawer")
	}
	if _, ok := tt.Find("旅行的意义"); !ok {
		t.Fatalf("expected queued track '旅行的意义' in drawer")
	}

	// Test RemoveAt removes target track while preserving current track
	a.pl.RemoveAt(1)
	if len(a.pl.Queue()) != 2 {
		t.Fatalf("expected 2 tracks after RemoveAt(1), got %d", len(a.pl.Queue()))
	}
	if cur := a.pl.Current(); cur == nil || cur.ID != 103 {
		t.Fatalf("expected current track ID 103 preserved, got %+v", cur)
	}

	// Test ClearQueue empties queue
	a.pl.ClearQueue()
	if len(a.pl.Queue()) != 0 || a.pl.Current() != nil {
		t.Fatalf("expected empty queue and nil current after ClearQueue")
	}
}

func TestSidebarIdentityHeaderClick(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()

	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()

	if err := tt.Click("已激活 · 云同步 / 备份"); err != nil {
		t.Fatalf("failed to click identity card row: %v", err)
	}
	if !a.cloudIdentityOpen {
		t.Fatalf("expected cloudIdentityOpen to be true after clicking identity card row")
	}
}
