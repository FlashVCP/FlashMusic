package app

import (
	"bufio"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

type videoDownloadStatus struct {
	Active   bool
	Done     bool
	Progress int // 0..100
	MB       float64
	Local    string
	Err      string
}

type videoDownloadTask struct {
	cancel   context.CancelFunc
	progress int
	mb       float64
	err      string
}

type videoDownloadManager struct {
	mu    sync.Mutex
	tasks map[string]*videoDownloadTask
	onUI  func()
	onErr func(string)
}

func newVideoDownloadManager(onUI func(), onErr func(string)) *videoDownloadManager {
	return &videoDownloadManager{
		tasks: make(map[string]*videoDownloadTask),
		onUI:  onUI,
		onErr: onErr,
	}
}

var unsafeFileChars = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func sanitizeDownloadKey(key string) string {
	s := unsafeFileChars.ReplaceAllString(strings.TrimSpace(key), "_")
	if s == "" {
		return "video"
	}
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

func videoDownloadsDir() (string, error) {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return "", err
	}
	out := filepath.Join(dir, "video_downloads")
	if err := os.MkdirAll(out, 0o755); err != nil {
		return "", err
	}
	return out, nil
}

// FindLocalVideo returns the local cached file path if already downloaded.
func FindLocalVideo(key string) string {
	if key == "" {
		return ""
	}
	dir, err := videoDownloadsDir()
	if err != nil {
		return ""
	}
	base := sanitizeDownloadKey(key)
	for _, ext := range []string{".mp4", ".ts"} {
		p := filepath.Join(dir, base+ext)
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 10*1024 {
			return p
		}
	}
	return ""
}

func (m *videoDownloadManager) Status(key string) videoDownloadStatus {
	if key == "" {
		return videoDownloadStatus{}
	}
	if local := FindLocalVideo(key); local != "" {
		return videoDownloadStatus{Done: true, Progress: 100, Local: local}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.tasks[key]; ok {
		return videoDownloadStatus{Active: true, Progress: t.progress, MB: t.mb, Err: t.err}
	}
	return videoDownloadStatus{}
}

func (m *videoDownloadManager) Toggle(key, streamURL string) {
	if key == "" || streamURL == "" {
		return
	}
	if FindLocalVideo(key) != "" {
		return
	}
	m.mu.Lock()
	if t, ok := m.tasks[key]; ok {
		t.cancel()
		delete(m.tasks, key)
		m.mu.Unlock()
		if m.onUI != nil {
			m.onUI()
		}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &videoDownloadTask{cancel: cancel}
	m.tasks[key] = t
	m.mu.Unlock()

	if m.onUI != nil {
		m.onUI()
	}

	go func() {
		defer func() {
			m.mu.Lock()
			delete(m.tasks, key)
			m.mu.Unlock()
			if m.onUI != nil {
				m.onUI()
			}
		}()
		err := downloadMediaToDisk(ctx, key, streamURL, func(pct int, mb float64) {
			m.mu.Lock()
			if cur, ok := m.tasks[key]; ok && cur == t && (cur.progress != pct || cur.mb != mb) {
				cur.progress = pct
				cur.mb = mb
				m.mu.Unlock()
				if m.onUI != nil {
					m.onUI()
				}
				return
			}
			m.mu.Unlock()
		})
		if err != nil && ctx.Err() == nil {
			m.mu.Lock()
			t.err = err.Error()
			m.mu.Unlock()
			if m.onErr != nil {
				m.onErr(err.Error())
			}
		}
	}()
}

func newDownloadHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext: (&net.Dialer{
				Timeout:   8 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout:   8 * time.Second,
			ResponseHeaderTimeout: 12 * time.Second,
			TLSClientConfig:       &tls.Config{InsecureSkipVerify: true},
			MaxIdleConnsPerHost:   8,
		},
	}
}

func downloadMediaToDisk(ctx context.Context, key, rawURL string, onProgress func(int, float64)) error {
	dir, err := videoDownloadsDir()
	if err != nil {
		return err
	}
	base := sanitizeDownloadKey(key)
	client := newDownloadHTTPClient()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		resp.Body.Close()
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	isM3U8 := strings.Contains(strings.ToLower(rawURL), ".m3u8") ||
		strings.Contains(ct, "mpegurl") ||
		strings.Contains(ct, "m3u8")

	if isM3U8 {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
		resp.Body.Close()
		if readErr != nil {
			return readErr
		}
		return downloadHLSPlaylist(ctx, client, rawURL, string(body), filepath.Join(dir, base+".ts"), onProgress)
	}

	defer resp.Body.Close()
	finalPath := filepath.Join(dir, base+".mp4")
	partPath := finalPath + ".part"
	fh, err := os.Create(partPath)
	if err != nil {
		return err
	}
	total := resp.ContentLength
	var written int64
	buf := make([]byte, 64*1024)
	lastPct := -1
	lastMB := -1.0
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := fh.Write(buf[:n]); wErr != nil {
				fh.Close()
				_ = os.Remove(partPath)
				return wErr
			}
			written += int64(n)
			mb := float64(int(float64(written)/(1024*1024)*10)) / 10.0
			if total > 0 {
				pct := min(100, int(written*100/total))
				if pct != lastPct && onProgress != nil {
					lastPct = pct
					onProgress(pct, mb)
				}
			} else if mb != lastMB && onProgress != nil {
				lastMB = mb
				onProgress(-1, mb)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			fh.Close()
			_ = os.Remove(partPath)
			return readErr
		}
	}
	if err := fh.Close(); err != nil {
		_ = os.Remove(partPath)
		return err
	}
	_ = os.Remove(finalPath)
	return os.Rename(partPath, finalPath)
}

type hlsSegment struct {
	url    string
	keyURL string
	iv     []byte
	seq    int
}

func downloadHLSPlaylist(ctx context.Context, client *http.Client, baseURL, text, finalPath string, onProgress func(int, float64)) error {
	// Handle Master Playlist
	if strings.Contains(text, "#EXT-X-STREAM-INF") {
		var sub string
		sc := bufio.NewScanner(strings.NewReader(text))
		for sc.Scan() {
			ln := strings.TrimSpace(sc.Text())
			if ln != "" && !strings.HasPrefix(ln, "#") {
				sub = resolveRelativeURL(baseURL, ln)
				break
			}
		}
		if sub != "" {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, sub, nil)
			if err != nil {
				return err
			}
			req.Header.Set("User-Agent", "Mozilla/5.0")
			resp, err := client.Do(req)
			if err != nil {
				return err
			}
			b, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
			resp.Body.Close()
			if err != nil {
				return err
			}
			baseURL = sub
			text = string(b)
		}
	}

	var segs []hlsSegment
	var curKeyURL string
	var curIV []byte
	seq := 0
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		ln := strings.TrimSpace(sc.Text())
		if ln == "" {
			continue
		}
		if strings.HasPrefix(ln, "#EXT-X-MEDIA-SEQUENCE:") {
			fmt.Sscanf(strings.TrimPrefix(ln, "#EXT-X-MEDIA-SEQUENCE:"), "%d", &seq)
			continue
		}
		if strings.HasPrefix(ln, "#EXT-X-KEY:") {
			curKeyURL, curIV = parseHLSKeyLine(baseURL, ln)
			continue
		}
		if strings.HasPrefix(ln, "#") {
			continue
		}
		segs = append(segs, hlsSegment{
			url:    resolveRelativeURL(baseURL, ln),
			keyURL: curKeyURL,
			iv:     curIV,
			seq:    seq,
		})
		seq++
	}
	if len(segs) == 0 {
		return fmt.Errorf("empty m3u8 playlist")
	}

	keyCache := map[string][]byte{}
	var keyMu sync.Mutex
	fetchKey := func(kURL string) ([]byte, error) {
		if kURL == "" {
			return nil, nil
		}
		keyMu.Lock()
		if k, ok := keyCache[kURL]; ok {
			keyMu.Unlock()
			return k, nil
		}
		keyMu.Unlock()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, kURL, nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		k, err := io.ReadAll(io.LimitReader(resp.Body, 64))
		if err != nil || len(k) != 16 {
			return nil, fmt.Errorf("invalid AES-128 key")
		}
		keyMu.Lock()
		keyCache[kURL] = k
		keyMu.Unlock()
		return k, nil
	}

	partPath := finalPath + ".part"
	fh, err := os.Create(partPath)
	if err != nil {
		return err
	}
	defer func() {
		if fh != nil {
			fh.Close()
		}
	}()

	var totalBytes int64
	// Concurrent 4-worker segment fetcher with ordered writer
	const workers = 4
	results := make([]chan []byte, len(segs))
	errCh := make(chan error, len(segs))
	jobCh := make(chan int, len(segs))
	for i := range segs {
		results[i] = make(chan []byte, 1)
		jobCh <- i
	}
	close(jobCh)

	for w := 0; w < workers; w++ {
		go func() {
			for idx := range jobCh {
				if ctx.Err() != nil {
					return
				}
				seg := segs[idx]
				data, err := fetchSegmentWithRetry(ctx, client, seg.url, 2)
				if err != nil {
					errCh <- err
					return
				}
				if seg.keyURL != "" {
					k, kErr := fetchKey(seg.keyURL)
					if kErr != nil {
						errCh <- kErr
						return
					}
					data = decryptAES128CBC(data, k, seg.iv, seg.seq)
				}
				results[idx] <- data
			}
		}()
	}

	for i := range segs {
		select {
		case <-ctx.Done():
			_ = os.Remove(partPath)
			return ctx.Err()
		case err := <-errCh:
			_ = os.Remove(partPath)
			return err
		case data := <-results[i]:
			if _, err := fh.Write(data); err != nil {
				_ = os.Remove(partPath)
				return err
			}
			totalBytes += int64(len(data))
			if onProgress != nil {
				mb := float64(int(float64(totalBytes)/(1024*1024)*10)) / 10.0
				onProgress((i+1)*100/len(segs), mb)
			}
		}
	}
	if err := fh.Close(); err != nil {
		_ = os.Remove(partPath)
		return err
	}
	fh = nil
	_ = os.Remove(finalPath)
	return os.Rename(partPath, finalPath)
}

func fetchSegmentWithRetry(ctx context.Context, client *http.Client, targetURL string, attempts int) ([]byte, error) {
	var lastErr error
	for i := 0; i < attempts; i++ {
		segCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		req, err := http.NewRequestWithContext(segCtx, http.MethodGet, targetURL, nil)
		if err != nil {
			cancel()
			return nil, err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0")
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			lastErr = err
			continue
		}
		b, rErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		cancel()
		if rErr == nil && (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent) && len(b) > 0 {
			return b, nil
		}
		lastErr = fmt.Errorf("segment HTTP %d", resp.StatusCode)
	}
	return nil, lastErr
}

func resolveRelativeURL(baseStr, refStr string) string {
	bu, err1 := url.Parse(baseStr)
	ru, err2 := url.Parse(refStr)
	if err1 != nil || err2 != nil {
		return refStr
	}
	return bu.ResolveReference(ru).String()
}

func parseHLSKeyLine(baseURL, line string) (string, []byte) {
	if !strings.Contains(line, "METHOD=AES-128") {
		return "", nil
	}
	var keyURL string
	if idx := strings.Index(line, `URI="`); idx >= 0 {
		rest := line[idx+5:]
		if end := strings.Index(rest, `"`); end >= 0 {
			keyURL = resolveRelativeURL(baseURL, rest[:end])
		}
	}
	var iv []byte
	if idx := strings.Index(line, "IV=0x"); idx >= 0 {
		rest := line[idx+5:]
		if comma := strings.IndexAny(rest, ", "); comma >= 0 {
			rest = rest[:comma]
		}
		if b, err := hex.DecodeString(strings.TrimSpace(rest)); err == nil && len(b) == 16 {
			iv = b
		}
	}
	return keyURL, iv
}

func decryptAES128CBC(data, key, iv []byte, seq int) []byte {
	if len(data) == 0 || len(data)%aes.BlockSize != 0 || len(key) != 16 {
		return data
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return data
	}
	if len(iv) != 16 {
		iv = make([]byte, 16)
		iv[12] = byte(seq >> 24)
		iv[13] = byte(seq >> 16)
		iv[14] = byte(seq >> 8)
		iv[15] = byte(seq)
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	// PKCS7 unpad
	pad := int(out[len(out)-1])
	if pad > 0 && pad <= aes.BlockSize && pad <= len(out) {
		ok := true
		for i := len(out) - pad; i < len(out); i++ {
			if int(out[i]) != pad {
				ok = false
				break
			}
		}
		if ok {
			return out[:len(out)-pad]
		}
	}
	return out
}
