package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/lyrics"
	"netease-music-mygo/internal/netease"
)

func TestTaskbarPlayerViewIdleAndPlaying(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.pl.SetLyrics(nil)

	tt := ui.NewTester(a.taskbarPlayerView, taskbarPlayerWidthDip, taskbarPlayerHeightDip)
	tt.Frame()
	if _, ok := tt.Find("FlashMusic"); !ok {
		t.Fatalf("expected idle FlashMusic label in taskbar player")
	}
	if _, ok := tt.Find("未在播放"); !ok {
		t.Fatalf("expected idle subtitle in taskbar player")
	}

	a.pl.PlayQueue([]netease.Track{
		{
			ID:       1001,
			Name:     "远山梵唱",
			Artists:  []netease.Artist{{Name: "桑吉拉姆"}},
			Duration: 240000,
		},
	}, 0)
	a.pl.SetLyrics(lyrics.Build("[00:00.00]晨雾散尽看远山苍苍\n[00:15.00]下一句歌词", "", ""))
	tt.Frame()

	if _, ok := tt.Find("远山梵唱 - 桑吉拉姆"); !ok {
		t.Fatalf("expected playing title and artist in taskbar player")
	}
	if _, ok := tt.Find("晨雾散尽看远山苍苍"); !ok {
		t.Fatalf("expected active lyric line in taskbar player")
	}
}
