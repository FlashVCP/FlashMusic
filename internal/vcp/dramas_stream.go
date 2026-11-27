package vcp

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// resolveMediaHost returns the in-process loopback stream server URL.
func resolveMediaHost() string {
	return GetLocalStreamServer().GetBaseURL()
}

// ResolveDramaEmbedID returns the canonical embed/playback identifier for a DramaItem.
func ResolveDramaEmbedID(drama *DramaItem) string {
	return resolveDramaEmbedID(drama)
}

func resolveDramaEmbedID(drama *DramaItem) string {
	if drama == nil {
		return ""
	}
	if cid := strings.TrimSpace(drama.CloudDramaID); cid != "" {
		return cid
	}
	if drama.ID > 0 {
		return strconv.FormatInt(drama.ID, 10)
	}
	return ""
}

// GetDramaEpisodePlayURL returns the direct streaming URL for a specific episode.
func GetDramaEpisodePlayURL(drama *DramaItem, epIndex int) string {
	if drama == nil {
		return ""
	}
	epNum := epIndex + 1

	if targetID := resolveDramaEmbedID(drama); targetID != "" {
		cleanTitle := strings.Trim(drama.Title, "[]")
		return fmt.Sprintf("%s/player/theater?drama_id=%s&ep=%d&series_title=%s&autoplay=1",
			resolveMediaHost(), url.QueryEscape(targetID), epNum, url.QueryEscape(cleanTitle))
	}

	if epIndex >= 0 && epIndex < len(drama.Episodes) && drama.Episodes[epIndex].VideoURL != "" {
		return drama.Episodes[epIndex].VideoURL
	}

	return ""
}

// GetDramaEpisodeEmbedURL returns the in-process theater player URL for WebView2.
func GetDramaEpisodeEmbedURL(drama *DramaItem, epIndex int) string {
	if drama == nil {
		return ""
	}
	epNum := epIndex + 1
	cleanTitle := strings.Trim(drama.Title, "[]")
	title := fmt.Sprintf("%s - 第%d集", cleanTitle, epNum)
	targetID := resolveDramaEmbedID(drama)

	// 方案 A 客户端分布式直拉管线 (内嵌回环、官方 CDN 直拉与本地 CPU 硬件解密)
	return fmt.Sprintf("%s/player/theater?drama_id=%s&ep=%d&title=%s&series_title=%s&autoplay=1",
		resolveMediaHost(), url.QueryEscape(targetID), epNum, url.QueryEscape(title), url.QueryEscape(cleanTitle))
}

// PrewarmDramaPlayback cancels any stale playback requests and warms up the official episode VID index immediately in parallel with UI loading.
func PrewarmDramaPlayback(drama *DramaItem) {
	if drama == nil {
		return
	}
	srv := GetLocalStreamServer()
	srv.BeginPlaybackSession()
	_, pbCtx := srv.PlaybackContext()

	target := strings.TrimSpace(drama.CloudDramaID)
	if trimmed := strings.TrimPrefix(target, "drama-"); trimmed != target && numericIDRegex.MatchString(trimmed) {
		go func(sid string) {
			_, _ = FetchDramaEpisodeVIDsContext(pbCtx, sid)
		}(trimmed)
		return
	}
	if numericIDRegex.MatchString(target) {
		go func(sid string) {
			_, _ = FetchDramaEpisodeVIDsContext(pbCtx, sid)
		}(target)
	}
}

// PrefetchDramaEpisodes preheats next episodes in the background using local 4-tier waterfall & headCache.
func PrefetchDramaEpisodes(dramaID int64, epIndex, lookahead int) {
	if dramaID <= 0 || epIndex < 0 || lookahead <= 0 {
		return
	}
	srv := GetLocalStreamServer()
	if srv == nil {
		return
	}
	_, pbCtx := srv.PlaybackContext()
	go srv.PrewarmUpcomingEpisodes(pbCtx, fmt.Sprintf("%d", dramaID), "", epIndex+1, lookahead)
}
