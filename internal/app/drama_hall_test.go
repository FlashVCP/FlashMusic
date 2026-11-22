package app

import (
	"context"
	"testing"

	"netease-music-mygo/internal/vcp"
)

// Searching the station leaves the ranking mode until the keyword is cleared.
func TestDramaHallSearchModes(t *testing.T) {
	a := newTestApp()
	a.dramaBoard = "hot"
	a.dramaType = "AI剧"
	q := a.currentDramaHallQuery()
	if q.board != "hot" || q.category != "AI剧" {
		t.Fatalf("wrong board query: %+v", q)
	}
	a.dramaQuery = " 剧名 "
	a.dramaCategory = "都市"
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

// Extended search can return desktop library entries with no external provider.
func TestDramaHallLibrarySearch(t *testing.T) {
	drama := &vcp.DramaItem{ID: 804553, Title: "Library search fixture 804553"}
	vcp.SaveDrama(drama)
	a := newTestApp()
	items, err := a.searchDramaLibrary(context.Background(), "fixture 804553")
	if err != nil || len(items) != 1 || items[0].ID != drama.ID {
		t.Fatalf("library search returned %v, error %v", items, err)
	}
}
