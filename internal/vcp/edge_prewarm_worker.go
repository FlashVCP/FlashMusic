package vcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

var edgePrewarmSuccessCount atomic.Int64

// GetEdgePrewarmSuccessCount 返回桌面端本轮已成功贡献给云端的边缘索引加速次数。
func GetEdgePrewarmSuccessCount() int64 {
	return edgePrewarmSuccessCount.Load()
}

type edgePrewarmPolicy struct {
	BatchSize     int `json:"batchSize"`
	IntervalMinMs int `json:"intervalMinMs"`
	IntervalMaxMs int `json:"intervalMaxMs"`
}

type edgePrewarmTask struct {
	SeriesID      string `json:"seriesId"`
	EpisodeNumber int    `json:"episodeNumber"`
	Vid           string `json:"vid"`
	DramaTitle    string `json:"dramaTitle"`
}

type edgePrewarmTaskResponse struct {
	Code int `json:"code"`
	Data struct {
		Policy edgePrewarmPolicy `json:"policy"`
		Tasks  []edgePrewarmTask `json:"tasks"`
	} `json:"data"`
}

type edgePrewarmResultItem struct {
	SeriesID      string   `json:"seriesId"`
	EpisodeNumber int      `json:"episodeNumber"`
	Vid           string   `json:"vid,omitempty"`
	PlayUrl       string   `json:"playUrl"`
	BackupUrls    []string `json:"backupUrls,omitempty"`
	KeyHex        string   `json:"keyHex,omitempty"`
	Codec         string   `json:"codec,omitempty"`
	Definition    string   `json:"definition,omitempty"`
	TTLSeconds    int      `json:"ttlSeconds"`
}

// ResolveEdgePrewarmLocalOnly 仅使用端侧 L1(纯Go V5) -> L2(Native Companion) 本地解析，绝不回退到 L3 云端网格。
func ResolveEdgePrewarmLocalOnly(ctx context.Context, seriesID string, epNum int, vid string) (*StreamResult, error) {
	if vid == "" {
		vid = GetEpisodeVID(seriesID, epNum)
	}
	if vid == "" {
		return nil, fmt.Errorf("missing vid for series %s ep %d", seriesID, epNum)
	}

	device, err := GetOrCreateDeviceIdentity()
	if err != nil || device == nil {
		device = &ClientDeviceIdentity{
			DeviceID: "3427591118174731",
			IID:      "3427591118424587",
		}
	}

	httpClient := &http.Client{Timeout: 8 * time.Second}

	// L1 纯算法快轨
	if sr, err := resolveTier1PreloadV5(ctx, httpClient, device, vid, seriesID, epNum); err == nil && sr != nil && len(sr.Streams) > 0 {
		sr.ResolvedTier = "L1_LOCAL_FAST_V5"
		return sr, nil
	}
	if sr, err := resolveTier1VideoTab(ctx, httpClient, device, vid, seriesID, epNum); err == nil && sr != nil && len(sr.Streams) > 0 {
		sr.ResolvedTier = "L1_LOCAL_FAST_V5"
		return sr, nil
	}
	if sr, err := resolveTier2MultiVideoModel(ctx, httpClient, device, vid, seriesID, epNum); err == nil && sr != nil && len(sr.Streams) > 0 {
		sr.ResolvedTier = "L1_LOCAL_FAST_V5"
		return sr, nil
	}
	if sr, err := resolveTier3SDKVideoModel(ctx, httpClient, device, vid, seriesID, epNum); err == nil && sr != nil && len(sr.Streams) > 0 {
		sr.ResolvedTier = "L1_LOCAL_FAST_V5"
		return sr, nil
	}

	// L2 本地 Native Companion 兜底
	if sr, err := resolveTier0LocalCompanion(ctx, vid, seriesID, epNum); err == nil && sr != nil && len(sr.Streams) > 0 {
		sr.ResolvedTier = "L2_NATIVE_SO"
		return sr, nil
	}

	return nil, fmt.Errorf("local L1/L2 exhausted for series=%s ep=%d", seriesID, epNum)
}

// RunEdgePrewarmLoop 在桌面端节点开启服务期间，自动向网关领取异步预热任务、平滑解析并交卷入库。
func RunEdgePrewarmLoop(ctx context.Context, nodeID string, gatewayBaseURL string) {
	base := strings.TrimRight(strings.TrimSpace(gatewayBaseURL), "/")
	if base == "" {
		base = "http://149.88.82.48:18902"
	}
	if strings.TrimSpace(nodeID) == "" {
		nodeID = "desktop-anon"
	}

	client := &http.Client{Timeout: 10 * time.Second}
	log.Printf("[Tier3-Prewarm] 桌面端异步算力节点已接入领单队列: nodeId=%s gateway=%s", nodeID, base)

	consecutiveFailures := 0

	for {
		select {
		case <-ctx.Done():
			log.Printf("[Tier3-Prewarm] 节点服务已停止，退出异步领单协程: nodeId=%s", nodeID)
			return
		default:
		}

		// 1. 向网关领取一批任务
		taskURL := fmt.Sprintf("%s/api/v1/edge/prewarm-task?nodeId=%s", base, url.QueryEscape(nodeID))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, taskURL, nil)
		if err != nil {
			sleepWithContext(ctx, 30*time.Second)
			continue
		}

		resp, err := client.Do(req)
		if err != nil {
			sleepWithContext(ctx, 20*time.Second)
			continue
		}

		var taskResp edgePrewarmTaskResponse
		decodeErr := json.NewDecoder(resp.Body).Decode(&taskResp)
		resp.Body.Close()

		if decodeErr != nil || taskResp.Code != 0 || len(taskResp.Data.Tasks) == 0 {
			// 队列暂无待预热任务，休眠 30 秒再询
			sleepWithContext(ctx, 30*time.Second)
			continue
		}

		minMs := taskResp.Data.Policy.IntervalMinMs
		maxMs := taskResp.Data.Policy.IntervalMaxMs
		if minMs < 1000 {
			minMs = 2000
		}
		if maxMs < minMs {
			maxMs = minMs + 1500
		}

		var results []edgePrewarmResultItem
		abortedByCooldown := false

		flushResults := func(items []edgePrewarmResultItem) {
			if len(items) == 0 {
				return
			}
			payload := map[string]interface{}{
				"nodeId":  nodeID,
				"results": items,
			}
			bodyBytes, _ := json.Marshal(payload)
			submitCtx, submitCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer submitCancel()
			postReq, err := http.NewRequestWithContext(submitCtx, http.MethodPost, base+"/api/v1/edge/prewarm-result", bytes.NewReader(bodyBytes))
			if err == nil {
				postReq.Header.Set("Content-Type", "application/json")
				if postResp, err := client.Do(postReq); err == nil {
					postResp.Body.Close()
					if postResp.StatusCode >= 200 && postResp.StatusCode < 300 {
						edgePrewarmSuccessCount.Add(int64(len(items)))
					}
					log.Printf("[Tier3-Prewarm] ✅ 已向网关交卷 %d 条预热结果", len(items))
				}
			}
		}

		// 2. 平滑串行消化该批任务
		for idx, task := range taskResp.Data.Tasks {
			select {
			case <-ctx.Done():
				flushResults(results)
				return
			default:
			}

			resCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			sr, err := ResolveEdgePrewarmLocalOnly(resCtx, task.SeriesID, task.EpisodeNumber, task.Vid)
			cancel()

			if err == nil && sr != nil && len(sr.Streams) > 0 {
				consecutiveFailures = 0
				def := sr.DefaultQuality
				playURL := sr.Streams[def]
				if playURL == "" {
					for k, u := range sr.Streams {
						def = k
						playURL = u
						break
					}
				}
				codec := "hevc"
				if sr.Codecs != nil && strings.Contains(strings.ToLower(sr.Codecs[def]), "264") {
					codec = "h264"
				}
				var backups []string
				if sr.BackupURLs != nil {
					backups = sr.BackupURLs[def]
				}

				if playURL != "" {
					results = append(results, edgePrewarmResultItem{
						SeriesID:      task.SeriesID,
						EpisodeNumber: task.EpisodeNumber,
						Vid:           task.Vid,
						PlayUrl:       playURL,
						BackupUrls:    backups,
						KeyHex:        sr.ContentKeyHex,
						Codec:         codec,
						Definition:    def,
						TTLSeconds:    21600,
					})
				}
			} else {
				consecutiveFailures++
				if consecutiveFailures >= 3 {
					log.Printf("[Tier3-Prewarm] ⚠️ 连续 3 次上游解析失败，主动冷却 2 分钟保护家庭 IP")
					abortedByCooldown = true
					break
				}
			}

			// 任务间平滑休眠 (2~3.5s)，最后一条不用额外等待
			if idx < len(taskResp.Data.Tasks)-1 {
				jitter := minMs + rand.Intn(maxMs-minMs+1)
				sleepWithContext(ctx, time.Duration(jitter)*time.Millisecond)
			}
		}

		// 3. 交卷给香港网关入库
		flushResults(results)

		if abortedByCooldown {
			consecutiveFailures = 0
			sleepWithContext(ctx, 2*time.Minute)
		} else {
			sleepWithContext(ctx, 5*time.Second)
		}
	}
}

func sleepWithContext(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
