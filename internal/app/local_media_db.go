package app

import (
	"database/sql"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	_ "modernc.org/sqlite"

	"netease-music-mygo/internal/vcp"
)

type LocalMediaDB struct {
	db *sql.DB
	mu sync.RWMutex
}

var (
	mediaDBInstance *LocalMediaDB
	mediaDBOnce     sync.Once
)

// GetLocalMediaDB 获取全局单例客户端本地 SQLite 媒体数据库
func GetLocalMediaDB() *LocalMediaDB {
	mediaDBOnce.Do(func() {
		var dbPath string
		if dir, err := mygo.App.Path(mygo.PathUserData); err == nil && dir != "" {
			dbPath = filepath.Join(dir, "media_hub.db")
		} else {
			dbPath = filepath.Join(os.TempDir(), "flashmusic_media_hub.db")
		}
		_ = os.MkdirAll(filepath.Dir(dbPath), 0755)

		db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
		if err != nil {
			log.Printf("FlashMusic: failed to open SQLite media_hub.db: %v", err)
			return
		}
		db.SetMaxOpenConns(1) // SQLite WAL 模式单写者最优

		m := &LocalMediaDB{db: db}
		if err := m.initSchema(); err != nil {
			log.Printf("FlashMusic: init SQLite schema failed: %v", err)
		}
		mediaDBInstance = m
	})
	return mediaDBInstance
}

func (m *LocalMediaDB) initSchema() error {
	schema := `
	-- 智能听书本地表
	CREATE TABLE IF NOT EXISTS t_audiobooks (
		book_id TEXT PRIMARY KEY,
		title TEXT NOT NULL,
		author TEXT,
		category TEXT,
		score REAL DEFAULT 0,
		abstract TEXT,
		cover_url TEXT,
		read_count INTEGER DEFAULT 0,
		listen_count INTEGER DEFAULT 0,
		word_count INTEGER DEFAULT 0,
		is_finished INTEGER DEFAULT 0,
		tags TEXT,
		kind TEXT,
		raw_json TEXT,
		updated_at INTEGER DEFAULT (strftime('%s', 'now'))
	);
	CREATE INDEX IF NOT EXISTS idx_ab_category ON t_audiobooks(category);
	CREATE INDEX IF NOT EXISTS idx_ab_score ON t_audiobooks(score DESC);

	-- 随心小说本地表
	CREATE TABLE IF NOT EXISTS t_novels (
		book_id TEXT PRIMARY KEY,
		title TEXT NOT NULL,
		author TEXT,
		category TEXT,
		score REAL DEFAULT 0,
		abstract TEXT,
		cover_url TEXT,
		word_count INTEGER DEFAULT 0,
		is_finished INTEGER DEFAULT 0,
		tags TEXT,
		raw_json TEXT,
		updated_at INTEGER DEFAULT (strftime('%s', 'now'))
	);
	CREATE INDEX IF NOT EXISTS idx_novel_category ON t_novels(category);
	CREATE INDEX IF NOT EXISTS idx_novel_score ON t_novels(score DESC);

	-- 微短剧场本地表
	CREATE TABLE IF NOT EXISTS t_dramas (
		drama_id INTEGER PRIMARY KEY,
		title TEXT NOT NULL,
		category TEXT,
		tags TEXT,
		play_count INTEGER DEFAULT 0,
		like_count INTEGER DEFAULT 0,
		episode_count INTEGER DEFAULT 0,
		cover_url TEXT,
		board TEXT,
		raw_json TEXT,
		updated_at INTEGER DEFAULT (strftime('%s', 'now'))
	);
	CREATE INDEX IF NOT EXISTS idx_drama_cat ON t_dramas(category);
	CREATE INDEX IF NOT EXISTS idx_drama_board ON t_dramas(board);
	CREATE INDEX IF NOT EXISTS idx_drama_play ON t_dramas(play_count DESC);

	-- 客户端后台同步水位线状态表
	CREATE TABLE IF NOT EXISTS t_sync_state (
		key TEXT PRIMARY KEY,
		val TEXT NOT NULL,
		updated_at INTEGER DEFAULT (strftime('%s', 'now'))
	);
	`
	_, err := m.db.Exec(schema)
	return err
}

// SaveAudiobooksBatch 批量写入智能听书
func (m *LocalMediaDB) SaveAudiobooksBatch(items []AudiobookItem) error {
	if m == nil || m.db == nil || len(items) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO t_audiobooks (
			book_id, title, author, category, score, abstract, cover_url,
			read_count, listen_count, word_count, is_finished, tags, kind, raw_json, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, strftime('%s', 'now'))
		ON CONFLICT(book_id) DO UPDATE SET
			title=excluded.title, author=excluded.author, category=excluded.category,
			score=excluded.score, abstract=excluded.abstract, cover_url=excluded.cover_url,
			read_count=excluded.read_count, listen_count=excluded.listen_count,
			word_count=excluded.word_count, is_finished=excluded.is_finished,
			tags=excluded.tags, kind=excluded.kind, raw_json=excluded.raw_json,
			updated_at=excluded.updated_at
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, it := range items {
		tagsJSON, _ := json.Marshal(it.Tags)
		rawJSON, _ := json.Marshal(it)
		isFin := 0
		if it.IsFinished {
			isFin = 1
		}
		_, _ = stmt.Exec(
			it.BookID, it.Title, it.Author, it.Category, it.Score, it.Abstract, it.CoverURL,
			it.ReadCount, it.ListenCount, it.WordCount, isFin, string(tagsJSON), it.Kind, string(rawJSON),
		)
	}
	return tx.Commit()
}

// QueryAudiobooks 本地毫秒级按分类、子题材、榜单与关键词检索听书
func (m *LocalMediaDB) QueryAudiobooks(category, subTag, rankBoard, query string, limit int) []AudiobookItem {
	if m == nil || m.db == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	sqlStr := "SELECT raw_json FROM t_audiobooks WHERE 1=1"
	var args []interface{}

	if category != "" && category != "全部" && !strings.HasPrefix(category, "📚") {
		sqlStr += " AND (category LIKE ? OR tags LIKE ?)"
		catPattern := "%" + category + "%"
		args = append(args, catPattern, catPattern)
	}
	if subTag != "" && subTag != "全部" {
		sqlStr += " AND (title LIKE ? OR abstract LIKE ? OR tags LIKE ?)"
		subPattern := "%" + subTag + "%"
		args = append(args, subPattern, subPattern, subPattern)
	}
	if query != "" {
		sqlStr += " AND (title LIKE ? OR author LIKE ? OR abstract LIKE ?)"
		pattern := "%" + query + "%"
		args = append(args, pattern, pattern, pattern)
	}

	switch rankBoard {
	case "finished":
		sqlStr += " AND is_finished = 1 ORDER BY score DESC, read_count DESC"
	case "top_rated":
		sqlStr += " ORDER BY score DESC, (read_count + listen_count) DESC"
	case "master", "speed":
		sqlStr += " ORDER BY word_count DESC, score DESC"
	case "hot":
		fallthrough
	default:
		sqlStr += " ORDER BY (read_count + listen_count) DESC, score DESC"
	}

	if limit <= 0 {
		limit = 48
	}
	sqlStr += " LIMIT ?"
	args = append(args, limit)

	rows, err := m.db.Query(sqlStr, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var list []AudiobookItem
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err == nil {
			var it AudiobookItem
			if json.Unmarshal([]byte(raw), &it) == nil {
				list = append(list, it)
			}
		}
	}
	return list
}

// SaveDramasBatch 批量写入微短剧场剧目
func (m *LocalMediaDB) SaveDramasBatch(items []*vcp.DramaItem, board, category string) error {
	if m == nil || m.db == nil || len(items) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO t_dramas (
			drama_id, title, category, tags, play_count, like_count,
			episode_count, cover_url, board, raw_json, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, strftime('%s', 'now'))
		ON CONFLICT(drama_id) DO UPDATE SET
			title=excluded.title, category=excluded.category, tags=excluded.tags,
			play_count=excluded.play_count, like_count=excluded.like_count,
			episode_count=excluded.episode_count, cover_url=excluded.cover_url,
			board=CASE WHEN excluded.board != '' THEN excluded.board ELSE t_dramas.board END,
			raw_json=excluded.raw_json, updated_at=excluded.updated_at
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, it := range items {
		if it == nil {
			continue
		}
		tagsJSON, _ := json.Marshal(it.Tags)
		rawJSON, _ := json.Marshal(it)
		cat := it.Category
		if cat == "" {
			cat = category
		}
		_, _ = stmt.Exec(
			it.ID, it.Title, cat, string(tagsJSON), it.PlayCount, it.LikeCount,
			it.EpisodeCount, it.CoverURL, board, string(rawJSON),
		)
	}
	return tx.Commit()
}

// DeleteDramasByIDs 从本地缓存精确清理已在网关下架或失效的剧目
func (m *LocalMediaDB) DeleteDramasByIDs(ids []int64) error {
	if m == nil || m.db == nil || len(ids) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare("DELETE FROM t_dramas WHERE drama_id = ?")
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, id := range ids {
		if id > 0 {
			_, _ = stmt.Exec(id)
		}
	}
	return tx.Commit()
}

// GetSyncState 读取本地同步状态键值
func (m *LocalMediaDB) GetSyncState(key string) string {
	if m == nil || m.db == nil || key == "" {
		return ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var val string
	if err := m.db.QueryRow("SELECT val FROM t_sync_state WHERE key = ?", key).Scan(&val); err != nil {
		return ""
	}
	return val
}

// SetSyncState 写入本地同步状态键值
func (m *LocalMediaDB) SetSyncState(key, val string) error {
	if m == nil || m.db == nil || key == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	_, err := m.db.Exec(
		"INSERT INTO t_sync_state (key, val, updated_at) VALUES (?, ?, strftime('%s', 'now')) ON CONFLICT(key) DO UPDATE SET val=excluded.val, updated_at=excluded.updated_at",
		key, val,
	)
	return err
}

// QueryDramas 本地毫秒级按分类、流派标签、榜单与搜索词检索微短剧
func (m *LocalMediaDB) QueryDramas(category, tag, board, query string, limit int) []*vcp.DramaItem {
	if m == nil || m.db == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	sqlStr := "SELECT raw_json FROM t_dramas WHERE 1=1"
	var args []interface{}

	if category != "" && category != "全部" {
		sqlStr += " AND (category = ? OR tags LIKE ?)"
		args = append(args, category, "%"+category+"%")
	}
	if tag != "" && tag != "全部" {
		sqlStr += " AND (title LIKE ? OR tags LIKE ?)"
		pattern := "%" + tag + "%"
		args = append(args, pattern, pattern)
	}
	if board != "" {
		sqlStr += " AND (board = ? OR board LIKE ?)"
		args = append(args, board, "%"+board+"%")
	}
	if query != "" {
		sqlStr += " AND (title LIKE ? OR tags LIKE ?)"
		pattern := "%" + query + "%"
		args = append(args, pattern, pattern)
	}

	sqlStr += " ORDER BY play_count DESC, updated_at DESC"
	if limit <= 0 {
		limit = 30
	}
	sqlStr += " LIMIT ?"
	args = append(args, limit)

	rows, err := m.db.Query(sqlStr, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var list []*vcp.DramaItem
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err == nil {
			var it vcp.DramaItem
			if json.Unmarshal([]byte(raw), &it) == nil {
				list = append(list, &it)
			}
		}
	}
	return list
}

// SaveNovelsBatch 批量写入随心小说
func (m *LocalMediaDB) SaveNovelsBatch(items []NovelItem) error {
	if m == nil || m.db == nil || len(items) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO t_novels (
			book_id, title, author, category, score, abstract, cover_url,
			word_count, is_finished, tags, raw_json, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, strftime('%s', 'now'))
		ON CONFLICT(book_id) DO UPDATE SET
			title=excluded.title, author=excluded.author, category=excluded.category,
			score=excluded.score, abstract=excluded.abstract, cover_url=excluded.cover_url,
			word_count=excluded.word_count, is_finished=excluded.is_finished,
			tags=excluded.tags, raw_json=excluded.raw_json, updated_at=excluded.updated_at
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, it := range items {
		tagsJSON, _ := json.Marshal(it.Tags)
		rawJSON, _ := json.Marshal(it)
		isFin := 0
		if it.IsFinished {
			isFin = 1
		}
		_, _ = stmt.Exec(
			it.BookID, it.Title, it.Author, it.Category, it.Score, it.Abstract, it.CoverURL,
			it.WordCount, isFin, string(tagsJSON), string(rawJSON),
		)
	}
	return tx.Commit()
}

// QueryNovels 本地毫秒级按分类、子题材、榜单与关键词检索小说
func (m *LocalMediaDB) QueryNovels(category, subTag, rankBoard, query string, limit int) []NovelItem {
	if m == nil || m.db == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	sqlStr := "SELECT raw_json FROM t_novels WHERE 1=1"
	var args []interface{}

	if category != "" && category != "全部" && !strings.HasPrefix(category, "📚") {
		sqlStr += " AND (category LIKE ? OR tags LIKE ?)"
		catPattern := "%" + category + "%"
		args = append(args, catPattern, catPattern)
	}
	if subTag != "" && subTag != "全部" {
		sqlStr += " AND (title LIKE ? OR abstract LIKE ? OR tags LIKE ?)"
		subPattern := "%" + subTag + "%"
		args = append(args, subPattern, subPattern, subPattern)
	}
	if query != "" {
		sqlStr += " AND (title LIKE ? OR author LIKE ? OR abstract LIKE ?)"
		pattern := "%" + query + "%"
		args = append(args, pattern, pattern, pattern)
	}

	switch rankBoard {
	case "finished":
		sqlStr += " AND is_finished = 1 ORDER BY score DESC, word_count DESC"
	case "top_rated":
		sqlStr += " ORDER BY score DESC, word_count DESC"
	case "speed":
		sqlStr += " ORDER BY word_count DESC, score DESC"
	case "hot":
		fallthrough
	default:
		sqlStr += " ORDER BY score DESC, word_count DESC"
	}

	if limit <= 0 {
		limit = 48
	}
	sqlStr += " LIMIT ?"
	args = append(args, limit)

	rows, err := m.db.Query(sqlStr, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var list []NovelItem
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err == nil {
			var it NovelItem
			if json.Unmarshal([]byte(raw), &it) == nil {
				list = append(list, it)
			}
		}
	}
	return list
}
