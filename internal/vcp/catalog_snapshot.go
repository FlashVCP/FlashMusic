package vcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// CatalogSnapshotTTL defines how long a cached page-1 drama catalog snapshot is considered fresh.
const CatalogSnapshotTTL = 15 * time.Minute

const maxCatalogSnapshotEntries = 12

// CatalogCacheEntry stores one cached catalog query response with timestamp.
type CatalogCacheEntry struct {
	Key       string             `json:"key"`
	UpdatedAt time.Time          `json:"updatedAt"`
	Result    AudiencePageResult `json:"result"`
}

// CatalogSnapshotFile represents the persisted catalogs.json structure on disk.
type CatalogSnapshotFile struct {
	Version int                          `json:"version"`
	Entries map[string]CatalogCacheEntry `json:"entries"`
}

var (
	catalogSnapMu              sync.RWMutex
	catalogSnapMem             *CatalogSnapshotFile
	catalogSnapshotDirOverride string
)

func catalogSnapshotPath() string {
	if catalogSnapshotDirOverride != "" {
		return filepath.Join(catalogSnapshotDirOverride, "catalogs.json")
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(cfgDir) == "" {
		cfgDir = "."
	}
	return filepath.Join(cfgDir, "FlashMusic", "catalogs.json")
}

func loadCatalogSnapshotFileLocked() *CatalogSnapshotFile {
	if catalogSnapMem != nil {
		return catalogSnapMem
	}
	f := &CatalogSnapshotFile{
		Version: 1,
		Entries: make(map[string]CatalogCacheEntry),
	}
	data, err := os.ReadFile(catalogSnapshotPath())
	if err == nil {
		var disk CatalogSnapshotFile
		if json.Unmarshal(data, &disk) == nil && disk.Entries != nil {
			f.Entries = disk.Entries
			if disk.Version > 0 {
				f.Version = disk.Version
			}
		}
	}
	catalogSnapMem = f
	return f
}

func cloneAudiencePageResult(src *AudiencePageResult) *AudiencePageResult {
	if src == nil {
		return nil
	}
	cp := *src
	if src.Ranking != nil {
		ranking := *src.Ranking
		cp.Ranking = &ranking
	}
	if len(src.Items) > 0 {
		cp.Items = make([]*DramaItem, 0, len(src.Items))
		for _, it := range src.Items {
			if it == nil {
				continue
			}
			itemCopy := *it
			if len(it.Tags) > 0 {
				itemCopy.Tags = append([]string(nil), it.Tags...)
			}
			if len(it.Episodes) > 0 {
				itemCopy.Episodes = append([]EpisodeItem(nil), it.Episodes...)
			}
			cp.Items = append(cp.Items, &itemCopy)
		}
	}
	return &cp
}

// LoadDramaCatalogSnapshot returns a cached catalog page-1 snapshot and whether it is still within CatalogSnapshotTTL.
func LoadDramaCatalogSnapshot(key string) (*AudiencePageResult, bool, bool) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, false, false
	}

	catalogSnapMu.Lock()
	file := loadCatalogSnapshotFileLocked()
	entry, ok := file.Entries[key]
	catalogSnapMu.Unlock()
	if !ok {
		return nil, false, false
	}
	cloned := cloneAudiencePageResult(&entry.Result)
	if cloned.Ranking == nil {
		for _, it := range cloned.Items {
			SaveDrama(it)
		}
	}
	fresh := !entry.UpdatedAt.IsZero() && time.Since(entry.UpdatedAt) <= CatalogSnapshotTTL
	return cloned, true, fresh
}

// SaveDramaCatalogSnapshot persists a page-1 catalog snapshot atomically to catalogs.json.
func SaveDramaCatalogSnapshot(key string, res *AudiencePageResult) {
	key = strings.TrimSpace(key)
	if key == "" || res == nil {
		return
	}
	snapshotRes := cloneAudiencePageResult(res)
	if snapshotRes.Ranking == nil && len(snapshotRes.Items) > 30 {
		snapshotRes.Items = snapshotRes.Items[:30]
	}

	catalogSnapMu.Lock()
	file := loadCatalogSnapshotFileLocked()
	file.Version = 1
	if file.Entries == nil {
		file.Entries = make(map[string]CatalogCacheEntry)
	}
	file.Entries[key] = CatalogCacheEntry{
		Key:       key,
		UpdatedAt: time.Now().UTC(),
		Result:    *snapshotRes,
	}

	keys := make([]string, 0, len(file.Entries))
	for k, entry := range file.Entries {
		if entry.Result.Ranking == nil {
			keys = append(keys, k)
		}
	}
	if len(keys) > maxCatalogSnapshotEntries {
		sort.Slice(keys, func(i, j int) bool {
			return file.Entries[keys[i]].UpdatedAt.After(file.Entries[keys[j]].UpdatedAt)
		})
		for _, k := range keys[maxCatalogSnapshotEntries:] {
			delete(file.Entries, k)
		}
	}

	defer catalogSnapMu.Unlock()
	raw, err := json.Marshal(file)
	if err != nil {
		return
	}
	path := catalogSnapshotPath()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if os.WriteFile(path+".part", raw, 0o644) == nil {
		_ = os.Rename(path+".part", path)
	}
}
