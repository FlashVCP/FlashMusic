package nodeagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
)

var (
	ErrChecksumMismatch = errors.New("NODE_AGENT_CHECKSUM_MISMATCH")
	ErrPlatformUnsupported = errors.New("NODE_AGENT_PLATFORM_UNSUPPORTED")
)

// AgentReleaseMeta 定义固定版本的 Node Agent 产物元数据
type AgentReleaseMeta struct {
	Version   string
	FileName  string
	SHA256    string
	SizeBytes int64
	URL       string
}

// DefaultReleaseMeta 官方推荐的 Node Agent Windows amd64 规范版本发布元数据
// （在正式发版时由 FlashMate 构建流水线提供真实 SHA256 与下载 CDN URL）
var DefaultReleaseMeta = AgentReleaseMeta{
	Version:   "2.0.0",
	FileName:  "FlashMateNodeAgent.exe",
	SHA256:    "", // 可在配置中动态传入或在构建时注入
	SizeBytes: 0,
	URL:       "",
}

// Downloader 负责 Node Agent 单文件可执行文件的按需下载与 SHA-256 强校验
type Downloader struct {
	client *http.Client
}

func NewDownloader() *Downloader {
	return &Downloader{
		client: &http.Client{},
	}
}

// VerifyExisting 检查目标路径已有的可执行文件是否完整有效
func (d *Downloader) VerifyExisting(targetPath, expectedSHA256 string) (bool, error) {
	info, err := os.Stat(targetPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if info.IsDir() {
		return false, fmt.Errorf("target is a directory: %s", targetPath)
	}

	if expectedSHA256 == "" {
		// 未指定强制 Hash 时，仅存在性检查通过
		return true, nil
	}

	hash, err := fileSHA256(targetPath)
	if err != nil {
		return false, err
	}
	return hash == expectedSHA256, nil
}

// Download 下载 Agent 二进制，流式计算 SHA256，校验通过后原子重命名到目标位置
func (d *Downloader) Download(ctx context.Context, meta AgentReleaseMeta, destDir string, onProgress func(done, total int64)) (string, error) {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		return "", ErrPlatformUnsupported
	}
	if meta.URL == "" {
		return "", errors.New("download URL is empty")
	}

	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return "", fmt.Errorf("failed to create destination dir: %w", err)
	}

	targetPath := filepath.Join(destDir, meta.FileName)

	// 若已存在且 Hash 正确，直接复用
	if ok, _ := d.VerifyExisting(targetPath, meta.SHA256); ok {
		if onProgress != nil && meta.SizeBytes > 0 {
			onProgress(meta.SizeBytes, meta.SizeBytes)
		}
		return targetPath, nil
	}

	tempPath := targetPath + ".downloading"
	_ = os.Remove(tempPath)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, meta.URL, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := d.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download failed with status %d", resp.StatusCode)
	}

	total := resp.ContentLength
	if total <= 0 {
		total = meta.SizeBytes
	}

	file, err := os.OpenFile(tempPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return "", fmt.Errorf("failed to create temp file: %w", err)
	}
	defer func() {
		_ = file.Close()
		_ = os.Remove(tempPath)
	}()

	hasher := sha256.New()
	writer := io.MultiWriter(file, hasher)

	buf := make([]byte, 64*1024)
	var downloaded int64

	for {
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := writer.Write(buf[:n]); wErr != nil {
				return "", fmt.Errorf("failed to write data: %w", wErr)
			}
			downloaded += int64(n)
			if onProgress != nil {
				onProgress(downloaded, total)
			}
		}
		if rErr != nil {
			if errors.Is(rErr, io.EOF) {
				break
			}
			return "", fmt.Errorf("error reading stream: %w", rErr)
		}
	}

	if err := file.Close(); err != nil {
		return "", fmt.Errorf("failed to close temp file: %w", err)
	}

	actualHash := hex.EncodeToString(hasher.Sum(nil))
	if meta.SHA256 != "" && actualHash != meta.SHA256 {
		return "", fmt.Errorf("%w: expected %s, got %s", ErrChecksumMismatch, meta.SHA256, actualHash)
	}

	// 原子替换
	if err := os.Rename(tempPath, targetPath); err != nil {
		return "", fmt.Errorf("failed to finalize executable: %w", err)
	}

	return targetPath, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
