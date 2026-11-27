package vcp

import (
	"testing"
)

func TestCleanMusicTitle(t *testing.T) {
	cases := []struct {
		input    string
		expected string
	}{
		{"晴天", "晴天"},
		{"像晴天像雨天 (电视剧《难哄》影视原声带)", "像晴天像雨天"},
		{"红豆 [Live]", "红豆"},
		{"十年【高音质版】", "十年"},
		{"江南（伴奏）", "江南"},
	}

	for _, c := range cases {
		got := CleanMusicTitle(c.input)
		if got != c.expected {
			t.Errorf("CleanMusicTitle(%q) = %q, want %q", c.input, got, c.expected)
		}
	}
}

func TestRankAndDeduplicateMusicTracks(t *testing.T) {
	tracks := []MusicTrack{
		{TrackID: "1001", Title: "晴天 (伴奏)", Artist: "周杰伦", Album: "叶惠美", DurationMs: 269000},
		{TrackID: "6004065870799659599", Title: "晴天", Artist: "周杰伦", Album: "叶惠美", DurationMs: 269000, CoverURL: "http://cover.jpg"},
		{TrackID: "1002", Title: "晴天", Artist: "周杰伦小公举", Album: "翻唱合辑", DurationMs: 270000},
		{TrackID: "1003", Title: "晴天 (Live现场版)", Artist: "周杰伦", Album: "演唱会", DurationMs: 240000},
		{TrackID: "1004", Title: "晴天 片段铃声", Artist: "周杰伦", DurationMs: 30000},
		{TrackID: "6004065870799659599-dup", Title: "晴天", Artist: "周杰伦", Album: "叶惠美", DurationMs: 269000}, // 重复条目
	}

	ranked := RankAndDeduplicateMusicTracks(tracks, "晴天 周杰伦")
	if len(ranked) == 0 {
		t.Fatalf("expected ranked tracks, got empty")
	}

	// 1. 原唱录音室版本必须排在第一位
	if ranked[0].TrackID != "6004065870799659599" {
		t.Errorf("expected first track to be official original, got TrackID=%s Title=%s Artist=%s",
			ranked[0].TrackID, ranked[0].Title, ranked[0].Artist)
	}

	// 2. 验证去重：不能同时存在两个 周杰伦 - 晴天
	countJayChouSunny := 0
	for _, tr := range ranked {
		if tr.Artist == "周杰伦" && CleanMusicTitle(tr.Title) == "晴天" {
			countJayChouSunny++
		}
	}
	if countJayChouSunny != 1 {
		t.Errorf("expected deduplication to retain exactly 1 Jay Chou Sunny entry, got %d", countJayChouSunny)
	}
}
