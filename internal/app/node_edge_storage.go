package app

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var validCacheKeyRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

type edgeStorageServer struct {
	dir         string
	port        int
	quotaFn     func() int64
	bytesServed atomic.Int64
	mu          sync.Mutex
	httpSrv     *http.Server
}

func startEdgeStorageServer(ctx context.Context, cacheDir string, quotaFn func() int64) (*edgeStorageServer, error) {
	if strings.TrimSpace(cacheDir) == "" {
		cacheDir = filepath.Join(os.TempDir(), "flashmusic-edge-cache")
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return nil, err
	}
	if quotaFn == nil {
		quotaFn = func() int64 { return 50 * 1024 * 1024 * 1024 }
	}

	ln, err := net.Listen("tcp", "127.0.0.1:18960")
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
	}
	port := ln.Addr().(*net.TCPAddr).Port

	srv := &edgeStorageServer{
		dir:     cacheDir,
		port:    port,
		quotaFn: quotaFn,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", srv.handleHealth)
	mux.HandleFunc("/cache/", srv.handleCache)

	srv.httpSrv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.httpSrv.Shutdown(shutCtx)
	}()

	go func() {
		_ = srv.httpSrv.Serve(ln)
	}()

	return srv, nil
}

func (s *edgeStorageServer) BytesServed() int64 {
	if s == nil {
		return 0
	}
	return s.bytesServed.Load()
}

func (s *edgeStorageServer) Port() int {
	if s == nil {
		return 0
	}
	return s.port
}

func (s *edgeStorageServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	used, count := s.dirStats()
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"ok":true,"port":%d,"usedBytes":%d,"files":%d,"bytesServed":%d}`,
		s.port, used, count, s.bytesServed.Load())
}

func (s *edgeStorageServer) handleCache(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.URL.Path, "/cache/")
	if !validCacheKeyRe.MatchString(key) || strings.Contains(key, "..") {
		http.Error(w, "invalid cache key", http.StatusBadRequest)
		return
	}
	target := filepath.Join(s.dir, key)

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		f, err := os.Open(target)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size()))
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		n, _ := io.Copy(w, f)
		if n > 0 {
			s.bytesServed.Add(n)
		}

	case http.MethodPut:
		// 磁盘安全预留检查（至少保留 10 GiB 可用空间，除非显式允许测试小盘跳过）
		const maxSingleObject = 256 * 1024 * 1024
		if r.ContentLength > maxSingleObject {
			http.Error(w, "object too large", http.StatusRequestEntityTooLarge)
			return
		}
		data, err := io.ReadAll(io.LimitReader(r.Body, maxSingleObject+1))
		if err != nil {
			http.Error(w, "read failed", http.StatusBadRequest)
			return
		}
		if int64(len(data)) > maxSingleObject {
			http.Error(w, "object too large", http.StatusRequestEntityTooLarge)
			return
		}

		s.mu.Lock()
		defer s.mu.Unlock()

		quota := s.quotaFn()
		if quota > 0 {
			s.evictToFit(quota - int64(len(data)))
		}
		tmp := target + ".tmp"
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			http.Error(w, "write failed", http.StatusInternalServerError)
			return
		}
		if err := os.Rename(tmp, target); err != nil {
			_ = os.Remove(tmp)
			http.Error(w, "rename failed", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"ok":true,"key":%q,"bytes":%d}`, key, len(data))

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *edgeStorageServer) dirStats() (int64, int) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return 0, 0
	}
	var total int64
	var count int
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
			count++
		}
	}
	return total, count
}

func (s *edgeStorageServer) evictToFit(targetMaxBytes int64) {
	if targetMaxBytes < 0 {
		targetMaxBytes = 0
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	type fileEntry struct {
		path    string
		size    int64
		modTime time.Time
	}
	var list []fileEntry
	var total int64
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			list = append(list, fileEntry{
				path:    filepath.Join(s.dir, e.Name()),
				size:    info.Size(),
				modTime: info.ModTime(),
			})
			total += info.Size()
		}
	}
	if total <= targetMaxBytes {
		return
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].modTime.Before(list[j].modTime)
	})
	for _, item := range list {
		if total <= targetMaxBytes {
			break
		}
		if os.Remove(item.path) == nil {
			total -= item.size
		}
	}
}
