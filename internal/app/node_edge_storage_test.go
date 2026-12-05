package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestEdgeStorageServer_PutGetEvictAndRejectTraversal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	dir := t.TempDir()
	srv, err := startEdgeStorageServer(ctx, dir, func() int64 { return 10 }) // 10-byte quota to test eviction
	if err != nil {
		t.Fatalf("startEdgeStorageServer: %v", err)
	}
	base := fmt.Sprintf("http://127.0.0.1:%d", srv.Port())

	// 1. Path traversal rejected
	reqBad, _ := http.NewRequest(http.MethodGet, base+"/cache/..%2Fsecret", nil)
	respBad, err := http.DefaultClient.Do(reqBad)
	if err != nil {
		t.Fatalf("bad key request: %v", err)
	}
	_ = respBad.Body.Close()
	if respBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid key, got %d", respBad.StatusCode)
	}

	// 2. Put chunk-1 (6 bytes) & chunk-2 (6 bytes) -> chunk-1 should be evicted to respect 10-byte quota
	p1, _ := http.NewRequest(http.MethodPut, base+"/cache/chunk-1.ts", bytes.NewReader([]byte("123456")))
	r1, err := http.DefaultClient.Do(p1)
	if err != nil || r1.StatusCode != http.StatusCreated {
		t.Fatalf("put chunk-1 failed: %v", err)
	}
	_ = r1.Body.Close()

	p2, _ := http.NewRequest(http.MethodPut, base+"/cache/chunk-2.ts", bytes.NewReader([]byte("abcdef")))
	r2, err := http.DefaultClient.Do(p2)
	if err != nil || r2.StatusCode != http.StatusCreated {
		t.Fatalf("put chunk-2 failed: %v", err)
	}
	_ = r2.Body.Close()

	if _, statErr := os.Stat(filepath.Join(dir, "chunk-1.ts")); !os.IsNotExist(statErr) {
		t.Fatalf("expected chunk-1.ts to be evicted under 10-byte quota")
	}

	// 3. Get chunk-2 and verify real bytesServed increments
	g2, err := http.Get(base + "/cache/chunk-2.ts")
	if err != nil || g2.StatusCode != http.StatusOK {
		t.Fatalf("get chunk-2 failed: %v", err)
	}
	body, _ := io.ReadAll(g2.Body)
	_ = g2.Body.Close()
	if string(body) != "abcdef" || srv.BytesServed() != 6 {
		t.Fatalf("unexpected body=%q or bytesServed=%d", string(body), srv.BytesServed())
	}
}
