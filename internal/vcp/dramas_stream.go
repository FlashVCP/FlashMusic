package vcp

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// resolveMediaHost determines whether to stream via instant local loopback or global public CDN.
func resolveMediaHost() string {
	// If running on the master PC where 8901 is active, use instant localhost loopback (20ms latency)
	conn, err := net.DialTimeout("tcp", "127.0.0.1:8901", 120*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		return "http://127.0.0.1:8901"
	}
	// External test machines and remote users route seamlessly via Cloudflare CDN
	return "https://origin.flashvcp.org"
}

// GetDramaEpisodePlayURL returns the HTTP streaming URL for a specific episode of a drama.
func GetDramaEpisodePlayURL(drama *DramaItem, epIndex int) string {
	if drama == nil {
		return ""
	}
	epNum := epIndex + 1

	// 1. 如果有专属云端/母带短剧，通过 2-3-5 阶梯渐进切片通道秒开播放 (探针 180ms 出画，杜绝全量同步转码阻塞)
	if drama.ID > 0 {
		cleanTitle := strings.Trim(drama.Title, "[]")
		fileName := fmt.Sprintf("%s - 第%02d集.mp4", cleanTitle, epNum)
		mediaHost := resolveMediaHost()
		return fmt.Sprintf("%s/api/admin/dramas/ladder/%d/%s/index.m3u8?codec=h264", mediaHost, drama.ID, url.PathEscape(fileName))
	}

	// 2. If episode has video_url
	if epIndex >= 0 && epIndex < len(drama.Episodes) && drama.Episodes[epIndex].VideoURL != "" {
		u := drama.Episodes[epIndex].VideoURL
		if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
			return u
		}
		return u
	}

	return ""
}

// GetDramaEpisodeEmbedURL returns the embedded player URL for drama theater playback.
func GetDramaEpisodeEmbedURL(drama *DramaItem, epIndex int) string {
	if drama == nil {
		return ""
	}
	playerHost := resolveMediaHost()
	epNum := epIndex + 1
	cleanTitle := strings.Trim(drama.Title, "[]")
	title := fmt.Sprintf("%s - 第%d集", cleanTitle, epNum)

	// 1. 方案 A 客户端分布式直拉管线 (官方 1080P CDN 直连，免疫风控)
	if drama.ID > 0 {
		seriesIDStr := fmt.Sprintf("%d", drama.ID)
		// 护城河 1: 内存 TTL 缓存快速命中 (0ms 秒开)
		if cached, ok := globalTTLCache.Get(seriesIDStr, epNum); ok && cached != nil {
			if playURL := cached.Streams["1080p"]; playURL != "" {
				// 异步触发下一集首包 1MB 预取
				if nextCached, okNext := globalTTLCache.Get(seriesIDStr, epNum+1); okNext && nextCached != nil {
					PrefetchNextEpisodeSegment(nextCached.Streams["1080p"])
				}
				return fmt.Sprintf("%s/player/embed?src=%s&title=%s&type=mp4&autoplay=1&drama_id=%d&ep=%d",
					playerHost, url.QueryEscape(playURL), url.QueryEscape(title), drama.ID, epNum)
			}
		}

		// 护城河 2: 本地分布式取流调度
		streamRes, err := ResolveLocalDramaStream(drama.ID, epNum, "")
		if err == nil && streamRes != nil && streamRes.Streams["1080p"] != "" {
			playURL := streamRes.Streams["1080p"]
			// 护城河 3: 双缓冲静默预取下一集首包 1MB
			go func() {
				nextRes, nextErr := ResolveLocalDramaStream(drama.ID, epNum+1, "")
				if nextErr == nil && nextRes != nil && nextRes.Streams["1080p"] != "" {
					PrefetchNextEpisodeSegment(nextRes.Streams["1080p"])
				}
			}()
			return fmt.Sprintf("%s/player/embed?src=%s&title=%s&type=mp4&autoplay=1&drama_id=%d&ep=%d",
				playerHost, url.QueryEscape(playURL), url.QueryEscape(title), drama.ID, epNum)
		}

		// 3. 兜底传入 drama_id 和 ep 给内嵌播放内核
		return fmt.Sprintf("%s/player/embed?drama_id=%d&ep=%d&title=%s&autoplay=1",
			playerHost, drama.ID, epNum, url.QueryEscape(title))
	}

	// 2. 备用传统直接传 src 的模式
	playURL := GetDramaEpisodePlayURL(drama, epIndex)
	if playURL == "" {
		return ""
	}

	mediaType := "mp4"
	if strings.Contains(playURL, ".m3u8") {
		mediaType = "hls"
	}

	totalEp := len(drama.Episodes)
	if totalEp == 0 {
		totalEp = drama.EpisodeCount
	}

	nextSrc := ""
	if epIndex+1 < totalEp {
		nextPlayURL := GetDramaEpisodePlayURL(drama, epIndex+1)
		if nextPlayURL != "" {
			nextSrc = nextPlayURL
		}
	}

	embedURL := fmt.Sprintf("%s/player/embed?src=%s&title=%s&type=%s&autoplay=1",
		playerHost, url.QueryEscape(playURL), url.QueryEscape(title), mediaType)
	if nextSrc != "" {
		embedURL += fmt.Sprintf("&next_src=%s", url.QueryEscape(nextSrc))
	}
	return embedURL
}

// PrefetchDramaEpisodes notifies the media origin server to pre-cache upcoming episodes.
func PrefetchDramaEpisodes(dramaID int64, epIndex, lookahead int) {
	if dramaID == 0 {
		return
	}
	// 媒体预热直接向源站 CDN 通道发起 (origin.flashvcp.org / 香港示范站)
	originHost := "https://origin.flashvcp.org"
	reqURL := fmt.Sprintf("%s/api/v1/media/prefetch?drama_id=%d&ep=%d&lookahead=%d", originHost, dramaID, epIndex, lookahead)
	go func() {
		client := &http.Client{Timeout: 5 * time.Second}
		resp, err := client.Get(reqURL)
		if err == nil && resp != nil {
			_ = resp.Body.Close()
		}
	}()
}
