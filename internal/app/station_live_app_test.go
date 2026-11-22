package app

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestStationLiveAppCatalogAndPlayback(t *testing.T) {
	if os.Getenv("FLASHMUSIC_STATION_LIVE") != "1" {
		t.Skip("set FLASHMUSIC_STATION_LIVE=1 for the read-only Hong Kong catalog probe")
	}
	t.Setenv("FLASHMUSIC_STATION_OPERATOR_ID", "op-admin-root")

	a := newTestApp()
	a.postUI = func(fn func()) {
		fn()
	}
	a.ensureStationCatalog()
	vm := a.stationCatalog
	if vm == nil {
		t.Fatal("stationCatalog is nil")
	}

	// 1. Wait for initial async loads
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if len(vm.facets.Categories) > 0 && vm.total > 0 && len(vm.items) > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	if len(vm.facets.Categories) == 0 {
		t.Fatalf("facets categories empty, err: %s", vm.facetsErr)
	}
	if vm.total != 577 {
		t.Fatalf("catalog total = %d, want 577, err: %s", vm.total, vm.err)
	}
	if len(vm.items) != 20 {
		t.Fatalf("catalog page 1 items = %d, want 20", len(vm.items))
	}
	t.Logf("1. 基础总览通过: total=%d, categories=%v, items=%d", vm.total, vm.facets.Categories, len(vm.items))

	// 2. 切换分类：漫剧 (273), AI 剧 (175), 真人剧 (129)
	for cat, want := range map[string]int64{"漫剧": 273, "AI 剧": 175, "真人剧": 129} {
		vm.category = cat
		vm.tag = ""
		a.loadStationCatalog(1)
		deadline = time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if !vm.loading && vm.total == want {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if vm.total != want {
			t.Fatalf("分类 [%s] 数量不符: got %d, want %d (err: %s)", cat, vm.total, want, vm.err)
		}
		t.Logf("2. 分类 [%s] 数量精准验证通过: %d 部", cat, vm.total)
	}

	// 3. 题材筛选：搞笑 (5 部)
	vm.category = ""
	vm.tag = "搞笑"
	a.loadStationCatalog(1)
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !vm.loading && vm.total == 5 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if vm.total != 5 {
		t.Fatalf("题材 [搞笑] 数量不符: got %d, want 5 (err: %s)", vm.total, vm.err)
	}
	t.Logf("3. 题材 [搞笑] 筛选验证通过: 共 %d 部", vm.total)
	firstDrama := vm.items[0]
	t.Logf("   首部剧目: 《%s》[%s] 总集数=%d", firstDrama.Title, firstDrama.Category, firstDrama.TotalEpisodes)

	// 4. 选中剧目并加载分集
	a.selectStationDrama(firstDrama)
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !vm.episodesLoading && len(vm.episodes) > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if len(vm.episodes) == 0 {
		t.Fatalf("选集加载失败: episodes is empty, err: %s", vm.episodesErr)
	}
	firstEp := vm.episodes[0]
	t.Logf("4. 选集加载成功: 共加载 %d 集, 首集 ID=%s, Number=%d", len(vm.episodes), firstEp.EpisodeID, firstEp.EpisodeNumber)

	// 5. 游客凭证与准备意图请求
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	guest, err := vm.createGuest(ctx, vm.operatorID)
	if err != nil {
		t.Fatalf("创建游客会话失败: %v", err)
	}
	t.Logf("5. 游客凭证获取成功: operator=%s, token_len=%d", guest.Session.OperatorID, len(guest.Token))

	prep, err := vm.prepareGuest(ctx, vm.operatorID, guest.Token, firstDrama.CloudDramaID, firstEp.EpisodeID, "live-test-action", "h264", false)
	if err != nil {
		t.Fatalf("请求播放准备失败: %v", err)
	}
	if prep == nil || prep.State != "preparing" || !prep.PreparationAuthorized {
		t.Fatalf("准备结果不合规: %+v", prep)
	}
	t.Logf("   播放准备通过: IntentID=%s, State=%s, Authorized=%v", prep.IntentID, prep.State, prep.PreparationAuthorized)
	t.Log("ALL FLASHMUSIC DESKTOP LIVE INTEGRATION VERIFIED SUCCESSFULLY!")
}
