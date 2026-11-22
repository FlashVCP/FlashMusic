package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/egoist/mygo"

	"netease-music-mygo/internal/vcp"
)

type dramaLibraryRecord struct {
	Drama        vcp.DramaItem `json:"drama"`
	FollowedAt   time.Time     `json:"followedAt,omitzero"`
	WatchedAt    time.Time     `json:"watchedAt,omitzero"`
	EpisodeIndex int           `json:"episodeIndex"`
	Second       float64       `json:"second"`
	Completed    bool          `json:"completed,omitempty"`
}

type dramaLibrary struct {
	path    string
	records map[string]*dramaLibraryRecord
	dirty   bool
}

func loadDramaLibrary(path string) dramaLibrary {
	library := dramaLibrary{path: path}
	if path != "" {
		if data, err := os.ReadFile(path); err == nil {
			if err := json.Unmarshal(data, &library.records); err != nil {
				library.records = nil
			}
		}
	}
	return library
}

func dramaLibraryPath() string {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "theater_library.json")
}

func currentDramaScope() string {
	return vcp.GetStationEndpoint() + "|" + vcp.StationOperatorID()
}

func dramaRecordKey(scope string, id int64) string {
	return scope + "|" + strconv.FormatInt(id, 10)
}

func (l *dramaLibrary) lookup(scope string, id int64) *dramaLibraryRecord {
	return l.records[dramaRecordKey(scope, id)]
}

func (l *dramaLibrary) update(scope string, drama *vcp.DramaItem) *dramaLibraryRecord {
	if l.records == nil {
		l.records = make(map[string]*dramaLibraryRecord)
	}
	key := dramaRecordKey(scope, drama.ID)
	record := l.records[key]
	if record == nil {
		record = &dramaLibraryRecord{}
		l.records[key] = record
	}
	// Keep enough metadata to show a record after relaunch without storing media URLs.
	record.Drama = vcp.DramaItem{
		ID: drama.ID, CloudDramaID: drama.CloudDramaID, Title: drama.Title,
		CoverURL: drama.CoverURL, Category: drama.Category, Origin: drama.Origin,
		Description: drama.Description, Tags: drama.Tags,
		PlayCount: drama.PlayCount, LikeCount: drama.LikeCount,
		EpisodeCount: max(drama.EpisodeCount, len(drama.Episodes)),
	}
	l.dirty = true
	return record
}

func (l *dramaLibrary) toggleFollow(scope string, drama *vcp.DramaItem, now time.Time) {
	record := l.update(scope, drama)
	if record.FollowedAt.IsZero() {
		record.FollowedAt = now
		return
	}
	record.FollowedAt = time.Time{}
	if record.WatchedAt.IsZero() {
		delete(l.records, dramaRecordKey(scope, drama.ID))
	}
}

func (l *dramaLibrary) checkpoint(scope string, drama *vcp.DramaItem, episode int, second float64, completed bool, now time.Time) {
	record := l.update(scope, drama)
	record.WatchedAt, record.EpisodeIndex, record.Second, record.Completed = now, episode, second, completed
}

func (l *dramaLibrary) removeHistory(scope string, id int64) {
	record := l.lookup(scope, id)
	if record == nil || record.WatchedAt.IsZero() {
		return
	}
	record.WatchedAt, record.EpisodeIndex, record.Second, record.Completed = time.Time{}, 0, 0, false
	l.dirty = true
	if record.FollowedAt.IsZero() {
		delete(l.records, dramaRecordKey(scope, id))
	}
}

func (l *dramaLibrary) save() error {
	if !l.dirty || l.path == "" {
		return nil
	}
	dir := filepath.Dir(l.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "theater-library-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(l.records)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(f.Name(), l.path); err != nil {
		return err
	}
	l.dirty = false
	return nil
}
