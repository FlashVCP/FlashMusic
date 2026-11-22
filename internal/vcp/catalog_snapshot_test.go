package vcp

import (
	"os"
	"testing"
	"time"
)

func TestCatalogSnapshotPersistenceAndTTL(t *testing.T) {
	tmpDir := t.TempDir()
	prevOverride := catalogSnapshotDirOverride
	catalogSnapMu.Lock()
	catalogSnapshotDirOverride = tmpDir
	catalogSnapMem = nil
	catalogSnapMu.Unlock()
	defer func() {
		catalogSnapMu.Lock()
		catalogSnapshotDirOverride = prevOverride
		catalogSnapMem = nil
		catalogSnapMu.Unlock()
	}()

	key := "all|hot|all|"
	if _, ok, _ := LoadDramaCatalogSnapshot(key); ok {
		t.Fatal("expected cache miss on clean snapshot directory")
	}

	sample := &AudiencePageResult{
		Total:      25631,
		Page:       1,
		PageSize:   30,
		TotalPages: 855,
		Items: []*DramaItem{
			{ID: 1001, Title: "逆袭短剧", EpisodeCount: 80},
			{ID: 1002, Title: "古风权谋", EpisodeCount: 60},
		},
	}
	SaveDramaCatalogSnapshot(key, sample)

	// Simulate process cold restart by clearing memory pointer
	catalogSnapMu.Lock()
	catalogSnapMem = nil
	catalogSnapMu.Unlock()

	if _, err := os.Stat(catalogSnapshotPath()); err != nil {
		t.Fatalf("expected catalogs.json persisted to disk: %v", err)
	}

	got, ok, fresh := LoadDramaCatalogSnapshot(key)
	if !ok || !fresh || got == nil || len(got.Items) != 2 || got.Total != 25631 {
		t.Fatalf("expected fresh snapshot load after cold restart, got ok=%v fresh=%v res=%+v", ok, fresh, got)
	}

	// Verify expired entry (>15m TTL) still renders immediately as stale while signaling background refresh
	catalogSnapMu.Lock()
	entry := catalogSnapMem.Entries[key]
	entry.UpdatedAt = time.Now().Add(-(CatalogSnapshotTTL + time.Minute))
	catalogSnapMem.Entries[key] = entry
	catalogSnapMu.Unlock()

	gotStale, okStale, freshStale := LoadDramaCatalogSnapshot(key)
	if !okStale || freshStale || gotStale == nil || len(gotStale.Items) != 2 {
		t.Fatalf("expected stale snapshot usable with fresh=false, got ok=%v fresh=%v", okStale, freshStale)
	}

	// A successful empty result removes the old board after a cold restart too.
	SaveDramaCatalogSnapshot(key, &AudiencePageResult{Page: 1, PageSize: 30})
	catalogSnapMu.Lock()
	catalogSnapMem = nil
	catalogSnapMu.Unlock()
	got, ok, _ = LoadDramaCatalogSnapshot(key)
	if !ok || got.Total != 0 || len(got.Items) != 0 {
		t.Fatalf("empty snapshot did not replace the old board: ok=%v, result=%+v", ok, got)
	}
}
