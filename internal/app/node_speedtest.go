package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// 默认以广州 BGP 国内近端测速点为准（香港国际带宽波动大，不作为默认测速基准）
	defaultGuangzhouSpeedtestURL = "http://81.71.54.153:18909/api/v1/node/speedtest/upload"
	defaultSpeedtestDuration     = 4 * time.Second
	defaultSpeedtestStreams      = 4
)

// UploadSpeedResult 桌面端节点真实上行带宽测速结果
type UploadSpeedResult struct {
	UploadMbps float64
	TargetURL  string
	Streams    int
	TotalBytes int64
	DurationMs int64
	Grade      string // "excellent", "good", "fair", "low", "failed"
	Advice     string
	Error      string
	PublicIP   string
	MeasuredAt time.Time
}

func parseSpeedtestURLList(raw string) []string {
	parts := strings.Split(raw, ",")
	var out []string
	seen := make(map[string]struct{})
	for _, p := range parts {
		u := strings.TrimSpace(p)
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	return out
}

// FetchNodeSpeedtestTargets 获取测速目标列表（优先环境变量，其次网关 bootstrap 下发，兜底广州 BGP）
func FetchNodeSpeedtestTargets(endpoint string) []string {
	if envURLs := parseSpeedtestURLList(os.Getenv("FLASHMUSIC_SPEEDTEST_URLS")); len(envURLs) > 0 {
		return envURLs
	}

	base := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if base != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/node/bootstrap", nil)
		if err == nil {
			resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
			if err == nil {
				var payload struct {
					SpeedtestURLs []string `json:"speedtestUrls"`
				}
				_ = json.NewDecoder(resp.Body).Decode(&payload)
				_ = resp.Body.Close()
				if urls := parseSpeedtestURLList(strings.Join(payload.SpeedtestURLs, ",")); len(urls) > 0 {
					return urls
				}
			}
		}
	}

	return []string{defaultGuangzhouSpeedtestURL}
}

type timedRandomReader struct {
	chunk    []byte
	offset   int
	deadline time.Time
	ctx      context.Context
	sent     int64
}

func (r *timedRandomReader) Read(p []byte) (int, error) {
	if r.ctx != nil && r.ctx.Err() != nil {
		return 0, io.EOF
	}
	if time.Now().After(r.deadline) {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	n := copy(p, r.chunk[r.offset:])
	r.offset += n
	if r.offset >= len(r.chunk) {
		r.offset = 0
	}
	r.sent += int64(n)
	return n, nil
}

// MeasureNodeUploadSpeed 使用多并发 HTTP POST 流测量到近端测速节点的真实上行吞吐
func MeasureNodeUploadSpeed(ctx context.Context, targets []string, duration time.Duration) UploadSpeedResult {
	if len(targets) == 0 {
		targets = []string{defaultGuangzhouSpeedtestURL}
	}
	if duration <= 0 {
		duration = defaultSpeedtestDuration
	}

	chunk := make([]byte, 64*1024)
	if _, err := rand.Read(chunk); err != nil {
		for i := range chunk {
			chunk[i] = byte(i*31 + 7)
		}
	}

	var lastErr string
	for _, target := range targets {
		res := runMultiStreamUploadTest(ctx, target, defaultSpeedtestStreams, duration, chunk)
		if res.UploadMbps > 0 {
			return res
		}
		if res.Error != "" {
			lastErr = res.Error
		}
	}

	return UploadSpeedResult{
		TargetURL:  targets[0],
		Streams:    defaultSpeedtestStreams,
		Grade:      "failed",
		Advice:     "测速连接失败，请检查网络或稍后重试",
		Error:      lastErr,
		MeasuredAt: time.Now(),
	}
}

func runMultiStreamUploadTest(ctx context.Context, targetURL string, streams int, duration time.Duration, chunk []byte) UploadSpeedResult {
	if ctx == nil {
		ctx = context.Background()
	}
	if streams <= 0 {
		streams = defaultSpeedtestStreams
	}

	testCtx, cancel := context.WithTimeout(ctx, duration+8*time.Second)
	defer cancel()

	client := &http.Client{
		Timeout: duration + 8*time.Second,
		Transport: &http.Transport{
			DisableKeepAlives:     false,
			DisableCompression:    true,
			MaxIdleConnsPerHost:   streams + 2,
			IdleConnTimeout:       15 * time.Second,
			ResponseHeaderTimeout: 6 * time.Second,
		},
	}

	deadline := time.Now().Add(duration)
	startedAt := time.Now()

	var totalServerBytes int64
	var totalClientBytes int64
	var successStreams int32
	var errMu sync.Mutex
	var firstErr string

	var wg sync.WaitGroup
	for i := 0; i < streams; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reader := &timedRandomReader{
				chunk:    chunk,
				deadline: deadline,
				ctx:      testCtx,
			}
			req, err := http.NewRequestWithContext(testCtx, http.MethodPost, targetURL, reader)
			if err != nil {
				errMu.Lock()
				if firstErr == "" {
					firstErr = err.Error()
				}
				errMu.Unlock()
				return
			}
			req.Header.Set("Content-Type", "application/octet-stream")
			resp, err := client.Do(req)
			atomic.AddInt64(&totalClientBytes, reader.sent)
			if err != nil {
				errMu.Lock()
				if firstErr == "" {
					firstErr = err.Error()
				}
				errMu.Unlock()
				return
			}
			var body struct {
				OK    bool  `json:"ok"`
				Bytes int64 `json:"bytes"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&body)
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				atomic.AddInt32(&successStreams, 1)
				if body.Bytes > 0 {
					atomic.AddInt64(&totalServerBytes, body.Bytes)
				}
			} else {
				errMu.Lock()
				if firstErr == "" {
					firstErr = fmt.Sprintf("HTTP %d", resp.StatusCode)
				}
				errMu.Unlock()
			}
		}()
	}
	wg.Wait()

	elapsed := time.Since(startedAt)
	if successStreams == 0 {
		return UploadSpeedResult{
			TargetURL:  targetURL,
			Streams:    streams,
			DurationMs: elapsed.Milliseconds(),
			Grade:      "failed",
			Error:      firstErr,
			MeasuredAt: time.Now(),
		}
	}

	effectiveBytes := totalServerBytes
	if effectiveBytes <= 0 {
		effectiveBytes = totalClientBytes
	}
	sec := math.Max(0.05, elapsed.Seconds())
	mbps := math.Round((float64(effectiveBytes)*8/sec/1e6)*100) / 100

	grade, advice := classifyUploadMbps(mbps)
	return UploadSpeedResult{
		UploadMbps: mbps,
		TargetURL:  targetURL,
		Streams:    streams,
		TotalBytes: effectiveBytes,
		DurationMs: elapsed.Milliseconds(),
		Grade:      grade,
		Advice:     advice,
		MeasuredAt: time.Now(),
	}
}

func classifyUploadMbps(mbps float64) (string, string) {
	switch {
	case mbps >= 20:
		return "excellent", "上行充足，满足多路高清推流"
	case mbps >= 10:
		return "good", "上行良好，可稳定承接常规推流"
	case mbps >= 5:
		return "fair", "上行一般，若接了网线可检查是否被限速在 10M"
	case mbps > 0:
		return "low", "上行偏低（可能走 Wi-Fi 或网线降速），建议插千兆有线"
	default:
		return "failed", "未能测得有效上行带宽"
	}
}
