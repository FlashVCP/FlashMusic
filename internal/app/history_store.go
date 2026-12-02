package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"netease-music-mygo/internal/netease"
)

type persistentHistory struct {
	Plays []netease.Track `json:"plays"`
	Reads []AudiobookItem `json:"reads"`
}

var historyFileMu sync.Mutex

func recentHistoryPath() (string, error) {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "recent_history.json"), nil
}

// loadRecentHistory loads local historical plays and reads from disk.
func (a *app) loadRecentHistory() {
	path, err := recentHistoryPath()
	if err != nil {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var ph persistentHistory
	if err := json.Unmarshal(data, &ph); err != nil {
		return
	}
	if len(ph.Plays) > 0 && len(a.recentPlayHistory) == 0 {
		a.recentPlayHistory = ph.Plays
	}
	if len(ph.Reads) > 0 && len(a.recentReadingHistory) == 0 {
		a.recentReadingHistory = ph.Reads
	}
}

// saveRecentHistory persists play and read records asynchronously.
func (a *app) saveRecentHistory() {
	plays := make([]netease.Track, len(a.recentPlayHistory))
	copy(plays, a.recentPlayHistory)
	reads := make([]AudiobookItem, len(a.recentReadingHistory))
	copy(reads, a.recentReadingHistory)

	go func() {
		historyFileMu.Lock()
		defer historyFileMu.Unlock()

		path, err := recentHistoryPath()
		if err != nil {
			return
		}
		ph := persistentHistory{
			Plays: plays,
			Reads: reads,
		}
		b, err := json.MarshalIndent(ph, "", "  ")
		if err != nil {
			return
		}
		_ = os.WriteFile(path+".part", b, 0o600)
		_ = os.Rename(path+".part", path)
	}()
	a.scheduleCloudAutoSync()
}

// removeTrackFromHistory removes a single track by ID.
func (a *app) removeTrackFromHistory(id int64) {
	for i, t := range a.recentPlayHistory {
		if t.ID == id {
			a.recentPlayHistory = append(a.recentPlayHistory[:i], a.recentPlayHistory[i+1:]...)
			a.saveRecentHistory()
			if id > 0 {
				a.pushCloudAssetAction("musicHistory", map[string]any{
					"id":        strconv.FormatInt(id, 10),
					"action":    "remove",
					"removed":   true,
					"timestamp": time.Now().UnixMilli(),
				})
			}
			return
		}
	}
}

// removeReadingFromHistory removes a single reading item by BookID.
func (a *app) removeReadingFromHistory(bookID string) {
	for i, b := range a.recentReadingHistory {
		if b.BookID == bookID {
			a.recentReadingHistory = append(a.recentReadingHistory[:i], a.recentReadingHistory[i+1:]...)
			a.saveRecentHistory()
			if bookID != "" {
				a.pushCloudAssetAction("readingHistory", map[string]any{
					"id":        bookID,
					"action":    "remove",
					"removed":   true,
					"timestamp": time.Now().UnixMilli(),
				})
			}
			return
		}
	}
}

// syncCloudRecentPlays fetches the listener's recent plays from NetEase Cloud if logged in.
func (a *app) syncCloudRecentPlays(force bool) {
	if a.profile == nil || a.profile.UserID == 0 {
		return
	}
	if a.syncingHistory && !force {
		return
	}
	a.syncingHistory = true
	go func() {
		plays, err := recentPlays(100)
		a.post(func() {
			a.syncingHistory = false
			if err != nil {
				return
			}
			seen := make(map[int64]bool)
			var merged []netease.Track
			for _, p := range plays {
				if p.Track.ID != 0 && !seen[p.Track.ID] {
					seen[p.Track.ID] = true
					merged = append(merged, p.Track)
				}
			}
			for _, t := range a.recentPlayHistory {
				if t.ID != 0 && !seen[t.ID] {
					seen[t.ID] = true
					merged = append(merged, t)
				}
			}
			if len(merged) > 200 {
				merged = merged[:200]
			}
			a.recentPlayHistory = merged
			a.saveRecentHistory()
		})
	}()
}
