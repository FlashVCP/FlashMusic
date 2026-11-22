package app

import "testing"

// Opening rankings must preserve the library search and use its own category.
func TestDramaHallSearchModes(t *testing.T) {
	a := newTestApp()
	a.dramaBoard = "hot"
	a.dramaType = "AI剧"
	a.activeDramaTab = 3
	a.dramaQuery = " 剧名 "
	a.dramaCategory = "都市"
	q := a.currentDramaHallQuery()
	if q.board != "hot" || q.category != "全部" || q.search != "" || q.tag != "" {
		t.Fatalf("wrong board query: %+v", q)
	}
	a.activeDramaTab = 0
	q = a.currentDramaHallQuery()
	if q.board != "" || q.search != "剧名" || q.category != "AI 剧" || q.tag != "都市" || q.extended {
		t.Fatalf("wrong station search: %+v", q)
	}
	a.dramaExtendedSearch = true
	q = a.currentDramaHallQuery()
	if q.board != "" || q.search != "剧名" || q.category != "" || q.tag != "" || !q.extended {
		t.Fatalf("wrong explicit extension search: %+v", q)
	}
}

// The sidebar route uses the theater hall and does not load the unused catalog.
func TestDramaHallRouteSkipsUnusedCatalog(t *testing.T) {
	a := newTestApp()
	a.open(route{page: pageDramas})
	if a.route.page != pageDramas {
		t.Fatalf("unexpected route: %+v", a.route)
	}
	if a.stationCatalog != nil {
		t.Fatal("opening the theater also started the separate Station catalog")
	}
}
