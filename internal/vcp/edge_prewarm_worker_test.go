package vcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"netease-music-mygo/internal/vcp/identity"
)

func TestEdgePrewarmLiveRoundTrip(t *testing.T) {
	if os.Getenv("FLASHMUSIC_LIVE_PREWARM_TEST") != "1" {
		t.Skip("set FLASHMUSIC_LIVE_PREWARM_TEST=1 to run live HK gateway roundtrip")
	}

	gateway := "http://149.88.82.48:18902"
	id, err := identity.CreateNewIdentity()
	if err != nil {
		t.Fatalf("create identity failed: %v", err)
	}
	cardID := id.Address
	nodeID := "test-desktop-e2e"

	// 1. 签名领单
	req, _ := http.NewRequest(http.MethodGet, gateway+"/api/v1/edge/prewarm-task?cardId="+cardID+"&nodeId="+nodeID+"&maxCount=2", nil)
	attachEdgeAuthHeaders(req, cardID, id, nil)
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("get prewarm-task failed: %v", err)
	}
	defer resp.Body.Close()

	var taskResp edgePrewarmTaskResponse
	if err := json.NewDecoder(resp.Body).Decode(&taskResp); err != nil {
		t.Fatalf("decode taskResp failed: %v", err)
	}
	if taskResp.Code != 0 || len(taskResp.Data.Tasks) == 0 {
		t.Fatalf("unexpected taskResp: code=%d tasks=%d", taskResp.Code, len(taskResp.Data.Tasks))
	}

	task := taskResp.Data.Tasks[0]
	t.Logf("Issued task: seriesId=%s ep=%d vid=%s token=%s title=%s", task.SeriesID, task.EpisodeNumber, task.Vid, task.TaskToken, task.DramaTitle)

	// 2. 本地 L1/L2 解析
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	sr, err := ResolveEdgePrewarmLocalOnly(ctx, task.SeriesID, task.EpisodeNumber, task.Vid)
	if err != nil {
		t.Fatalf("ResolveEdgePrewarmLocalOnly failed: %v", err)
	}

	def := sr.DefaultQuality
	playURL := sr.Streams[def]
	if playURL == "" {
		for k, u := range sr.Streams {
			def = k
			playURL = u
			break
		}
	}
	t.Logf("Resolved locally (%s): def=%s keyLen=%d urlPrefix=%s...", sr.ResolvedTier, def, len(sr.ContentKeyHex), playURL[:min(64, len(playURL))])

	// 3. 签名 + taskToken 交卷给香港网关
	payload := map[string]interface{}{
		"cardId": cardID,
		"nodeId": nodeID,
		"results": []edgePrewarmResultItem{
			{
				SeriesID:      task.SeriesID,
				EpisodeNumber: task.EpisodeNumber,
				Vid:           task.Vid,
				TaskToken:     task.TaskToken,
				PlayUrl:       playURL,
				KeyHex:        sr.ContentKeyHex,
				Codec:         "hevc",
				Definition:    def,
				TTLSeconds:    21600,
			},
		},
	}
	b, _ := json.Marshal(payload)
	postReq, _ := http.NewRequest(http.MethodPost, gateway+"/api/v1/edge/prewarm-result", bytes.NewReader(b))
	postReq.Header.Set("Content-Type", "application/json")
	attachEdgeAuthHeaders(postReq, cardID, id, b)
	postResp, err := (&http.Client{Timeout: 10 * time.Second}).Do(postReq)
	if err != nil {
		t.Fatalf("post prewarm-result failed: %v", err)
	}
	defer postResp.Body.Close()

	var submitOut struct {
		Code int `json:"code"`
		Data struct {
			OK             bool `json:"ok"`
			Accepted       int  `json:"accepted"`
			Rejected       int  `json:"rejected"`
			L1CacheSize    int  `json:"l1CacheSize"`
			L2CacheSize    int  `json:"l2CacheSize"`
			L2UniqueDramas int  `json:"l2UniqueDramas"`
		} `json:"data"`
	}
	if err := json.NewDecoder(postResp.Body).Decode(&submitOut); err != nil {
		t.Fatalf("decode submitOut failed: %v", err)
	}
	t.Logf("Gateway submit response: accepted=%d rejected=%d l1=%d l2=%d dramas=%d",
		submitOut.Data.Accepted, submitOut.Data.Rejected, submitOut.Data.L1CacheSize, submitOut.Data.L2CacheSize, submitOut.Data.L2UniqueDramas)
	if submitOut.Data.Accepted != 1 {
		t.Fatalf("expected accepted=1, got %+v", submitOut)
	}

	// 4. 验证同一 taskToken 重放必须被网关拦截 (rejected=1, accepted=0)
	replayReq, _ := http.NewRequest(http.MethodPost, gateway+"/api/v1/edge/prewarm-result", bytes.NewReader(b))
	replayReq.Header.Set("Content-Type", "application/json")
	attachEdgeAuthHeaders(replayReq, cardID, id, b)
	replayResp, err := (&http.Client{Timeout: 10 * time.Second}).Do(replayReq)
	if err != nil {
		t.Fatalf("replay prewarm-result failed: %v", err)
	}
	defer replayResp.Body.Close()
	var replayOut struct {
		Code int `json:"code"`
		Data struct {
			Accepted int `json:"accepted"`
			Rejected int `json:"rejected"`
		} `json:"data"`
	}
	if err := json.NewDecoder(replayResp.Body).Decode(&replayOut); err != nil {
		t.Fatalf("decode replayOut failed: %v", err)
	}
	t.Logf("Replay test response: accepted=%d rejected=%d", replayOut.Data.Accepted, replayOut.Data.Rejected)
	if replayOut.Data.Accepted != 0 || replayOut.Data.Rejected != 1 {
		t.Fatalf("expected replay rejected=1, got %+v", replayOut)
	}

	// 5. 查询统一身份卡数据库账本
	statsResp, err := http.Get(gateway + "/api/v1/edge/card-stats?cardId=" + cardID)
	if err != nil {
		t.Fatalf("get card-stats failed: %v", err)
	}
	defer statsResp.Body.Close()
	t.Logf("Card-stats status=%d", statsResp.StatusCode)
}
