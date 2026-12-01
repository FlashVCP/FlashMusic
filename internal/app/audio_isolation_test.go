package app

import (
	"testing"

	"github.com/egoist/mygo/audio"

	"netease-music-mygo/internal/vcp"
)

func TestStopOtherAudioSources_StrictSingleChannelIsolation(t *testing.T) {
	a := newTestApp()
	music := audio.NewPlayer(&silence{})
	t.Cleanup(func() { music.Close() })
	music.SetVolume(0)
	music.Play()
	a.pl.Attach(music)
	if !a.pl.Playing() {
		t.Fatal("music fixture did not start")
	}

	// 1. 模拟听书、直播、短视频、MTV、影视同时有状态
	a.audiobookPlaying = true
	a.audiobookTrack = &AudiobookPlaybackInfo{BookTitle: "测试有声书"}
	a.live.selected = &biliLiveRoom{RoomID: 1001, Title: "情感夜话直播"}
	a.live.token = "live-1001"
	a.svPlaying = true
	a.mtvPlaying = true
	a.cinema.selected = &vcp.VodItem{}
	a.cinema.token = "cinema-1"
	a.radio.playing = &radioStation{StationUUID: "r-1"}

	// 切到直播 ("live") -> 其余所有通道必须全部清理/暂停
	a.stopOtherAudioSources("live")
	if a.pl.Playing() {
		t.Fatal("music should be paused when live starts")
	}
	if a.audiobookPlaying || a.audiobookTrack != nil {
		t.Fatal("audiobook should be stopped when live starts")
	}
	if a.svPlaying || a.mtvPlaying {
		t.Fatal("short video and mtv should be stopped when live starts")
	}
	if a.cinema.token != "" || a.radio.playing != nil {
		t.Fatal("cinema and radio should be stopped when live starts")
	}
	if a.live.selected == nil || a.live.token == "" {
		t.Fatal("live channel itself must be preserved")
	}

	// 2. 切回听书 ("audiobook") -> 直播必须被清理
	a.stopOtherAudioSources("audiobook")
	if a.live.selected != nil || a.live.token != "" {
		t.Fatal("live must be stopped when audiobook starts")
	}
}

func TestHidePlayerBar_ForLiveCinemaAndDramas(t *testing.T) {
	a := newTestApp()

	// 直播页未点播房间：不隐藏
	a.route = route{page: pageLive}
	if a.hidePlayerBar() {
		t.Fatal("pageLive list without active room should keep player bar")
	}

	// 直播播放中：自动隐藏底部音乐状态条
	a.live.selected = &biliLiveRoom{RoomID: 1001}
	a.live.token = "live-1001"
	if !a.hidePlayerBar() {
		t.Fatal("active live playback must hide bottom music player bar")
	}
	a.live.selected = nil
	a.live.token = ""

	// 影视播放中：自动隐藏底部音乐状态条
	a.route = route{page: pageCinema}
	a.cinema.selected = &vcp.VodItem{}
	a.cinema.token = "cinema-1"
	if !a.hidePlayerBar() {
		t.Fatal("active cinema playback must hide bottom music player bar")
	}
	a.cinema.selected = nil
	a.cinema.token = ""

	// 听书页：保留底栏（展示听书播控）
	a.route = route{page: pageAudiobook}
	if a.hidePlayerBar() {
		t.Fatal("pageAudiobook should show bottom bar")
	}
}
