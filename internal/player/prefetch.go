package player

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/source"
	"netease-music-mygo/internal/vcp"
)

const (
	prefetchHeadBytes   = 512 << 10 // 512 KB head slice per adjacent track
	prefetchURLTTL      = 8 * time.Minute
	prefetchMaxIntents  = 32
	prefetchMaxHeads    = 6
	prefetchHeadTimeout = 5 * time.Second
)

type prefetchedIntent struct {
	stream    *netease.Stream
	expiresAt time.Time
	touchedAt time.Time
}

type prefetchedHead struct {
	data      []byte
	totalSize int64
	complete  bool
	expiresAt time.Time
	touchedAt time.Time
}

type prefetchStore struct {
	mu        sync.Mutex
	intents   map[string]prefetchedIntent
	heads     map[string]prefetchedHead
	inFlight  map[string]bool
	winCancel context.CancelFunc
}

func newPrefetchStore() *prefetchStore {
	return &prefetchStore{
		intents:  make(map[string]prefetchedIntent),
		heads:    make(map[string]prefetchedHead),
		inFlight: make(map[string]bool),
	}
}

func prefetchKey(t netease.Track, level string) string {
	if t.ID != 0 {
		return fmt.Sprintf("%d:%s", t.ID, level)
	}
	return fmt.Sprintf("%s|%s:%s", t.Name, t.ArtistNames(), level)
}

func (s *prefetchStore) getIntent(t netease.Track, level string) (*netease.Stream, bool) {
	if s == nil {
		return nil, false
	}
	key := prefetchKey(t, level)
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.intents[key]
	if !ok || now.After(item.expiresAt) || item.stream == nil || item.stream.URL == "" {
		delete(s.intents, key)
		return nil, false
	}
	item.touchedAt = now
	s.intents[key] = item
	cp := *item.stream
	return &cp, true
}

func (s *prefetchStore) putIntent(t netease.Track, level string, st *netease.Stream) {
	if s == nil || st == nil || st.URL == "" {
		return
	}
	key := prefetchKey(t, level)
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.intents) >= prefetchMaxIntents {
		s.evictOldestIntentLocked()
	}
	cp := *st
	s.intents[key] = prefetchedIntent{
		stream:    &cp,
		expiresAt: now.Add(prefetchURLTTL),
		touchedAt: now,
	}
}

func (s *prefetchStore) invalidate(t netease.Track, level string) {
	if s == nil {
		return
	}
	key := prefetchKey(t, level)
	s.mu.Lock()
	delete(s.intents, key)
	delete(s.heads, key)
	s.mu.Unlock()
}

func (s *prefetchStore) hasHead(t netease.Track, level string) bool {
	if s == nil {
		return false
	}
	key := prefetchKey(t, level)
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.heads[key]
	if !ok || now.After(h.expiresAt) || len(h.data) == 0 {
		delete(s.heads, key)
		return false
	}
	return true
}

func (s *prefetchStore) putHead(t netease.Track, level string, data []byte, totalSize int64, complete bool) {
	if s == nil || len(data) == 0 {
		return
	}
	key := prefetchKey(t, level)
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.heads) >= prefetchMaxHeads {
		s.evictOldestHeadLocked()
	}
	buf := make([]byte, len(data))
	copy(buf, data)
	s.heads[key] = prefetchedHead{
		data:      buf,
		totalSize: totalSize,
		complete:  complete,
		expiresAt: now.Add(prefetchURLTTL),
		touchedAt: now,
	}
}

func (s *prefetchStore) takeHead(t netease.Track, level string) ([]byte, int64, bool, bool) {
	if s == nil {
		return nil, 0, false, false
	}
	key := prefetchKey(t, level)
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.heads[key]
	delete(s.heads, key)
	if !ok || now.After(h.expiresAt) || len(h.data) == 0 {
		return nil, 0, false, false
	}
	return h.data, h.totalSize, h.complete, true
}

func (s *prefetchStore) evictOldestIntentLocked() {
	var oldestKey string
	var oldest time.Time
	for k, v := range s.intents {
		if oldestKey == "" || v.touchedAt.Before(oldest) {
			oldestKey = k
			oldest = v.touchedAt
		}
	}
	if oldestKey != "" {
		delete(s.intents, oldestKey)
	}
}

func (s *prefetchStore) evictOldestHeadLocked() {
	var oldestKey string
	var oldest time.Time
	for k, v := range s.heads {
		if oldestKey == "" || v.touchedAt.Before(oldest) {
			oldestKey = k
			oldest = v.touchedAt
		}
	}
	if oldestKey != "" {
		delete(s.heads, oldestKey)
	}
}

func (s *prefetchStore) cancelWindow() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.winCancel != nil {
		s.winCancel()
		s.winCancel = nil
	}
	s.mu.Unlock()
}

type prefetchTask struct {
	track    netease.Track
	wantHead bool
}

func (s *prefetchStore) scheduleWindow(tasks []prefetchTask, level string, cache *Cache) {
	if s == nil || len(tasks) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	if s.winCancel != nil {
		s.winCancel()
	}
	s.winCancel = cancel
	s.mu.Unlock()

	go func() {
		// Brief delay so the active track gets full bandwidth first.
		timer := time.NewTimer(150 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}

		ch := make(chan prefetchTask, len(tasks))
		for _, t := range tasks {
			ch <- t
		}
		close(ch)

		workers := min(2, len(tasks))
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for task := range ch {
					if ctx.Err() != nil {
						return
					}
					s.warmTrack(ctx, task.track, level, task.wantHead, cache)
				}
			}()
		}
		wg.Wait()
	}()
}

func (s *prefetchStore) warmTrack(ctx context.Context, t netease.Track, level string, wantHead bool, cache *Cache) {
	if source.IsLocal(t.ID) || t.DirectStreamURL != "" {
		return
	}
	if cache != nil {
		if dl, _, ok := cache.lookup(t.ID, level); ok {
			dl.Close()
			return
		}
	}

	key := prefetchKey(t, level)
	s.mu.Lock()
	if s.inFlight[key] {
		s.mu.Unlock()
		return
	}
	s.inFlight[key] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.inFlight, key)
		s.mu.Unlock()
	}()

	info, ok := s.getIntent(t, level)
	if !ok {
		trackIDStr := ""
		if t.ID > 0 {
			trackIDStr = fmt.Sprint(t.ID)
		}
		intent, err := vcp.ResolvePlayIntentContext(ctx, trackIDStr, t.Name, t.ArtistNames(), level)
		if (err != nil || intent == nil || intent.URL == "") && level != "standard" && ctx.Err() == nil {
			intent, err = vcp.ResolvePlayIntentContext(ctx, trackIDStr, t.Name, t.ArtistNames(), "standard")
		}
		if err != nil || intent == nil || intent.URL == "" {
			return
		}
		format := intent.Format
		if format == "" {
			format = "mp3"
		}
		info = &netease.Stream{
			URL:     intent.URL,
			Level:   level,
			Type:    format,
			Source:  intent.Source,
			Headers: intent.Headers,
		}
		s.putIntent(t, level, info)
	}

	if !wantHead || ctx.Err() != nil || s.hasHead(t, level) {
		return
	}

	headCtx, cancel := context.WithTimeout(ctx, prefetchHeadTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(headCtx, "GET", info.URL, nil)
	if err != nil {
		return
	}
	req.Header.Set("User-Agent", netease.UserAgent)
	for k, v := range info.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", prefetchHeadBytes-1))

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		return
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, prefetchHeadBytes+1))
	if err != nil && len(data) == 0 {
		return
	}

	var totalSize int64
	complete := false
	if resp.StatusCode == http.StatusPartialContent {
		totalSize = parseContentRangeTotal(resp.Header.Get("Content-Range"))
		if len(data) > prefetchHeadBytes {
			data = data[:prefetchHeadBytes]
		} else if totalSize > 0 && int64(len(data)) >= totalSize {
			complete = true
		}
	} else {
		if resp.ContentLength > 0 {
			totalSize = resp.ContentLength
		}
		if len(data) > prefetchHeadBytes {
			data = data[:prefetchHeadBytes]
		} else {
			complete = true
			if totalSize <= 0 {
				totalSize = int64(len(data))
			}
		}
	}

	if totalSize > 0 && info.Size <= 0 {
		info.Size = totalSize
		s.putIntent(t, level, info)
	}
	s.putHead(t, level, data, totalSize, complete)
}

func parseContentRangeTotal(cr string) int64 {
	slash := strings.LastIndexByte(cr, '/')
	if slash < 0 || slash+1 >= len(cr) {
		return 0
	}
	totalStr := strings.TrimSpace(cr[slash+1:])
	if totalStr == "*" {
		return 0
	}
	n, err := strconv.ParseInt(totalStr, 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}
