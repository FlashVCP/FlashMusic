package vcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"netease-music-mygo/internal/vcp/identity"
)

type patrolLeaseItem struct {
	CloudDramaID string `json:"cloudDramaId"`
	Platform     string `json:"platform"`
	OriginID     string `json:"originId"`
}

type patrolReportItem struct {
	CloudDramaID string `json:"cloudDramaId"`
	Platform     string `json:"platform"`
	Status       string `json:"status"`
}

// RunEdgePatrolLoop 在桌面端节点开启共享且持有 DID 身份时，定期向网关领取死链巡检任务并直连官方校验 404。
func RunEdgePatrolLoop(ctx context.Context, cardID string, nodeID string, gatewayBaseURL string, id *identity.Identity) {
	if id == nil || len(id.PrivateKey) != 32 || len(id.PublicKey) == 0 {
		return
	}
	base := strings.TrimRight(strings.TrimSpace(gatewayBaseURL), "/")
	if base == "" {
		base = "http://149.88.82.48:18902"
	}
	if strings.TrimSpace(nodeID) == "" {
		nodeID = "desktop-anon"
	}
	if strings.TrimSpace(cardID) == "" {
		cardID = id.Address
	}

	httpClient := &http.Client{Timeout: 10 * time.Second}
	log.Printf("[EdgePatrol] 🛡️ 桌面端死链巡检已就绪: cardId=%s nodeId=%s", cardID, nodeID)

	runOnce := func() {
		leaseURL := fmt.Sprintf("%s/api/v1/patrol/short-videos/lease?nodeId=%s&platforms=bili,ks&limit=10",
			base, url.QueryEscape(nodeID))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, leaseURL, nil)
		if err != nil {
			return
		}
		attachEdgeAuthHeaders(req, cardID, id, nil)
		resp, err := httpClient.Do(req)
		if err != nil {
			return
		}
		var leaseResp struct {
			Code int `json:"code"`
			Data struct {
				Items []patrolLeaseItem `json:"items"`
			} `json:"data"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&leaseResp)
		resp.Body.Close()
		if leaseResp.Code != 0 || len(leaseResp.Data.Items) == 0 {
			return
		}

		results := make([]patrolReportItem, 0, len(leaseResp.Data.Items))
		for idx, item := range leaseResp.Data.Items {
			select {
			case <-ctx.Done():
				return
			default:
			}
			status := checkPatrolItemStatus(ctx, httpClient, item.Platform, item.OriginID)
			results = append(results, patrolReportItem{
				CloudDramaID: item.CloudDramaID,
				Platform:     item.Platform,
				Status:       status,
			})
			if idx < len(leaseResp.Data.Items)-1 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(500 * time.Millisecond):
				}
			}
		}

		payload := map[string]interface{}{
			"nodeId":  nodeID,
			"results": results,
		}
		bodyBytes, _ := json.Marshal(payload)
		reportReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v1/patrol/short-videos/report", bytes.NewReader(bodyBytes))
		if err != nil {
			return
		}
		reportReq.Header.Set("Content-Type", "application/json")
		attachEdgeAuthHeaders(reportReq, cardID, id, bodyBytes)
		reportResp, err := httpClient.Do(reportReq)
		if err != nil {
			return
		}
		reportResp.Body.Close()
		if reportResp.StatusCode == http.StatusOK {
			setEdgePrewarmActivity(fmt.Sprintf("%s · 完成 %d 条死链巡检", time.Now().Format("15:04"), len(results)))
			log.Printf("[EdgePatrol] ✅ 已上报 %d 条死链巡检结果", len(results))
		}
	}

	select {
	case <-ctx.Done():
		return
	case <-time.After(45 * time.Second):
	}
	runOnce()

	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runOnce()
		}
	}
}

func checkPatrolItemStatus(ctx context.Context, client *http.Client, platform string, originID string) string {
	plat := strings.ToLower(strings.TrimSpace(platform))
	oid := strings.TrimSpace(originID)
	if oid == "" {
		return "uncertain"
	}
	switch plat {
	case "bili":
		return checkBiliPatrolStatus(ctx, client, oid)
	case "ks":
		return checkKuaishouPatrolStatus(ctx, client, oid)
	default:
		return "uncertain"
	}
}

func checkBiliPatrolStatus(ctx context.Context, client *http.Client, bvid string) string {
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet,
		"https://api.bilibili.com/x/web-interface/view?bvid="+url.QueryEscape(bvid), nil)
	if err != nil {
		return "uncertain"
	}
	req.Header.Set("Referer", "https://www.bilibili.com/")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	resp, err := client.Do(req)
	if err != nil {
		return "uncertain"
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "dead_404"
	}
	if resp.StatusCode != http.StatusOK {
		return "uncertain"
	}
	var res struct {
		Code int `json:"code"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&res); err != nil {
		return "uncertain"
	}
	switch res.Code {
	case 0:
		return "alive"
	case -404, 62002, 62004:
		return "dead_404"
	default:
		return "uncertain"
	}
}

func checkKuaishouPatrolStatus(ctx context.Context, client *http.Client, photoID string) string {
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet,
		"https://www.kuaishou.com/short-video/"+url.PathEscape(photoID), nil)
	if err != nil {
		return "uncertain"
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	resp, err := client.Do(req)
	if err != nil {
		return "uncertain"
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "dead_404"
	}
	if resp.StatusCode != http.StatusOK {
		return "uncertain"
	}
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return "uncertain"
	}
	body := string(bodyBytes)
	if strings.Contains(body, "作品已删除") || strings.Contains(body, "作品不存在") || strings.Contains(body, "该作品已被删除") {
		return "dead_404"
	}
	if strings.Contains(body, "photoUrl") || strings.Contains(body, "mp4Url") {
		return "alive"
	}
	return "uncertain"
}
