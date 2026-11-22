package nodeagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDownloaderVerifyExisting(t *testing.T) {
	dl := NewDownloader()
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "FlashMateNodeAgent.exe")

	// 文件不存在
	exists, err := dl.VerifyExisting(filePath, "")
	if err != nil || exists {
		t.Fatalf("expected not exist, got %v, %v", exists, err)
	}

	content := []byte("mock binary content")
	if err := os.WriteFile(filePath, content, 0o700); err != nil {
		t.Fatal(err)
	}

	h := sha256.Sum256(content)
	correctHash := hex.EncodeToString(h[:])

	// Hash 匹配
	exists, err = dl.VerifyExisting(filePath, correctHash)
	if err != nil || !exists {
		t.Fatalf("expected valid existing file, got %v, %v", exists, err)
	}

	// Hash 不匹配
	exists, err = dl.VerifyExisting(filePath, "wrong_hash")
	if err != nil || exists {
		t.Fatalf("expected mismatch, got %v, %v", exists, err)
	}
}

func TestDownloaderDownloadFlow(t *testing.T) {
	mockContent := []byte("test-agent-binary-payload")
	h := sha256.Sum256(mockContent)
	expectedHash := hex.EncodeToString(h[:])

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "25")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(mockContent)
	}))
	defer server.Close()

	dl := NewDownloader()
	tmpDir := t.TempDir()

	meta := AgentReleaseMeta{
		Version:   "2.0.0",
		FileName:  "FlashMateNodeAgent.exe",
		SHA256:    expectedHash,
		SizeBytes: int64(len(mockContent)),
		URL:       server.URL,
	}

	var progressCalled bool
	path, err := dl.Download(context.Background(), meta, tmpDir, func(done, total int64) {
		progressCalled = true
	})
	if err != nil {
		t.Fatalf("download failed: %v", err)
	}
	if !progressCalled {
		t.Fatalf("expected progress callback to be called")
	}

	// 确认下载产物存在且内容正确
	data, err := os.ReadFile(path)
	if err != nil || string(data) != string(mockContent) {
		t.Fatalf("unexpected content in downloaded file: %v", err)
	}
}
