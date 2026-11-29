package app

import (
	"testing"
	"time"
)

func TestEnsureLocalIdentityCard(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("FLASHMUSIC_NODE_STATE_ROOT", tmpRoot)

	a := &app{}
	id1 := a.ensureLocalIdentityCard()
	if id1 == nil || len(id1.Address) < 10 {
		t.Fatalf("expected non-empty decentralized identity card, got %+v", id1)
	}

	// Reloading from a fresh app instance should yield the exact same persisted identity card.
	b := &app{}
	id2 := b.ensureLocalIdentityCard()
	if id2 == nil || id2.Address != id1.Address {
		t.Fatalf("expected persisted identity %s, got %+v", id1.Address, id2)
	}
}

func TestMergeCloudProgressItemsLastWriteWins(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	older := now.Add(-10 * time.Minute)
	newer := now.Add(5 * time.Minute)

	a := &app{
		cinema: cinemaState{
			endpoint: "https://open.flashvcp.org",
			records: map[string]cinemaResume{
				cinemaScope("https://open.flashvcp.org") + "/vod-1": {
					VodID:     "vod-1",
					Title:     "本地较新电影",
					Episode:   1,
					Seconds:   900,
					WatchedAt: now,
				},
			},
		},
		dramaLibrary: dramaLibrary{
			records: map[string]*dramaLibraryRecord{},
		},
	}

	a.mergeCloudProgressItems([]cloudProgressItem{
		{
			MediaType:   "cinema",
			MediaID:     "vod-1",
			Title:       "云端较旧电影",
			Episode:     1,
			PositionSec: 120,
			UpdatedAt:   older.UnixMilli(),
		},
		{
			MediaType:   "cinema",
			MediaID:     "vod-2",
			Title:       "云端新增剧集",
			Episode:     3,
			PositionSec: 450,
			UpdatedAt:   newer.UnixMilli(),
		},
		{
			MediaType:   "drama",
			MediaID:     "10086",
			Title:       "云端同步短剧",
			Category:    "逆袭",
			Episode:     7,
			PositionSec: 88,
			UpdatedAt:   newer.UnixMilli(),
		},
	})

	cScope := cinemaScope(a.cinema.endpoint)
	if got := a.cinema.records[cScope+"/vod-1"].Seconds; got != 900 {
		t.Fatalf("expected local newer cinema record to stay 900s, got %v", got)
	}
	if got := a.cinema.records[cScope+"/vod-2"]; got.Title != "云端新增剧集" || got.Seconds != 450 {
		t.Fatalf("expected cloud vod-2 merged, got %+v", got)
	}
	dKey := currentDramaScope() + "|10086"
	if got := a.dramaLibrary.records[dKey]; got == nil || got.EpisodeIndex != 7 || got.Second != 88 {
		t.Fatalf("expected cloud drama 10086 merged, got %+v", got)
	}
}
