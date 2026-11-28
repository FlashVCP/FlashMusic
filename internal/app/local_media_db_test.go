package app

import (
	"testing"

	"netease-music-mygo/internal/vcp"
)

func TestLocalMediaDBSaveAndQuery(t *testing.T) {
	db := GetLocalMediaDB()
	if db == nil {
		t.Fatal("expected local media db instance")
	}

	// 1. 测试听书批量写入与按索引毫秒级检索
	abItems := []AudiobookItem{
		{BookID: "ab-test-1", Title: "雪中悍刀行", Author: "烽火戏诸侯", Category: "玄幻奇幻", Score: "9.8", Abstract: "江湖儿女情长"},
		{BookID: "ab-test-2", Title: "大奉打更人", Author: "卖报小郎君", Category: "悬疑推理", Score: "9.6", Abstract: "许七安破案"},
	}
	if err := db.SaveAudiobooksBatch(abItems); err != nil {
		t.Fatalf("failed to save audiobooks: %v", err)
	}

	gotAB := db.QueryAudiobooks("玄幻奇幻", "", "hot", "", 10)
	if len(gotAB) == 0 || gotAB[0].Title != "雪中悍刀行" {
		t.Fatalf("unexpected audiobook query result: %+v", gotAB)
	}

	// 2. 测试小说批量写入与检索
	nvItems := []NovelItem{
		{BookID: "nv-test-1", Title: "诡秘之主", Author: "爱潜水的乌贼", Category: "西方奇幻", Score: "9.9", Abstract: "愚者归来"},
	}
	if err := db.SaveNovelsBatch(nvItems); err != nil {
		t.Fatalf("failed to save novels: %v", err)
	}

	gotNV := db.QueryNovels("西方奇幻", "", "hot", "", 10)
	if len(gotNV) == 0 || gotNV[0].Title != "诡秘之主" {
		t.Fatalf("unexpected novel query result: %+v", gotNV)
	}

	// 3. 测试微短剧批量写入与检索
	dramaItems := []*vcp.DramaItem{
		{ID: 1001, Title: "战神归来当赘婿", Category: "战神", PlayCount: 8888888, Tags: []string{"战神", "逆袭", "热血"}},
	}
	if err := db.SaveDramasBatch(dramaItems, "hot", "战神"); err != nil {
		t.Fatalf("failed to save dramas: %v", err)
	}

	gotDrama := db.QueryDramas("战神", "", "hot", "", 10)
	if len(gotDrama) == 0 || gotDrama[0].Title != "战神归来当赘婿" {
		t.Fatalf("unexpected drama query result: %+v", gotDrama)
	}
}
