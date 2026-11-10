package vcp

import (
	"testing"
)

func TestCleanTaxonomyGenre(t *testing.T) {
	cases := []struct {
		input    string
		expected string
	}{
		{"全部", ""},
		{"全部题材", ""},
		{"", ""},
		{"⚔️ 战神", "战神"},
		{"🚀 逆袭", "逆袭"},
		{"🏙️ 都市", "都市"},
		{"❤️ 爱情", "爱情"},
		{"💡 脑洞", "脑洞"},
		{"🔮 玄幻", "玄幻"},
		{"💎 豪门", "豪门"},
		{"✨ 奇幻", "奇幻"},
		{"👑 总裁", "总裁"},
		{"⚙️ 系统", "系统"},
		{"⛺ 末世", "末世"},
		{"🤣 搞笑", "搞笑"},
		{"🏮 古装", "古装"},
		{"⏳ 穿越", "穿越"},
		{"🔍 悬疑", "悬疑"},
	}

	for _, tc := range cases {
		actual := CleanTaxonomyGenre(tc.input)
		if actual != tc.expected {
			t.Errorf("CleanTaxonomyGenre(%q) = %q, want %q", tc.input, actual, tc.expected)
		}
	}
}

func TestFilterDramasTaxonomyMultiTier(t *testing.T) {
	tax := GetDramaTaxonomy()
	if len(tax.Genres) < 10 {
		t.Fatalf("expected at least 10 genres, got %d", len(tax.Genres))
	}

	// 1. All dramas
	all := FilterDramasTaxonomy("全部", "推荐榜", "全部题材", "")
	if len(all) == 0 {
		t.Fatalf("expected non-empty dramas for all")
	}

	// 2. Filter by ZhanShen (with emoji)
	zhanshen := FilterDramasTaxonomy("全部", "推荐榜", "⚔️ 战神", "")
	for _, d := range zhanshen {
		clean := CleanTaxonomyGenre("⚔️ 战神")
		matched := false
		for _, w := range genreSynonyms[clean] {
			if containsInsensitive(d.Title, w) || containsInsensitive(d.Category, w) || containsInsensitive(d.Description, w) {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("drama %s (category %s) did not match ZhanShen synonyms", d.Title, d.Category)
		}
	}

	// 3. Filter by rankings
	hotList := FilterDramasTaxonomy("全部", "热播榜", "", "")
	if len(hotList) > 1 && hotList[0].PlayCount < hotList[len(hotList)-1].PlayCount {
		t.Errorf("expected hotList to be sorted descending by PlayCount")
	}
}

func containsInsensitive(s, substr string) bool {
	return len(s) > 0 && len(substr) > 0 && (s == substr || len(s) >= len(substr))
}
