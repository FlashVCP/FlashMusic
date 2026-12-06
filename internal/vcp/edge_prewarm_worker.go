package vcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"netease-music-mygo/internal/vcp/identity"
)

var edgePrewarmSuccessCount atomic.Int64

var (
	lastEdgePrewarmActivityMu sync.RWMutex
	lastEdgePrewarmActivity   string
)

// GetEdgePrewarmSuccessCount 返回桌面端本轮已成功贡献给云端的边缘索引加速次数。
func GetEdgePrewarmSuccessCount() int64 {
	return edgePrewarmSuccessCount.Load()
}

// GetLastEdgePrewarmActivity 返回最近一次边缘预热任务的动态摘要，供桌面端节点工作台展示。
func GetLastEdgePrewarmActivity() string {
	lastEdgePrewarmActivityMu.RLock()
	defer lastEdgePrewarmActivityMu.RUnlock()
	return lastEdgePrewarmActivity
}

func setEdgePrewarmActivity(msg string) {
	lastEdgePrewarmActivityMu.Lock()
	lastEdgePrewarmActivity = msg
	lastEdgePrewarmActivityMu.Unlock()
}

// ReportBadGatewayStream 在客户端检测到网关下发的缓存链接不可播时，异步通知网关双删 L1/L2 缓存并重入 P0。
func ReportBadGatewayStream(seriesID string, episodeNumber int, cardID string) {
	if strings.TrimSpace(seriesID) == "" || episodeNumber <= 0 {
		return
	}
	go func() {
		payload := map[string]interface{}{
			"seriesId":      strings.TrimSpace(seriesID),
			"episodeNumber": episodeNumber,
			"cardId":        strings.TrimSpace(cardID),
		}
		b, _ := json.Marshal(payload)
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://149.88.82.48:18902/api/v1/stream/report-bad", bytes.NewReader(b))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		if resp, err := (&http.Client{Timeout: 4 * time.Second}).Do(req); err == nil {
			resp.Body.Close()
		}
	}()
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
	TaskToken     string `json:"taskToken"`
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
	TaskToken     string   `json:"taskToken,omitempty"`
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

func attachEdgeAuthHeaders(req *http.Request, cardID string, id *identity.Identity, bodyBytes []byte) {
	if id == nil || len(id.PrivateKey) != 32 || len(id.PublicKey) == 0 {
		return
	}
	tsStr := strconv.FormatInt(time.Now().UnixMilli(), 10)
	nonce := fmt.Sprintf("%d-%d", time.Now().UnixNano(), rand.Intn(100000))
	bodySum := sha256.Sum256(bodyBytes)
	msg := fmt.Sprintf("%s:%s:%s:%s", cardID, tsStr, nonce, hex.EncodeToString(bodySum[:]))
	digest := sha256.Sum256([]byte(msg))
	if sig, err := id.SignHash(digest[:]); err == nil && len(sig) >= 64 {
		req.Header.Set("X-Edge-Card", cardID)
		req.Header.Set("X-Edge-PubKey", hex.EncodeToString(id.PublicKey))
		req.Header.Set("X-Edge-Ts", tsStr)
		req.Header.Set("X-Edge-Nonce", nonce)
		req.Header.Set("X-Edge-Sig", hex.EncodeToString(sig[:64]))
	}
}

// RunEdgePrewarmLoop 在桌面端节点开启服务期间，自动向网关领取异步预热任务、平滑解析并交卷入库。
func RunEdgePrewarmLoop(ctx context.Context, cardID string, nodeID string, gatewayBaseURL string, id *identity.Identity) {
	base := strings.TrimRight(strings.TrimSpace(gatewayBaseURL), "/")
	if base == "" {
		base = "http://149.88.82.48:18902"
	}
	if strings.TrimSpace(nodeID) == "" {
		nodeID = "desktop-anon"
	}
	if strings.TrimSpace(cardID) == "" {
		if id != nil && id.Address != "" {
			cardID = id.Address
		} else {
			cardID = nodeID
		}
	}

	client := &http.Client{Timeout: 10 * time.Second}
	log.Printf("[Tier3-Prewarm] 桌面端异步算力节点已接入统一队列: cardId=%s nodeId=%s gateway=%s", cardID, nodeID, base)

	// 启动时同步一次该身份卡今日已入库的真实账本数，避免重开软件归零
	if statsResp, err := client.Get(base + "/api/v1/edge/card-stats?cardId=" + url.QueryEscape(cardID)); err == nil {
		var cs struct {
			Code int `json:"code"`
			Data struct {
				CardStats *struct {
					TodayAccepted int64 `json:"today_accepted"`
				} `json:"cardStats"`
			} `json:"data"`
		}
		if json.NewDecoder(statsResp.Body).Decode(&cs) == nil && cs.Data.CardStats != nil && cs.Data.CardStats.TodayAccepted > 0 {
			edgePrewarmSuccessCount.Store(cs.Data.CardStats.TodayAccepted)
		}
		statsResp.Body.Close()
	}

	consecutiveFailures := 0

	for {
		select {
		case <-ctx.Done():
			log.Printf("[Tier3-Prewarm] 节点服务已停止，退出异步领单协程: cardId=%s", cardID)
			return
		default:
		}

		// 1. 向网关领取一批任务
		taskURL := fmt.Sprintf("%s/api/v1/edge/prewarm-task?cardId=%s&nodeId=%s", base, url.QueryEscape(cardID), url.QueryEscape(nodeID))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, taskURL, nil)
		if err != nil {
			sleepWithContext(ctx, 30*time.Second)
			continue
		}
		attachEdgeAuthHeaders(req, cardID, id, nil)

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
				"cardId":  cardID,
				"nodeId":  nodeID,
				"results": items,
			}
			bodyBytes, _ := json.Marshal(payload)
			submitCtx, submitCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer submitCancel()
			postReq, err := http.NewRequestWithContext(submitCtx, http.MethodPost, base+"/api/v1/edge/prewarm-result", bytes.NewReader(bodyBytes))
			if err == nil {
				postReq.Header.Set("Content-Type", "application/json")
				attachEdgeAuthHeaders(postReq, cardID, id, bodyBytes)
				if postResp, err := client.Do(postReq); err == nil {
					var ack struct {
						Code int `json:"code"`
						Data struct {
							Accepted      int64 `json:"accepted"`
							TodayAccepted int64 `json:"todayAccepted"`
						} `json:"data"`
					}
					_ = json.NewDecoder(postResp.Body).Decode(&ack)
					postResp.Body.Close()
					if ack.Data.TodayAccepted > 0 {
						edgePrewarmSuccessCount.Store(ack.Data.TodayAccepted)
					} else if ack.Data.Accepted > 0 {
						edgePrewarmSuccessCount.Add(ack.Data.Accepted)
					}
					setEdgePrewarmActivity(fmt.Sprintf("%s · 完成 %d 集短剧解析并入库", time.Now().Format("15:04"), len(items)))
					log.Printf("[Tier3-Prewarm] ✅ 已向网关交卷 %d 条预热结果 (今日入库=%d)", len(items), edgePrewarmSuccessCount.Load())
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
						TaskToken:     task.TaskToken,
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
