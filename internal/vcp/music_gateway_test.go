package vcp

import (
	"testing"
)

func TestMusicGatewayIntegration(t *testing.T) {
	// 1. 测试榜单
	charts, err := FetchCharts()
	if err != nil {
		t.Fatalf("FetchCharts failed: %v", err)
	}
	if len(charts) == 0 {
		t.Fatalf("expected charts, got empty")
	}
	t.Logf("Fetched %d charts, first: %s (%s)", len(charts), charts[0].Title, charts[0].ID)

	// 2. 测试榜单内歌曲
	tracks, err := FetchChartTracks(charts[0].ID, 1, 5)
	if err != nil {
		t.Fatalf("FetchChartTracks failed: %v", err)
	}
	if len(tracks) == 0 {
		t.Fatalf("expected tracks in chart %s, got empty", charts[0].ID)
	}
	firstTrack := tracks[0]
	t.Logf("First track in chart: %s - %s (trackId=%s)", firstTrack.Title, firstTrack.Artist, firstTrack.TrackID)

	// 3. 测试该歌曲请求服务端 play-intent 专线调度 (自动排除 youtube-audio 等国内不可直连/m4a源)
	intent, err := ResolvePlayIntent(firstTrack.TrackID, firstTrack.Title, firstTrack.Artist, "lossless")
	if err != nil {
		t.Fatalf("ResolvePlayIntent failed: %v", err)
	}
	if intent.URL == "" {
		t.Fatalf("expected stream url in play-intent, got empty")
	}
	t.Logf("Play intent resolved! source=%s br=%d format=%s url=%s", intent.Source, intent.Bitrate, intent.Format, intent.URL[:50])

	// 4. 测试全网搜索
	searchRes, err := SearchMusic("晴天", 1, 3)
	if err != nil {
		t.Fatalf("SearchMusic failed: %v", err)
	}
	if len(searchRes) == 0 {
		t.Fatalf("expected search results for '晴天', got empty")
	}
	t.Logf("Search '晴天' returned %d tracks, first: %s - %s (trackId=%s)", len(searchRes), searchRes[0].Title, searchRes[0].Artist, searchRes[0].TrackID)

	// 5. 测试搜索出的周杰伦晴天 play-intent
	jayIntent, err := ResolvePlayIntent(searchRes[0].TrackID, searchRes[0].Title, searchRes[0].Artist, "lossless")
	if err != nil {
		t.Fatalf("ResolvePlayIntent for Jay Chou failed: %v", err)
	}
	t.Logf("Jay Chou play-intent resolved! source=%s br=%d url=%s", jayIntent.Source, jayIntent.Bitrate, jayIntent.URL[:50])

	// 6. 测试老第三方 ID + 标题歌手 自动倒排解析取流
	legacyIntent, err := ResolvePlayIntent("186016", "晴天", "周杰伦", "lossless")
	if err != nil {
		t.Fatalf("ResolvePlayIntent with legacy id failed: %v", err)
	}
	t.Logf("Legacy ID fallback resolved! source=%s url=%s", legacyIntent.Source, legacyIntent.URL[:50])

	// 7. 测试《当》和《Nocturne No. 20》
	dangIntent, err := ResolvePlayIntent("0", "当", "动力火车", "lossless")
	if err != nil {
		t.Logf("Dang resolution error: %v", err)
	} else {
		t.Logf("Dang resolved: source=%s format=%s url=%s", dangIntent.Source, dangIntent.Format, dangIntent.URL[:50])
	}
}
