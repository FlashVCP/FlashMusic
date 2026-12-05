package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"rsc.io/qr"

	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/vcp"
	"netease-music-mygo/internal/vcp/identity"
)

const defaultCloudGatewayURL = "https://open.flashvcp.org"

type cloudProgressItem struct {
	MediaType   string  `json:"mediaType"`
	MediaID     string  `json:"mediaId"`
	Title       string  `json:"title,omitempty"`
	Cover       string  `json:"cover,omitempty"`
	Category    string  `json:"category,omitempty"`
	Episode     int     `json:"episode,omitempty"`
	PositionSec float64 `json:"positionSec"`
	DurationSec float64 `json:"durationSec,omitempty"`
	DeviceID    string  `json:"deviceId,omitempty"`
	UpdatedAt   int64   `json:"updatedAt"`
}

type cloudEngagementSummary struct {
	IdentityID       string         `json:"identityId"`
	TotalSeconds     int            `json:"totalSeconds"`
	TargetSeconds    int            `json:"targetSeconds"`
	RemainingSeconds int            `json:"remainingSeconds"`
	ProgressPct      float64        `json:"progressPct"`
	Qualified        bool           `json:"qualified"`
	ByCategory       map[string]int `json:"byCategory"`
}

type cloudBoundDevice struct {
	DeviceID   string `json:"deviceId"`
	DeviceName string `json:"deviceName"`
	Platform   string `json:"platform"`
	BoundAt    int64  `json:"boundAt"`
	LastSeenAt int64  `json:"lastSeenAt"`
}

type cloudReferralDashboard struct {
	ShareCode       string `json:"shareCode"`
	InvitedByCode   string `json:"invitedByCode"`
	PendingCount    int    `json:"pendingCount"`
	VerifiedCount   int    `json:"verifiedCount"`
	ReleasedCount   int    `json:"releasedCount"`
	TotalRewardDays int    `json:"totalRewardDays"`
}

type cloudEntitlementStatus struct {
	Tier            string `json:"tier"`
	VIPActive       bool   `json:"vipActive"`
	TotalRewardDays int    `json:"totalRewardDays"`
	Qualified       bool   `json:"qualified"`
}

func signIdentityRequest(req *http.Request, id *identity.Identity, body []byte) {
	if req == nil || id == nil {
		return
	}
	ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
	digest := sha256.Sum256([]byte(strings.ToLower(id.Address) + ":" + ts + ":" + string(body)))
	sig, err := id.SignHash(digest[:])
	if err != nil || len(sig) == 0 {
		return
	}
	req.Header.Set("X-Identity-Address", id.Address)
	if len(id.PublicKey) > 0 {
		req.Header.Set("X-Identity-PubKey", "0x"+hex.EncodeToString(id.PublicKey))
	}
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Signature", "0x"+hex.EncodeToString(sig))
}

func identityStateRoot() string {
	if root := strings.TrimSpace(os.Getenv("FLASHMUSIC_NODE_STATE_ROOT")); root != "" {
		return root
	}
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "FlashMusic", "node")
	}
	return filepath.Join(".", "node")
}

func resolveDesktopDeviceID() string {
	host, _ := os.Hostname()
	h := sha256.Sum256([]byte("flashmusic-win-" + strings.TrimSpace(host)))
	return "win-" + hex.EncodeToString(h[:8])
}

var (
	desktopHWOnce        sync.Once
	desktopHWFingerprint string
	desktopIsEmulator    bool
)

func resolveDesktopHardwareFingerprint() (string, bool) {
	desktopHWOnce.Do(func() {
		host, _ := os.Hostname()
		guid := ""
		if runtime.GOOS == "windows" {
			if out, err := exec.Command("reg", "query", `HKLM\SOFTWARE\Microsoft\Cryptography`, "/v", "MachineGuid").Output(); err == nil {
				for _, line := range strings.Split(string(out), "\n") {
					if strings.Contains(line, "MachineGuid") {
						fields := strings.Fields(line)
						if len(fields) > 0 {
							guid = strings.TrimSpace(fields[len(fields)-1])
						}
					}
				}
			}
			if out, err := exec.Command("wmic", "computersystem", "get", "model,manufacturer").Output(); err == nil {
				low := strings.ToLower(string(out))
				if strings.Contains(low, "vmware") || strings.Contains(low, "virtualbox") || strings.Contains(low, "qemu") || strings.Contains(low, "vbox") {
					desktopIsEmulator = true
				}
			}
		}
		raw := "hw-win:" + guid + ":" + strings.TrimSpace(host)
		h := sha256.Sum256([]byte(raw))
		desktopHWFingerprint = "hw-win-" + hex.EncodeToString(h[:12])
	})
	return desktopHWFingerprint, desktopIsEmulator
}

func (a *app) cloudGatewayBaseURL() string {
	if ep := strings.TrimSpace(a.cinema.endpoint); strings.HasPrefix(ep, "http://") || strings.HasPrefix(ep, "https://") {
		return strings.TrimRight(ep, "/")
	}
	return defaultCloudGatewayURL
}

// ensureLocalIdentityCard silently loads or creates an encrypted decentralized identity card on first launch.
func (a *app) ensureLocalIdentityCard() *identity.Identity {
	a.cloudIdentityMu.Lock()
	defer a.cloudIdentityMu.Unlock()

	if a.cloudDeviceID == "" {
		a.cloudDeviceID = resolveDesktopDeviceID()
	}
	if a.cloudIdentity != nil {
		return a.cloudIdentity
	}
	if a.nodeService != nil && a.nodeService.activeIdentity != nil {
		a.cloudIdentity = a.nodeService.activeIdentity
		return a.cloudIdentity
	}
	root := identityStateRoot()
	var id *identity.Identity
	if identity.HasLocalStore(root) {
		if loaded, err := identity.LoadFromLocalStore(root); err == nil && loaded != nil {
			id = loaded
		}
	}
	if id == nil {
		created, err := identity.CreateNewIdentity()
		if err == nil && created != nil {
			_ = identity.SaveToLocalStore(root, created)
			id = created
		}
	}
	if id != nil {
		a.cloudIdentity = id
		if a.cloudDeviceID == "" {
			a.cloudDeviceID = resolveDesktopDeviceID()
		}
		if a.nodeService != nil && a.nodeService.activeIdentity == nil {
			a.nodeService.activeIdentity = id
			a.nodeService.username = id.Address
		}
	}
	return a.cloudIdentity
}

func (a *app) shortIdentityAddress() string {
	id := a.cloudIdentity
	if id == nil && a.nodeService != nil {
		id = a.nodeService.activeIdentity
	}
	if id == nil || len(id.Address) < 12 {
		return "生成中..."
	}
	return id.Address[:6] + "..." + id.Address[len(id.Address)-4:]
}

func (a *app) hasLocalIdentityCard() bool {
	if a.cloudIdentity != nil {
		return true
	}
	if a.nodeService != nil && a.nodeService.activeIdentity != nil {
		return true
	}
	return identity.HasLocalStore(identityStateRoot())
}

func (a *app) finishFirstRunWithDefaultCard() {
	a.firstRunIdentityOpen = false
	a.firstRunIdentityScan = false
	a.cloudShowSyncQR = false
	a.cloudQrTicket = ""
	a.cloudQrPolling = false
	if id := a.ensureLocalIdentityCard(); id != nil {
		a.toast = "已为您创建专属去中心化身份卡，随时可在左上角备份"
		a.syncCloudProgressAsync()
		go a.registerCurrentDevice()
	}
	a.redraw()
}

func (a *app) bootstrapIdentityAndCloudSync() {
	isTest := strings.HasSuffix(os.Args[0], ".test") || strings.HasSuffix(os.Args[0], ".test.exe")
	if !isTest && !a.hasLocalIdentityCard() {
		a.post(func() {
			a.ensureCinema()
			if a.dramaLibrary.records == nil && a.dramaLibrary.path == "" {
				a.dramaLibrary = loadDramaLibrary(dramaLibraryPath())
			}
			a.firstRunIdentityOpen = true
			a.firstRunIdentityPrompted = true
			a.firstRunIdentityScan = true
			a.cloudShowSyncQR = true
			a.startDesktopQRAuthSession()
			a.redraw()
		})
		a.startEngagementTicker()
		a.startCloudAutoSyncTicker()
		return
	}

	id := a.ensureLocalIdentityCard()
	if id == nil {
		return
	}
	a.post(func() {
		a.ensureCinema()
		if a.dramaLibrary.records == nil && a.dramaLibrary.path == "" {
			a.dramaLibrary = loadDramaLibrary(dramaLibraryPath())
		}
		a.redraw()
	})
	time.Sleep(1200 * time.Millisecond)
	a.syncCloudProgressAsync()
	a.startEngagementTicker()
	a.startCloudAutoSyncTicker()
}

func (a *app) startCloudAutoSyncTicker() {
	go func() {
		ticker := time.NewTicker(3 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			a.post(func() {
				if !a.cloudSyncBusy {
					a.syncCloudProgressAsync()
				}
			})
		}
	}()
}

// scheduleCloudAutoSync debounces local progress/collection changes into a quiet background sync.
func (a *app) scheduleCloudAutoSync() {
	if a.cloudApplyingRemote {
		return
	}
	if a.cloudAutoSyncTimer != nil {
		a.cloudAutoSyncTimer.Stop()
	}
	a.cloudAutoSyncTimer = time.AfterFunc(3*time.Second, func() {
		a.post(func() {
			if !a.cloudSyncBusy {
				a.syncCloudProgressAsync()
			}
		})
	})
}

func (a *app) startEngagementTicker() {
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			var cat, mediaID string
			var playing bool
			done := make(chan struct{})
			a.post(func() {
				cat, mediaID, playing = a.detectActivePlayback()
				close(done)
			})
			<-done
			if !playing {
				continue
			}
			a.engagementAccSec += 15
			a.engagementLastCat = cat
			a.engagementLastMedia = mediaID
			if a.engagementAccSec >= 30 {
				delta := a.engagementAccSec
				a.engagementAccSec = 0
				a.reportEngagementHeartbeat(cat, mediaID, delta, true)
			}
		}
	}()
}

func (a *app) detectActivePlayback() (category, mediaID string, playing bool) {
	if a.cinema.selected != nil && !a.cinema.playback.paused && !a.cinema.playback.failed && !a.cinema.playback.ended {
		return "cinema", a.cinema.selected.ID, true
	}
	if a.dramaPlaying && a.dramaPlayback.drama != nil {
		return "drama", strconv.FormatInt(a.dramaPlayback.drama.ID, 10), true
	}
	if a.nowPlaying && a.pl != nil {
		if cur := a.pl.Current(); cur != nil {
			return "music", strconv.FormatInt(cur.ID, 10), true
		}
	}
	return "", "", false
}

func (a *app) reportEngagementHeartbeat(category, mediaID string, deltaSec int, isPlaying bool) {
	id := a.ensureLocalIdentityCard()
	if id == nil || deltaSec <= 0 {
		return
	}
	payload := map[string]any{
		"identityId":   id.Address,
		"deviceId":     a.cloudDeviceID,
		"category":     category,
		"mediaId":      mediaID,
		"deltaSec":     deltaSec,
		"isPlaying":    isPlaying,
		"playbackRate": 1.0,
	}
	body, _ := json.Marshal(payload)
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Post(a.cloudGatewayBaseURL()+"/api/v1/user/engagement/heartbeat", "application/json", bytes.NewReader(body))
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var parsed struct {
		Code int                    `json:"code"`
		Data cloudEngagementSummary `json:"data"`
	}
	if json.NewDecoder(resp.Body).Decode(&parsed) == nil && parsed.Code == 0 {
		a.post(func() {
			a.cloudEngagement = parsed.Data
			a.redraw()
		})
	}
}

func (a *app) fetchEngagementStatus() {
	id := a.ensureLocalIdentityCard()
	if id == nil {
		return
	}
	u := fmt.Sprintf("%s/api/v1/user/engagement/status?identityId=%s", a.cloudGatewayBaseURL(), url.QueryEscape(id.Address))
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Get(u)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var parsed struct {
		Code int                    `json:"code"`
		Data cloudEngagementSummary `json:"data"`
	}
	if json.NewDecoder(resp.Body).Decode(&parsed) == nil && parsed.Code == 0 {
		a.post(func() {
			a.cloudEngagement = parsed.Data
			a.redraw()
		})
	}
}

func (a *app) syncCloudProgressAsync() {
	if a.cloudSyncBusy {
		return
	}
	id := a.ensureLocalIdentityCard()
	if id == nil {
		return
	}
	a.post(func() {
		a.cloudSyncBusy = true
		a.cloudSyncStatus = "正在同步云端进度..."
	})

	go func() {
		defer a.post(func() {
			a.cloudSyncBusy = false
			a.redraw()
		})

		a.fetchEngagementStatus()
		a.registerCurrentDevice()
		a.fetchReferralDashboard()
		a.fetchEntitlementStatus()

		type v3FavItem struct {
			ID        string `json:"id"`
			Title     string `json:"title,omitempty"`
			Cover     string `json:"cover,omitempty"`
			Category  string `json:"category,omitempty"`
			Action    string `json:"action,omitempty"`
			Removed   bool   `json:"removed,omitempty"`
			Timestamp int64  `json:"timestamp"`
		}
		type v3HistItem struct {
			SeriesID      string `json:"seriesId"`
			Title         string `json:"title,omitempty"`
			Cover         string `json:"cover,omitempty"`
			EpisodeIndex  int    `json:"episodeIndex"`
			EpisodeNumber int    `json:"episodeNumber"`
			PositionMs    int64  `json:"positionMs"`
			DurationMs    int64  `json:"durationMs,omitempty"`
			UpdatedAt     int64  `json:"updatedAt"`
		}
		type v3MusicFav struct {
			ID         string `json:"id"`
			Title      string `json:"title,omitempty"`
			Artist     string `json:"artist,omitempty"`
			Album      string `json:"album,omitempty"`
			Cover      string `json:"cover,omitempty"`
			DurationMs int64  `json:"durationMs,omitempty"`
			Action     string `json:"action,omitempty"`
			Removed    bool   `json:"removed,omitempty"`
			Timestamp  int64  `json:"timestamp"`
		}
		type v3PodcastSub struct {
			ID        string `json:"id"`
			Title     string `json:"title,omitempty"`
			Cover     string `json:"cover,omitempty"`
			DJName    string `json:"djName,omitempty"`
			Action    string `json:"action,omitempty"`
			Removed   bool   `json:"removed,omitempty"`
			Timestamp int64  `json:"timestamp"`
		}
		type v3ReadingItem struct {
			ID           string `json:"id"`
			Title        string `json:"title,omitempty"`
			Author       string `json:"author,omitempty"`
			Cover        string `json:"cover,omitempty"`
			Category     string `json:"category,omitempty"`
			Kind         string `json:"kind,omitempty"`
			ChapterIndex int    `json:"chapterIndex,omitempty"`
			ChapterTitle string `json:"chapterTitle,omitempty"`
			PositionMs   int64  `json:"positionMs,omitempty"`
			IsFavorite   bool   `json:"isFavorite,omitempty"`
			Action       string `json:"action,omitempty"`
			Removed      bool   `json:"removed,omitempty"`
			Timestamp    int64  `json:"timestamp"`
		}

		var localFavs []v3FavItem
		var localHist []v3HistItem
		var localMusicFavs []v3MusicFav
		var localPodcastSubs []v3PodcastSub
		var localMusicHist []v3MusicFav
		var localReadingHist []v3ReadingItem

		done := make(chan struct{})
		a.post(func() {
			a.ensureLocalSubscribedPodcasts()
			nowMs := time.Now().UnixMilli()
			for _, rec := range a.cinema.records {
				if rec.VodID == "" && rec.Title == "" {
					continue
				}
				sid := rec.VodID
				if !strings.HasPrefix(sid, "vod-") {
					sid = "vod-" + sid
				}
				localHist = append(localHist, v3HistItem{
					SeriesID:      sid,
					Title:         rec.Title,
					Cover:         rec.Cover,
					EpisodeIndex:  max(0, rec.Episode-1),
					EpisodeNumber: max(1, rec.Episode),
					PositionMs:    int64(rec.Seconds * 1000),
					UpdatedAt:     rec.WatchedAt.UnixMilli(),
				})
			}
			for _, rec := range a.dramaLibrary.records {
				if rec == nil || rec.Drama.ID == 0 {
					continue
				}
				did := strconv.FormatInt(rec.Drama.ID, 10)
				cover := resolveDramaCoverURL(&rec.Drama)
				if !rec.FollowedAt.IsZero() {
					localFavs = append(localFavs, v3FavItem{
						ID:        did,
						Title:     rec.Drama.Title,
						Cover:     cover,
						Category:  rec.Drama.Category,
						Action:    "add",
						Timestamp: rec.FollowedAt.UnixMilli(),
					})
				}
				if !rec.WatchedAt.IsZero() {
					localHist = append(localHist, v3HistItem{
						SeriesID:      did,
						Title:         rec.Drama.Title,
						Cover:         cover,
						EpisodeIndex:  rec.EpisodeIndex,
						EpisodeNumber: rec.EpisodeIndex + 1,
						PositionMs:    int64(rec.Second * 1000),
						UpdatedAt:     rec.WatchedAt.UnixMilli(),
					})
				}
			}
			for _, tr := range a.favoriteTracks {
				if tr.ID == 0 {
					continue
				}
				localMusicFavs = append(localMusicFavs, v3MusicFav{
					ID:         strconv.FormatInt(tr.ID, 10),
					Title:      tr.Name,
					Artist:     tr.ArtistNames(),
					Album:      tr.Album.Name,
					Cover:      tr.Album.PicURL,
					DurationMs: int64(tr.Duration),
					Action:     "add",
					Timestamp:  nowMs,
				})
			}
			if a.podcastTab != nil {
				for _, pod := range a.podcastTab.subs {
					if pod.ID == 0 {
						continue
					}
					localPodcastSubs = append(localPodcastSubs, v3PodcastSub{
						ID:        strconv.FormatInt(pod.ID, 10),
						Title:     pod.Name,
						Cover:     pod.PicURL,
						DJName:    pod.DJ.Nickname,
						Action:    "add",
						Timestamp: nowMs,
					})
				}
			}
			for i, tr := range a.recentPlayHistory {
				if i >= 50 || tr.ID == 0 {
					continue
				}
				localMusicHist = append(localMusicHist, v3MusicFav{
					ID:         strconv.FormatInt(tr.ID, 10),
					Title:      tr.Name,
					Artist:     tr.ArtistNames(),
					Album:      tr.Album.Name,
					Cover:      tr.Album.PicURL,
					DurationMs: int64(tr.Duration),
					Action:     "add",
					Timestamp:  nowMs - int64(i),
				})
			}
			seenBooks := map[string]bool{}
			for i, b := range a.bookshelfItems {
				if b.BookID == "" || seenBooks[b.BookID] {
					continue
				}
				seenBooks[b.BookID] = true
				ts := b.LastTime.UnixMilli()
				if ts <= 0 {
					ts = nowMs - int64(i)
				}
				localReadingHist = append(localReadingHist, v3ReadingItem{
					ID:           b.BookID,
					Title:        b.Title,
					Author:       b.Author,
					Cover:        b.CoverURL,
					Category:     b.Category,
					Kind:         b.Type,
					ChapterIndex: b.LastIndex,
					ChapterTitle: b.LastChapter,
					IsFavorite:   b.IsFavorite,
					Action:       "add",
					Timestamp:    ts,
				})
			}
			for i, r := range a.recentReadingHistory {
				if r.BookID == "" || seenBooks[r.BookID] {
					continue
				}
				seenBooks[r.BookID] = true
				kind := r.Kind
				if kind == "" {
					kind = "novel"
				}
				localReadingHist = append(localReadingHist, v3ReadingItem{
					ID:        r.BookID,
					Title:     r.Title,
					Author:    r.Author,
					Cover:     r.CoverURL,
					Category:  r.Category,
					Kind:      kind,
					Action:    "add",
					Timestamp: nowMs - int64(i),
				})
			}
			close(done)
		})
		<-done

		payload := map[string]any{
			"nodeAddress":    id.Address,
			"deviceId":       a.cloudDeviceID,
			"favorites":      localFavs,
			"history":        localHist,
			"musicFavorites": localMusicFavs,
			"podcastSubs":    localPodcastSubs,
			"musicHistory":   localMusicHist,
			"readingHistory": localReadingHist,
		}
		raw, _ := json.Marshal(payload)
		req, _ := http.NewRequest("POST", a.cloudGatewayBaseURL()+"/api/v3/account/sync", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		signIdentityRequest(req, id, raw)
		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			a.post(func() {
				a.cloudSyncStatus = "云同步暂不可达，已保留本地记录"
			})
			return
		}
		defer resp.Body.Close()

		var parsed struct {
			Code int `json:"code"`
			Data struct {
				Favorites      []v3FavItem     `json:"favorites"`
				History        []v3HistItem    `json:"history"`
				MusicFavorites []v3MusicFav    `json:"musicFavorites"`
				PodcastSubs    []v3PodcastSub  `json:"podcastSubs"`
				MusicHistory   []v3MusicFav    `json:"musicHistory"`
				ReadingHistory []v3ReadingItem `json:"readingHistory"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil || parsed.Code != 0 {
			a.post(func() {
				a.cloudSyncStatus = "云同步返回异常"
			})
			return
		}

		a.post(func() {
			var progressItems []cloudProgressItem
			for _, h := range parsed.Data.History {
				if strings.HasPrefix(h.SeriesID, "vod-") {
					progressItems = append(progressItems, cloudProgressItem{
						MediaType:   "cinema",
						MediaID:     strings.TrimPrefix(h.SeriesID, "vod-"),
						Title:       h.Title,
						Cover:       h.Cover,
						Episode:     max(1, h.EpisodeNumber),
						PositionSec: float64(h.PositionMs) / 1000.0,
						UpdatedAt:   h.UpdatedAt,
					})
				} else {
					progressItems = append(progressItems, cloudProgressItem{
						MediaType:   "drama",
						MediaID:     h.SeriesID,
						Title:       h.Title,
						Cover:       h.Cover,
						Episode:     max(0, h.EpisodeIndex),
						PositionSec: float64(h.PositionMs) / 1000.0,
						UpdatedAt:   h.UpdatedAt,
					})
				}
			}
			a.mergeCloudProgressItems(progressItems)

			// 反向合并短剧收藏（含删除墓碑）
			dScope := currentDramaScope()
			dramaFavChanged := false
			for _, f := range parsed.Data.Favorites {
				did, err := strconv.ParseInt(f.ID, 10, 64)
				if err != nil || did <= 0 {
					continue
				}
				key := dScope + "|" + strconv.FormatInt(did, 10)
				rec := a.dramaLibrary.records[key]
				ts := time.UnixMilli(f.Timestamp)
				if f.Removed || f.Action == "remove" {
					if rec != nil && !rec.FollowedAt.IsZero() && !ts.Before(rec.FollowedAt) {
						rec.FollowedAt = time.Time{}
						dramaFavChanged = true
					}
					continue
				}
				if rec == nil {
					a.dramaLibrary.records[key] = &dramaLibraryRecord{
						Drama:      vcp.DramaItem{ID: did, Title: f.Title, CoverURL: f.Cover, Category: f.Category},
						FollowedAt: ts,
					}
					dramaFavChanged = true
				} else if rec.FollowedAt.IsZero() {
					rec.FollowedAt = ts
					dramaFavChanged = true
				}
			}
			if dramaFavChanged {
				a.dramaLibrary.dirty = true
				a.flushDramaLibrary()
			}

			// 反向合并音乐收藏（含删除墓碑）
			if a.liked == nil {
				a.liked = map[int64]bool{}
			}
			musicChanged := false
			for _, mf := range parsed.Data.MusicFavorites {
				tid, err := strconv.ParseInt(mf.ID, 10, 64)
				if err != nil || tid <= 0 {
					continue
				}
				if mf.Removed || mf.Action == "remove" {
					if a.liked[tid] {
						delete(a.liked, tid)
						var kept []netease.Track
						for _, ex := range a.favoriteTracks {
							if ex.ID != tid {
								kept = append(kept, ex)
							}
						}
						a.favoriteTracks = kept
						musicChanged = true
					}
					continue
				}
				if mf.Title == "" {
					continue
				}
				if !a.liked[tid] {
					a.liked[tid] = true
					newTr := netease.Track{
						ID:       tid,
						Name:     mf.Title,
						Artists:  []netease.Artist{{Name: mf.Artist}},
						Album:    netease.Album{Name: mf.Album, PicURL: mf.Cover},
						Duration: mf.DurationMs,
					}
					a.favoriteTracks = dedupFavoriteTracks(append(a.favoriteTracks, newTr))
					musicChanged = true
				}
			}
			if musicChanged {
				a.saveFavorites()
			}

			// 反向合并播客订阅（含删除墓碑）
			a.ensureLocalSubscribedPodcasts()
			podChanged := false
			if a.podcastTab != nil {
				for _, ps := range parsed.Data.PodcastSubs {
					pid, err := strconv.ParseInt(ps.ID, 10, 64)
					if err != nil || pid <= 0 {
						continue
					}
					if ps.Removed || ps.Action == "remove" {
						if a.isPodcastSubscribedLocally(pid) {
							a.podcastTab.unsubscribed(pid)
							podChanged = true
						}
						continue
					}
					if ps.Title == "" {
						continue
					}
					if !a.isPodcastSubscribedLocally(pid) {
						a.podcastTab.subs = append(a.podcastTab.subs, netease.Podcast{
							ID:     pid,
							Name:   ps.Title,
							PicURL: ps.Cover,
							Subed:  true,
							DJ:     netease.User{Nickname: ps.DJName},
						})
						podChanged = true
					}
				}
				if podChanged {
					saveLocalSubscribedPodcasts(a.podcastTab.subs)
				}
			}

			// 反向合并音乐最近播放（含删除墓碑）
			a.cloudApplyingRemote = true
			playHistChanged := false
			existingPlays := map[int64]bool{}
			for _, tr := range a.recentPlayHistory {
				existingPlays[tr.ID] = true
			}
			for _, mh := range parsed.Data.MusicHistory {
				tid, err := strconv.ParseInt(mh.ID, 10, 64)
				if err != nil || tid <= 0 {
					continue
				}
				if mh.Removed || mh.Action == "remove" {
					if existingPlays[tid] {
						for i, tr := range a.recentPlayHistory {
							if tr.ID == tid {
								a.recentPlayHistory = append(a.recentPlayHistory[:i], a.recentPlayHistory[i+1:]...)
								playHistChanged = true
								break
							}
						}
						delete(existingPlays, tid)
					}
					continue
				}
				if mh.Title == "" || existingPlays[tid] {
					continue
				}
				existingPlays[tid] = true
				var artists []netease.Artist
				if mh.Artist != "" {
					artists = []netease.Artist{{Name: mh.Artist}}
				}
				a.recentPlayHistory = append(a.recentPlayHistory, netease.Track{
					ID:       tid,
					Name:     mh.Title,
					Artists:  artists,
					Album:    netease.Album{Name: mh.Album, PicURL: mh.Cover},
					Duration: mh.DurationMs,
				})
				playHistChanged = true
			}
			if len(a.recentPlayHistory) > 50 {
				a.recentPlayHistory = a.recentPlayHistory[:50]
			}

			// 反向合并最近阅读 / 听书书架（含删除墓碑）
			shelfChanged := false
			readHistChanged := false
			for _, rh := range parsed.Data.ReadingHistory {
				if rh.ID == "" {
					continue
				}
				if rh.Removed || rh.Action == "remove" {
					for i, r := range a.recentReadingHistory {
						if r.BookID == rh.ID {
							a.recentReadingHistory = append(a.recentReadingHistory[:i], a.recentReadingHistory[i+1:]...)
							readHistChanged = true
							break
						}
					}
					for i, b := range a.bookshelfItems {
						if b.BookID == rh.ID {
							a.bookshelfItems = append(a.bookshelfItems[:i], a.bookshelfItems[i+1:]...)
							shelfChanged = true
							break
						}
					}
					continue
				}
				if rh.Title == "" {
					continue
				}
				ts := time.UnixMilli(rh.Timestamp)
				kind := rh.Kind
				if kind == "" {
					kind = "novel"
				}
				// Merge into bookshelfItems
				foundShelf := false
				for i, b := range a.bookshelfItems {
					if b.BookID == rh.ID {
						foundShelf = true
						if ts.After(b.LastTime) {
							a.bookshelfItems[i].LastIndex = rh.ChapterIndex
							if rh.ChapterTitle != "" {
								a.bookshelfItems[i].LastChapter = rh.ChapterTitle
							}
							a.bookshelfItems[i].LastTime = ts
							shelfChanged = true
						}
						if rh.IsFavorite && !b.IsFavorite {
							a.bookshelfItems[i].IsFavorite = true
							shelfChanged = true
						}
						break
					}
				}
				if !foundShelf {
					a.bookshelfItems = append(a.bookshelfItems, BookshelfItem{
						BookID:      rh.ID,
						Title:       rh.Title,
						Author:      rh.Author,
						CoverURL:    rh.Cover,
						Category:    rh.Category,
						Type:        kind,
						LastChapter: rh.ChapterTitle,
						LastIndex:   rh.ChapterIndex,
						LastTime:    ts,
						IsFavorite:  rh.IsFavorite,
					})
					shelfChanged = true
				}
				// Merge into recentReadingHistory
				foundRecent := false
				for _, r := range a.recentReadingHistory {
					if r.BookID == rh.ID {
						foundRecent = true
						break
					}
				}
				if !foundRecent {
					a.recentReadingHistory = append(a.recentReadingHistory, AudiobookItem{
						BookID:   rh.ID,
						Title:    rh.Title,
						Author:   rh.Author,
						CoverURL: rh.Cover,
						Category: rh.Category,
						Kind:     kind,
					})
					readHistChanged = true
				}
			}
			if playHistChanged || readHistChanged {
				a.saveRecentHistory()
			}
			if shelfChanged {
				a.saveBookshelf()
			}
			a.cloudApplyingRemote = false

			a.cloudLastSyncAt = time.Now()
			a.cloudSyncStatus = fmt.Sprintf("已自动同步 · %s", a.cloudLastSyncAt.Format("15:04:05"))
		})
	}()
}

func (a *app) mergeCloudProgressItems(items []cloudProgressItem) {
	if len(items) == 0 {
		return
	}
	a.cloudApplyingRemote = true
	defer func() { a.cloudApplyingRemote = false }()
	a.ensureCinema()
	if a.dramaLibrary.records == nil {
		a.dramaLibrary.records = make(map[string]*dramaLibraryRecord)
	}
	cinemaChanged := false
	dramaChanged := false
	cScope := cinemaScope(a.cinema.endpoint)
	dScope := currentDramaScope()

	for _, item := range items {
		ts := time.UnixMilli(item.UpdatedAt)
		if item.UpdatedAt <= 0 {
			continue
		}
		switch item.MediaType {
		case "cinema":
			if item.MediaID == "" {
				continue
			}
			key := cScope + "/" + item.MediaID
			cur, ok := a.cinema.records[key]
			if !ok || ts.After(cur.WatchedAt) {
				a.cinema.records[key] = cinemaResume{
					Episode:   item.Episode,
					Seconds:   item.PositionSec,
					VodID:     item.MediaID,
					Title:     item.Title,
					Cover:     item.Cover,
					Category:  item.Category,
					WatchedAt: ts,
				}
				cinemaChanged = true
			}
		case "drama":
			did, err := strconv.ParseInt(item.MediaID, 10, 64)
			if err != nil || did <= 0 {
				continue
			}
			key := dScope + "|" + strconv.FormatInt(did, 10)
			cur := a.dramaLibrary.records[key]
			if cur == nil || ts.After(cur.WatchedAt) {
				var base vcp.DramaItem
				if cur != nil {
					base = cur.Drama
				} else {
					base = vcp.DramaItem{
						ID:       did,
						Title:    item.Title,
						CoverURL: item.Cover,
						Category: item.Category,
					}
				}
				var followedAt time.Time
				if cur != nil {
					followedAt = cur.FollowedAt
				}
				a.dramaLibrary.records[key] = &dramaLibraryRecord{
					Drama:        base,
					FollowedAt:   followedAt,
					WatchedAt:    ts,
					EpisodeIndex: item.Episode,
					Second:       item.PositionSec,
				}
				dramaChanged = true
			}
		}
	}
	if cinemaChanged {
		a.cinema.dirty = true
		a.cinema.flushProgress()
	}
	if dramaChanged {
		a.dramaLibrary.dirty = true
		a.flushDramaLibrary()
	}
}

func (a *app) pushCloudAssetAction(field string, item map[string]any) {
	id := a.ensureLocalIdentityCard()
	if id == nil || field == "" || len(item) == 0 {
		return
	}
	go func() {
		payload := map[string]any{
			"nodeAddress": id.Address,
			"deviceId":    a.cloudDeviceID,
			field:         []any{item},
		}
		raw, _ := json.Marshal(payload)
		req, _ := http.NewRequest("POST", a.cloudGatewayBaseURL()+"/api/v3/account/sync", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		signIdentityRequest(req, id, raw)
		client := &http.Client{Timeout: 6 * time.Second}
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
		}
	}()
}

func (a *app) pushSingleCloudProgress(mediaType, mediaID, title, cover, category string, episode int, positionSec float64, watchedAt time.Time) {
	id := a.ensureLocalIdentityCard()
	if id == nil || mediaID == "" {
		return
	}
	if watchedAt.IsZero() {
		watchedAt = time.Now()
	}
	seriesID := mediaID
	epIdx := episode
	epNum := episode + 1
	if mediaType == "cinema" {
		if !strings.HasPrefix(seriesID, "vod-") {
			seriesID = "vod-" + seriesID
		}
		epNum = max(1, episode)
		epIdx = max(0, epNum-1)
	}
	histItem := map[string]any{
		"seriesId":      seriesID,
		"title":         title,
		"cover":         cover,
		"episodeIndex":  epIdx,
		"episodeNumber": epNum,
		"positionMs":    int64(positionSec * 1000),
		"updatedAt":     watchedAt.UnixMilli(),
	}
	go func() {
		payload := map[string]any{
			"nodeAddress": id.Address,
			"deviceId":    a.cloudDeviceID,
			"history":     []any{histItem},
		}
		raw, _ := json.Marshal(payload)
		req, _ := http.NewRequest("POST", a.cloudGatewayBaseURL()+"/api/v3/account/sync", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		signIdentityRequest(req, id, raw)
		client := &http.Client{Timeout: 6 * time.Second}
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
		}
	}()
}

// unifiedIdentityModal renders a sleek 3-tab decentralized identity card & cloud sync modal.
func (a *app) unifiedIdentityModal(c *ui.Context) {
	if !a.cloudIdentityOpen {
		return
	}
	p := a.pal
	id := a.ensureLocalIdentityCard()

	ui.DialogBase(c.Key("identity-card-modal"), &a.cloudIdentityOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.48))
		panel.Width(500).Padding(22, 24, 22, 24).Radius(18).Gap(14).
			Background(p.card).Border(1, p.hairline).Shadow(0, 24, 60, -12, ui.RGBA(0, 0, 0, 0.35))

		// 1. 顶部标题区
		ui.Row(c.Key("id-modal-header")).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				ui.Text(c, "统一加密身份卡").FontSize(18).FontWeight(700).TextColor(p.text)
				ui.Text(c, "免手机号 · 免密码 · 跨设备统一观影资产").FontSize(12).TextColor(p.muted)
			})
			ui.Spacer(c)
			closeBtn := ui.ButtonBase(c.Key("id-modal-close")).Size(28, 28).Radius(14).Center().FocusRing(false)
			if closeBtn.Hovered() {
				closeBtn.Background(p.hover)
			}
			closeBtn.Children(func() {
				ui.Icon(c, iconX).Size(14, 14).TextColor(p.muted)
			})
			if closeBtn.Clicked() {
				a.cloudIdentityOpen = false
			}
		})

		// 2. 三段式胶囊导航 (身份卡 / 设备 / 推广有礼)
		maxDevs := a.cloudMaxDevices
		if maxDevs <= 0 {
			maxDevs = 5
		}
		ui.Row(c.Key("id-modal-tabs")).FillWidth().Padding(4).Radius(10).Background(p.bg).Border(1, p.hairline).Gap(4).Children(func() {
			tabs := []struct {
				label string
				idx   int
			}{
				{"身份卡", 0},
				{fmt.Sprintf("设备 (%d/%d)", len(a.cloudDevices), maxDevs), 1},
				{"推广有礼", 2},
			}
			for _, tb := range tabs {
				t := tb
				active := a.cloudModalTab == t.idx
				btn := ui.ButtonBase(c.Key(fmt.Sprintf("id-tab-%d", t.idx))).Grow(1).Height(30).Radius(7).Center().FocusRing(false)
				if active {
					btn.Background(p.card).Border(1, p.hairline)
				}
				btn.Children(func() {
					col := p.muted
					w := 500
					if active {
						col = p.text
						w = 600
					}
					ui.Text(c, t.label).FontSize(12.5).FontWeight(w).TextColor(col)
				})
				if btn.Clicked() {
					a.cloudModalTab = t.idx
					if t.idx == 1 && len(a.cloudDevices) == 0 {
						go a.registerCurrentDevice()
					}
					a.redraw()
				}
			}
		})

		// 3. 分页内容区
		switch a.cloudModalTab {
		case 1:
			a.renderIdentityDevicesTab(c, p, maxDevs)
		case 2:
			a.renderIdentityReferralTab(c, p)
		default:
			a.renderIdentityCardTab(c, p, id)
		}
	})
}

func (a *app) renderIdentityCardTab(c *ui.Context, p palette, id *identity.Identity) {
	// 自适应主题的数字身份卡主卡面（与弹窗浅色/深色主题统一协调）
	badgeTextColor := ui.Hex("#059669")
	if p.dark {
		badgeTextColor = ui.Hex("#34d399")
	}
	ui.Column(c.Key("id-hero-card")).FillWidth().Padding(18, 20, 18, 20).Radius(14).Gap(12).
		Background(p.bg).Border(1, p.hairline).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "FLASHVCP IDENTITY").FontSize(11).FontWeight(600).TextColor(p.muted)
			ui.Spacer(c)
			ui.Box(c).Padding(2, 8, 2, 8).Radius(999).Background(ui.Hex("#10b981").Alpha(0.12)).Children(func() {
				ui.Text(c, "● 已加密激活").FontSize(11).FontWeight(600).TextColor(badgeTextColor)
			})
		})

		addr := "正在生成..."
		if id != nil {
			addr = id.Address
		}
		ui.Text(c, addr).FontSize(13).FontWeight(600).TextColor(p.text)

		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if id != nil {
				copyBtn := ui.ButtonBase(c.Key("id-copy-addr")).Height(28).PaddingX(10).Radius(7).
					Background(p.card).Border(1, p.hairline).Center().FocusRing(false)
				copyBtn.Children(func() {
					ui.Text(c, "复制地址").FontSize(11.5).FontWeight(500).TextColor(p.text)
				})
				if copyBtn.Clicked() {
					_ = copyText(id.Address)
					a.cloudSyncStatus = "已复制身份卡地址"
				}

				syncLabel := "✓ 已自动同步"
				if a.cloudSyncBusy {
					syncLabel = "同步中..."
				}
				syncBtn := ui.ButtonBase(c.Key("id-sync-now")).Height(28).PaddingX(10).Radius(7).
					Background(p.card).Border(1, p.hairline).Center().FocusRing(false)
				syncBtn.Children(func() {
					ui.Text(c, syncLabel).FontSize(11.5).FontWeight(500).TextColor(badgeTextColor)
				})
				if syncBtn.Clicked() && !a.cloudSyncBusy {
					a.syncCloudProgressAsync()
				}

				ui.Spacer(c)

				qrLabel := "手机扫码同步"
				if a.cloudShowSyncQR {
					qrLabel = "收起扫码"
				}
				qrBtn := ui.ButtonBase(c.Key("id-toggle-sync-qr")).Height(28).PaddingX(10).Radius(7).
					Background(p.card).Border(1, p.hairline).Center().FocusRing(false)
				qrBtn.Children(func() {
					ui.Text(c, qrLabel).FontSize(11.5).FontWeight(500).TextColor(p.text)
				})
				if qrBtn.Clicked() {
					a.cloudShowSyncQR = !a.cloudShowSyncQR
					if a.cloudShowSyncQR {
						a.cloudShowMnemonic = false
						a.startDesktopQRAuthSession()
					}
				}

				mnLabel := "备份身份卡"
				if a.cloudShowMnemonic {
					mnLabel = "收起备份"
				}
				mnBtn := ui.ButtonBase(c.Key("id-toggle-mnemonic")).Height(28).PaddingX(10).Radius(7).
					Background(p.card).Border(1, p.hairline).Center().FocusRing(false)
				mnBtn.Children(func() {
					ui.Text(c, mnLabel).FontSize(11.5).FontWeight(500).TextColor(p.text)
				})
				if mnBtn.Clicked() {
					a.cloudShowMnemonic = !a.cloudShowMnemonic
					if a.cloudShowMnemonic {
						a.cloudShowSyncQR = false
					}
				}

				saveCardBtn := ui.ButtonBase(c.Key("id-save-card-png")).Height(28).PaddingX(10).Radius(7).
					Background(p.card).Border(1, p.hairline).Center().FocusRing(false)
				saveCardBtn.Children(func() {
					ui.Text(c, "另存身份卡").FontSize(11.5).FontWeight(500).TextColor(p.text)
				})
				if saveCardBtn.Clicked() {
					a.saveCloudIdentityCardAs(id)
				}
			}
		})
	})

	if a.cloudSyncStatus != "" {
		ui.Text(c, a.cloudSyncStatus).FontSize(11.5).TextColor(p.muted)
	}

	// 手机扫码同步到电脑（动态授权码，复用 /api/v3/auth/qr/create & poll）
	if a.cloudShowSyncQR && id != nil {
		ui.Column(c.Key("id-sync-qr-wrap")).FillWidth().Padding(14).Radius(12).Background(p.bg).Border(1, p.hairline).
			AlignItems(ui.Center).Gap(8).Children(func() {
			if a.cloudQrBusy && a.cloudSyncQRCode == nil {
				ui.Text(c, "正在生成手机扫码授权码...").FontSize(12).TextColor(p.muted)
			} else if a.cloudQrErr != "" {
				ui.Text(c, a.cloudQrErr).FontSize(12).TextColor(ui.Hex("#ef4444"))
				if a.cinemaButton(c.Key("id-qr-retry"), "重新生成", false).Clicked() {
					a.startDesktopQRAuthSession()
				}
			} else if code := a.cloudSyncQRCode; code != nil {
				ui.Box(c).Size(156, 156).Radius(10).Background(ui.RGB(255, 255, 255)).Border(1, p.hairline).Center().Children(func() {
					ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).
						Draw(func(pt *ui.Painter, r ui.Rect) { drawQR(pt, r, code, 10) })
				})
				ui.Text(c, "打开手机 App「扫一扫」，将手机主卡与记录同步到此电脑").FontSize(12).FontWeight(600).TextColor(p.text)
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "等待手机确认授权...").FontSize(11).TextColor(ui.Hex("#10b981"))
					if a.cinemaButton(c.Key("id-qr-refresh"), "刷新二维码", false).Clicked() {
						a.startDesktopQRAuthSession()
					}
				})
			}
		})
	} else if a.cloudShowMnemonic && id != nil {
		ui.Column(c.Key("id-mnemonic-box")).FillWidth().Padding(14, 16, 14, 16).Radius(12).Gap(8).
			Background(p.accent.Alpha(0.08)).Border(1, p.accent.Alpha(0.25)).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "12 词加密助记词").FontSize(11.5).FontWeight(600).TextColor(p.accent)
				ui.Spacer(c)
				if a.cinemaButton(c.Key("id-copy-mnemonic"), "复制助记词", false).Clicked() {
					_ = copyText(id.Mnemonic)
					a.cloudSyncStatus = "已复制 12 词助记词，请妥善保管"
				}
			})
			ui.Text(c, id.Mnemonic).FontSize(12.5).FontWeight(500).TextColor(p.text)

			ui.Box(c).FillWidth().Height(1).Background(p.hairline)

			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "加密私钥 (Hex)").FontSize(11.5).FontWeight(600).TextColor(p.accent)
				ui.Spacer(c)
				if a.cinemaButton(c.Key("id-copy-privkey"), "复制私钥", false).Clicked() {
					_ = copyText(id.PrivateKeyHex())
					a.cloudSyncStatus = "已复制加密私钥，切勿泄露给他人"
				}
			})
			ui.Text(c, id.PrivateKeyHex()).FontSize(11.5).TextColor(p.muted).MaxLines(2)

			ui.Box(c).FillWidth().Height(1).Background(p.hairline)

			ui.Text(c, "换机恢复身份卡（电脑 → 新手机）").FontSize(11.5).FontWeight(600).TextColor(p.accent)
			if a.cloudBackupQRAddr != id.Address || a.cloudBackupQRCode == nil {
				if qrPayload, err := id.ExportCompactBase64(identityCardCompactPassword); err == nil && qrPayload != "" {
					if code, err := qr.Encode(qrPayload, qr.M); err == nil {
						a.cloudBackupQRAddr = id.Address
						a.cloudBackupQRCode = code
					}
				}
			}
			if bCode := a.cloudBackupQRCode; bCode != nil {
				ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(108, 108).Radius(8).Background(ui.RGB(255, 255, 255)).Border(1, p.hairline).Center().Children(func() {
						ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).
							Draw(func(pt *ui.Painter, r ui.Rect) { drawQR(pt, r, bCode, 8) })
					})
					ui.Column(c).Grow(1).Gap(4).Children(func() {
						ui.Text(c, "在新手机「账号凭证 → 扫码恢复」扫描此码").FontSize(11.5).FontWeight(500).TextColor(p.text)
						ui.Text(c, "注意：扫码后将用电脑主卡覆盖该手机的原身份。").FontSize(11).TextColor(p.muted)
					})
				})
			}
		})
	}

	// 换机 / 导入已有身份卡
	ui.Column(c.Key("id-import-box")).FillWidth().Padding(14, 16, 14, 16).Radius(12).Gap(8).
		Background(p.bg).Border(1, p.hairline).Children(func() {
		ui.Text(c, "在其他设备已有身份卡？导入即可合并云端进度").FontSize(12).FontWeight(500).TextColor(p.text)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.TextInputBase(c.Key("id-import-input"), &a.cloudImportInput).
				Placeholder("粘贴其他设备复制的身份码或助记词").
				Grow(1).Height(34).PaddingX(10).Radius(8).Background(p.card).Border(1, p.hairline)
			importClicked := a.cinemaButton(c.Key("id-import-btn"), "导入切换", false).Clicked()
			imageClicked := a.cinemaButton(c.Key("id-import-image-btn"), "导入二维码图片", false).Clicked()
			if importClicked || imageClicked {
				var imported *identity.Identity
				var err error
				if imageClicked {
					home, _ := os.UserHomeDir()
					paths, dErr := mygo.Dialog.Open(mygo.OpenDialogOptions{
						Title:       "选择身份卡 PNG 或身份二维码图片",
						DefaultPath: filepath.Join(home, "Desktop"),
						ButtonLabel: "打开",
						Filters: []mygo.FileFilter{
							{Name: "身份卡/二维码图片", Extensions: []string{"png", "jpg", "jpeg"}},
						},
					})
					if dErr == nil && len(paths) > 0 {
						rawImg, rErr := os.ReadFile(paths[0])
						if rErr != nil {
							a.cloudImportErr = "读取图片失败: " + rErr.Error()
						} else if imported, err = importIdentityFromImageBytesWithPassword(rawImg, a.cloudImportPass); err != nil {
							if errors.Is(err, errProtectedCardNeedsPassword) {
								a.cloudImportNeedsPass = true
								a.cloudImportPendingRaw = rawImg
							}
							a.cloudImportErr = err.Error()
						}
					}
					if imported == nil {
						if err == nil {
							err = errors.New("cancelled")
						}
					}
				} else {
					a.cloudImportPendingRaw = nil
					imported, err = parseIdentityPayloadWithPassword(a.cloudImportInput, a.cloudImportPass)
					if errors.Is(err, errProtectedCardNeedsPassword) {
						a.cloudImportNeedsPass = true
					}
				}
				if err != nil {
					if errors.Is(err, errProtectedCardNeedsPassword) || strings.Contains(err.Error(), "保护口令错误") {
						a.cloudImportErr = err.Error()
					} else if imageClicked {
						// 取消选择或已写入具体错误，无需覆盖
					} else {
						a.cloudImportErr = "助记词或身份卡格式无效，请检查空格与拼写"
					}
				} else {
					a.applyImportedIdentity(imported, "已切换新身份卡，正在拉取云端记录...")
				}
			}
		})
		if a.cloudImportNeedsPass {
			ui.Row(c.Key("id-import-pass-row")).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.TextInputBase(c.Key("id-import-pass-input"), &a.cloudImportPass).
					Placeholder("这张身份卡加了锁，请输入密码解锁").
					Grow(1).Height(32).PaddingX(10).Radius(8).Background(p.card).Border(1, ui.Hex("#f59e0b"))
				if a.cinemaButton(c.Key("id-import-unlock-btn"), "解密导入", true).Clicked() {
					var imported *identity.Identity
					var err error
					if len(a.cloudImportPendingRaw) > 0 {
						imported, err = importIdentityFromImageBytesWithPassword(a.cloudImportPendingRaw, a.cloudImportPass)
					} else {
						imported, err = parseIdentityPayloadWithPassword(a.cloudImportInput, a.cloudImportPass)
					}
					if err != nil {
						a.cloudImportErr = err.Error()
					} else if imported != nil {
						_ = identity.SaveToLocalStore(identityStateRoot(), imported)
						a.cloudIdentity = imported
						if a.nodeService != nil {
							a.nodeService.activeIdentity = imported
							a.nodeService.username = imported.Address
						}
						a.cloudImportErr = ""
						a.cloudImportInput = ""
						a.cloudImportPass = ""
						a.cloudImportNeedsPass = false
						a.cloudImportPendingRaw = nil
						a.cloudDevices = nil
						a.cloudDeviceLimitHit = false
						a.cloudSyncStatus = "已切换身份卡，正在合并云端进度…"
						a.syncCloudProgressAsync()
					}
				}
			})
		}
		if a.cloudImportErr != "" {
			ui.Text(c, a.cloudImportErr).FontSize(11.5).TextColor(ui.Hex("#ef4444"))
		}
	})
}

func (a *app) renderIdentityDevicesTab(c *ui.Context, p palette, maxDevs int) {
	ui.Column(c.Key("id-devices-box")).FillWidth().Padding(14, 16, 14, 16).Radius(12).Gap(10).
		Background(p.bg).Border(1, p.hairline).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "同卡多端设备管理").FontSize(13).FontWeight(600).TextColor(p.text)
			ui.Spacer(c)
			ui.Textf(c, "已绑定 %d / %d 台", len(a.cloudDevices), maxDevs).FontSize(12).FontWeight(500).TextColor(p.accent)
		})
		if a.cloudDeviceLimitHit {
			ui.Text(c, "设备数已达 5 台上限，请先踢出旧设备后再同步").FontSize(11.5).TextColor(ui.Hex("#ef4444"))
		}
		if len(a.cloudDevices) == 0 {
			ui.Text(c, "正在同步设备列表...").FontSize(12).TextColor(p.muted)
		}
		for _, d := range a.cloudDevices {
			dev := d
			ui.Row(c.Key("dev-"+dev.DeviceID)).FillWidth().Padding(10, 12, 10, 12).Radius(8).
				Background(p.card).Border(1, p.hairline).AlignItems(ui.Center).Gap(10).Children(func() {
				label := dev.DeviceName
				if label == "" {
					label = dev.DeviceID
				}
				ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(p.text).MaxLines(1)
					sub := dev.Platform
					if dev.DeviceID == a.cloudDeviceID {
						sub += " · 当前设备"
					}
					ui.Text(c, sub).FontSize(11).TextColor(p.muted).MaxLines(1)
				})
				if dev.DeviceID == a.cloudDeviceID {
					ui.Box(c).Padding(2, 8, 2, 8).Radius(999).Background(p.accent.Alpha(0.12)).Children(func() {
						ui.Text(c, "本机").FontSize(11).FontWeight(500).TextColor(p.accent)
					})
				} else {
					if a.cinemaButton(c.Key("kick-"+dev.DeviceID), "踢出", false).Clicked() {
						go a.removeBoundDevice(dev.DeviceID)
					}
				}
			})
		}
	})
}

func (a *app) renderIdentityReferralTab(c *ui.Context, p palette) {
	eng := a.cloudEngagement
	target := eng.TargetSeconds
	if target <= 0 {
		target = 3600
	}
	mins := eng.TotalSeconds / 60
	targetMins := target / 60
	pct := float32(eng.TotalSeconds) / float32(target)
	if pct > 1 {
		pct = 1
	} else if pct < 0 {
		pct = 0
	}

	// 60分钟全品类有效活跃进度条
	ui.Column(c.Key("id-engagement-box")).FillWidth().Padding(14, 16, 14, 16).Radius(12).Gap(8).
		Background(p.bg).Border(1, p.hairline).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "有效观影/听歌激活门槛").FontSize(13).FontWeight(600).TextColor(p.text)
			ui.Spacer(c)
			if eng.Qualified {
				ui.Text(c, "已满 60 分钟 · 已达标").FontSize(12).FontWeight(600).TextColor(ui.Hex("#10b981"))
			} else {
				ui.Textf(c, "%d / %d 分钟", mins, targetMins).FontSize(12).FontWeight(600).TextColor(p.accent)
			}
		})
		ui.Box(c).FillWidth().Height(6).Radius(3).Background(p.cardShade).Children(func() {
			if pct > 0 {
				barW := pct * 420
				if barW < 6 {
					barW = 6
				}
				ui.Box(c).Width(barW).Height(6).Radius(3).Background(p.accent)
			}
		})
		ui.Text(c, "短剧 · 短视频 · 影视 · 音乐全品类均计入，免手机/邮箱防刷分").FontSize(11).TextColor(p.muted)
	})

	// 推广统计与绑定卡片
	ref := a.cloudReferral
	ui.Column(c.Key("id-referral-box")).FillWidth().Padding(14, 16, 14, 16).Radius(12).Gap(10).
		Background(p.bg).Border(1, p.hairline).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			title := "我的推广码（T+1 结算）"
			if a.cloudEntitlement.VIPActive {
				title = fmt.Sprintf("我的推广码 · VIP 权益生效中 (%d天)", a.cloudEntitlement.TotalRewardDays)
			}
			ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(p.text)
			ui.Spacer(c)
			if ref.ShareCode != "" {
				if a.cinemaButton(c.Key("copy-ref-code"), "复制 "+ref.ShareCode, true).Clicked() {
					_ = copyText(ref.ShareCode)
					a.cloudSyncStatus = "已复制我的推广邀请码 " + ref.ShareCode
				}
			}
		})

		ui.Row(c).FillWidth().Gap(8).Children(func() {
			stats := []struct {
				label string
				val   string
			}{
				{"待达标", fmt.Sprintf("%d", ref.PendingCount)},
				{"观察期", fmt.Sprintf("%d", ref.VerifiedCount)},
				{"已到账", fmt.Sprintf("%d 天", ref.TotalRewardDays)},
			}
			for _, st := range stats {
				s := st
				ui.Column(c).Grow(1).Padding(10).Radius(8).Background(p.card).Border(1, p.hairline).AlignItems(ui.Center).Gap(2).Children(func() {
					ui.Text(c, s.val).FontSize(15).FontWeight(700).TextColor(p.text)
					ui.Text(c, s.label).FontSize(11).TextColor(p.muted)
				})
			}
		})

		if ref.InvitedByCode == "" {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.TextInputBase(c.Key("ref-bind-input"), &a.cloudInviterInput).
					Placeholder("输入好友邀请码（选填，一机仅限一次）").
					Grow(1).Height(34).PaddingX(10).Radius(8).Background(p.card).Border(1, p.hairline)
				if a.cinemaButton(c.Key("ref-bind-btn"), "绑定", false).Clicked() {
					go a.bindReferralCode(a.cloudInviterInput)
				}
			})
		} else {
			ui.Textf(c, "已绑定推荐人：%s", ref.InvitedByCode).FontSize(12).TextColor(ui.Hex("#10b981"))
		}
		if a.cloudInviterStatus != "" {
			ui.Text(c, a.cloudInviterStatus).FontSize(11.5).TextColor(p.accent)
		}
	})
}

func (a *app) registerCurrentDevice() {
	id := a.ensureLocalIdentityCard()
	if id == nil {
		return
	}
	host, _ := os.Hostname()
	if host == "" {
		host = "FlashMusic Desktop"
	}
	payload := map[string]any{
		"identityId": id.Address,
		"deviceId":   a.cloudDeviceID,
		"deviceName": host,
		"platform":   runtime.GOOS,
	}
	raw, _ := json.Marshal(payload)
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Post(a.cloudGatewayBaseURL()+"/api/v1/user/devices/register", "application/json", bytes.NewReader(raw))
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var parsed struct {
		Code int `json:"code"`
		Data struct {
			MaxDevices int                `json:"maxDevices"`
			Devices    []cloudBoundDevice `json:"devices"`
		} `json:"data"`
	}
	if json.NewDecoder(resp.Body).Decode(&parsed) == nil {
		a.post(func() {
			a.cloudMaxDevices = parsed.Data.MaxDevices
			a.cloudDevices = parsed.Data.Devices
			a.cloudDeviceLimitHit = parsed.Code == 409
			a.redraw()
		})
	}
}

func (a *app) removeBoundDevice(targetDeviceID string) {
	id := a.ensureLocalIdentityCard()
	if id == nil || targetDeviceID == "" {
		return
	}
	payload := map[string]any{
		"identityId":     id.Address,
		"targetDeviceId": targetDeviceID,
	}
	raw, _ := json.Marshal(payload)
	client := &http.Client{Timeout: 8 * time.Second}
	req, err := http.NewRequest(http.MethodPost, a.cloudGatewayBaseURL()+"/api/v1/user/devices/remove", bytes.NewReader(raw))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	signIdentityRequest(req, id, raw)
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	a.registerCurrentDevice()
}

func (a *app) fetchReferralDashboard() {
	id := a.ensureLocalIdentityCard()
	if id == nil {
		return
	}
	u := fmt.Sprintf("%s/api/v1/user/referral/dashboard?identityId=%s", a.cloudGatewayBaseURL(), url.QueryEscape(id.Address))
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Get(u)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var parsed struct {
		Code int                    `json:"code"`
		Data cloudReferralDashboard `json:"data"`
	}
	if json.NewDecoder(resp.Body).Decode(&parsed) == nil && parsed.Code == 0 {
		a.post(func() {
			a.cloudReferral = parsed.Data
			a.redraw()
		})
	}
}

func (a *app) bindReferralCode(code string) {
	id := a.ensureLocalIdentityCard()
	clean := strings.TrimSpace(code)
	if id == nil || clean == "" {
		return
	}
	hwFP, isEmu := resolveDesktopHardwareFingerprint()
	payload := map[string]any{
		"identityId":        id.Address,
		"deviceId":          a.cloudDeviceID,
		"deviceFingerprint": hwFP,
		"isEmulator":        isEmu,
		"inviterCode":       clean,
	}
	raw, _ := json.Marshal(payload)
	client := &http.Client{Timeout: 8 * time.Second}
	req, err := http.NewRequest(http.MethodPost, a.cloudGatewayBaseURL()+"/api/v1/user/referral/bind", bytes.NewReader(raw))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	signIdentityRequest(req, id, raw)
	resp, err := client.Do(req)
	if err != nil {
		a.post(func() { a.cloudInviterStatus = "网络异常，请稍后重试" })
		return
	}
	defer resp.Body.Close()
	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if json.NewDecoder(resp.Body).Decode(&parsed) == nil {
		a.post(func() {
			if parsed.Code == 0 {
				a.cloudInviterInput = ""
				a.cloudInviterStatus = "绑定成功（待观影/听歌满 60 分钟后激活，T+1 释放奖励）"
				go a.fetchReferralDashboard()
			} else {
				a.cloudInviterStatus = "无法绑定：" + parsed.Message
			}
			a.redraw()
		})
	}
}

func (a *app) fetchEntitlementStatus() {
	id := a.ensureLocalIdentityCard()
	if id == nil {
		return
	}
	u := fmt.Sprintf("%s/api/v1/user/entitlement/status?identityId=%s", a.cloudGatewayBaseURL(), url.QueryEscape(id.Address))
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Get(u)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var parsed struct {
		Code int                    `json:"code"`
		Data cloudEntitlementStatus `json:"data"`
	}
	if json.NewDecoder(resp.Body).Decode(&parsed) == nil && parsed.Code == 0 {
		a.post(func() {
			a.cloudEntitlement = parsed.Data
			a.redraw()
		})
	}
}

func (a *app) saveCloudIdentityCardAs(id *identity.Identity) {
	if id == nil {
		a.cloudSyncStatus = "当前尚无可用身份卡"
		return
	}
	prefix := id.Address
	if len(prefix) > 10 {
		prefix = prefix[:10]
	}
	home, _ := os.UserHomeDir()
	defaultTarget := filepath.Join(home, "Desktop", fmt.Sprintf("FlashMusic_Identity_%s.png", prefix))
	targetPath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "另存统一加密身份卡",
		DefaultPath: defaultTarget,
		ButtonLabel: "另存为",
		Filters: []mygo.FileFilter{
			{Name: "PNG 图像", Extensions: []string{"png"}},
		},
	})
	if err != nil || targetPath == "" {
		return
	}
	cardPng, err := identity.RenderIdentityCard(id, identityCardCompactPassword)
	if err != nil {
		a.cloudSyncStatus = "生成身份卡图片失败: " + err.Error()
		return
	}
	if err := os.WriteFile(targetPath, cardPng, 0644); err != nil {
		a.cloudSyncStatus = "保存身份卡图片失败: " + err.Error()
		return
	}
	a.cloudSyncStatus = "身份卡已另存至: " + targetPath
	a.toast = "主权身份卡已另存为 PNG 图片"
}

func (a *app) applyImportedIdentity(imported *identity.Identity, statusMsg string) {
	if imported == nil {
		return
	}
	_ = identity.SaveToLocalStore(identityStateRoot(), imported)
	a.cloudIdentity = imported
	if a.nodeService != nil {
		a.nodeService.activeIdentity = imported
		a.nodeService.username = imported.Address
	}
	a.cloudImportErr = ""
	a.cloudImportInput = ""
	a.cloudImportPass = ""
	a.cloudImportNeedsPass = false
	a.cloudImportPendingRaw = nil
	a.cloudDevices = nil
	a.cloudDeviceLimitHit = false
	a.cloudReferral = cloudReferralDashboard{}
	a.cloudEngagement = cloudEngagementSummary{}
	a.cloudInviterStatus = ""
	a.cloudSyncStatus = statusMsg
	a.syncCloudProgressAsync()
	go a.registerCurrentDevice()
}

func (a *app) startDesktopQRAuthSession() {
	a.cloudQrBusy = true
	a.cloudQrErr = ""
	a.cloudQrTicket = ""
	a.cloudQrPayload = ""
	a.cloudSyncQRCode = nil
	a.cloudQrPolling = false

	base := a.cloudGatewayBaseURL()
	go func() {
		client := &http.Client{Timeout: 8 * time.Second}
		resp, err := client.Post(base+"/api/v3/auth/qr/create", "application/json", strings.NewReader(`{"platform":"desktop"}`))
		if err != nil {
			a.post(func() {
				a.cloudQrBusy = false
				a.cloudQrErr = "获取授权码失败，请检查网络"
				a.redraw()
			})
			return
		}
		defer resp.Body.Close()

		var createRes struct {
			Code int `json:"code"`
			Data struct {
				Ticket    string `json:"ticket"`
				QrPayload string `json:"qrPayload"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&createRes); err != nil || createRes.Code != 0 || createRes.Data.Ticket == "" || createRes.Data.QrPayload == "" {
			a.post(func() {
				a.cloudQrBusy = false
				a.cloudQrErr = "生成授权码失败，请重试"
				a.redraw()
			})
			return
		}

		ticket := createRes.Data.Ticket
		payload := createRes.Data.QrPayload
		code, qrErr := qr.Encode(payload, qr.M)
		if qrErr != nil || code == nil {
			a.post(func() {
				a.cloudQrBusy = false
				a.cloudQrErr = "生成二维码矩阵失败"
				a.redraw()
			})
			return
		}

		a.post(func() {
			a.cloudQrBusy = false
			a.cloudQrTicket = ticket
			a.cloudQrPayload = payload
			a.cloudSyncQRCode = code
			a.cloudQrPolling = true
			a.redraw()
		})

		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()

		for range ticker.C {
			stateCh := make(chan bool, 1)
			a.post(func() {
				stateCh <- ((!a.cloudIdentityOpen && !a.firstRunIdentityOpen) || !a.cloudShowSyncQR || a.cloudQrTicket != ticket)
			})
			select {
			case stopPoll := <-stateCh:
				if stopPoll {
					return
				}
			case <-time.After(2 * time.Second):
				return
			}

			pollURL := fmt.Sprintf("%s/api/v3/auth/qr/poll?ticket=%s", base, url.QueryEscape(ticket))
			pResp, pErr := client.Get(pollURL)
			if pErr != nil {
				continue
			}
			var pollRes struct {
				Code int `json:"code"`
				Data struct {
					Status       string `json:"status"`
					IdentityData *struct {
						CompactCard string `json:"compactCard"`
						NodeAddress string `json:"nodeAddress"`
					} `json:"identityData"`
				} `json:"data"`
			}
			decErr := json.NewDecoder(pResp.Body).Decode(&pollRes)
			pResp.Body.Close()
			if decErr != nil || pollRes.Code != 0 {
				continue
			}

			switch pollRes.Data.Status {
			case "EXPIRED":
				a.post(func() {
					if a.cloudQrTicket == ticket {
						a.cloudQrPolling = false
						a.cloudQrErr = "授权二维码已过期，请点击重新生成"
						a.cloudSyncQRCode = nil
						a.redraw()
					}
				})
				return
			case "AUTHORIZED":
				card := ""
				if pollRes.Data.IdentityData != nil {
					card = strings.TrimSpace(pollRes.Data.IdentityData.CompactCard)
				}
				if card == "" {
					a.post(func() {
						if a.cloudQrTicket == ticket {
							a.cloudQrPolling = false
							a.cloudQrErr = "手机端未传回有效身份卡"
							a.redraw()
						}
					})
					return
				}
				imported, impErr := identity.ImportFromCompactBase64(card, identityCardCompactPassword)
				if impErr != nil || imported == nil {
					a.post(func() {
						if a.cloudQrTicket == ticket {
							a.cloudQrPolling = false
							a.cloudQrErr = "解密手机身份卡失败"
							a.redraw()
						}
					})
					return
				}
				a.post(func() {
					if a.cloudQrTicket == ticket {
						a.cloudQrPolling = false
						a.cloudShowSyncQR = false
						a.firstRunIdentityOpen = false
						a.firstRunIdentityScan = false
						a.cloudSyncQRCode = nil
						a.cloudQrTicket = ""
						a.applyImportedIdentity(imported, "已通过手机扫码同步主卡，正在合并云端记录...")
						a.redraw()
					}
				})
				return
			}
		}
	}()
}

// firstRunIdentityModal 在首次安装且本地尚无身份卡时展示非强制引导弹窗：
// 默认直接呈现手机扫码同步二维码（避免双端数据割裂），同时允许一键默认创建新卡进入。
func (a *app) firstRunIdentityModal(c *ui.Context) {
	if !a.firstRunIdentityOpen {
		if a.firstRunIdentityPrompted && !a.hasLocalIdentityCard() {
			a.firstRunIdentityPrompted = false
			a.finishFirstRunWithDefaultCard()
		}
		return
	}
	p := a.pal

	ui.DialogBase(c.Key("first-run-identity-modal"), &a.firstRunIdentityOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.52))
		panel.Width(480).Padding(22, 24, 22, 24).Radius(18).Gap(14).
			Background(p.card).Border(1, p.hairline).Shadow(0, 24, 60, -12, ui.RGBA(0, 0, 0, 0.35))

		// 标题栏 + 非强制关闭按钮
		ui.Row(c.Key("fr-id-header")).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(3).Children(func() {
				ui.Text(c, "同步手机端身份卡，多端进度不割裂").FontSize(17.5).FontWeight(700).TextColor(p.text)
				ui.Text(c, "检测到本机首次使用，用手机「闪播」扫码即可直接互通歌单与追剧进度").FontSize(12).TextColor(p.muted)
			})
			ui.Spacer(c)
			closeBtn := ui.ButtonBase(c.Key("fr-id-close")).Size(28, 28).Radius(14).Center().FocusRing(false)
			if closeBtn.Hovered() {
				closeBtn.Background(p.hover)
			}
			closeBtn.Children(func() {
				ui.Icon(c, iconX).Size(14, 14).TextColor(p.muted)
			})
			if closeBtn.Clicked() {
				a.firstRunIdentityPrompted = false
				a.finishFirstRunWithDefaultCard()
			}
		})

		// 手机扫码区（默认直接显示）
		ui.Column(c.Key("fr-id-qr-box")).FillWidth().Padding(16).Radius(14).Background(p.bg).Border(1, p.hairline).
			AlignItems(ui.Center).Gap(10).Children(func() {
			if a.cloudQrBusy && a.cloudSyncQRCode == nil {
				ui.Text(c, "正在生成手机扫码授权码...").FontSize(12.5).TextColor(p.muted)
			} else if a.cloudQrErr != "" {
				ui.Text(c, a.cloudQrErr).FontSize(12).TextColor(ui.Hex("#ef4444"))
				if a.cinemaButton(c.Key("fr-qr-retry"), "重新生成二维码", false).Clicked() {
					a.cloudShowSyncQR = true
					a.startDesktopQRAuthSession()
				}
			} else if code := a.cloudSyncQRCode; code != nil {
				ui.Box(c).Size(164, 164).Radius(10).Background(ui.RGB(255, 255, 255)).Border(1, p.hairline).Center().Children(func() {
					ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).
						Draw(func(pt *ui.Painter, r ui.Rect) { drawQR(pt, r, code, 10) })
				})
				ui.Text(c, "打开手机「闪播」→ 点右上角「扫一扫」").FontSize(13).FontWeight(600).TextColor(p.text)
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "等待手机确认授权...").FontSize(11.5).TextColor(ui.Hex("#10b981"))
					if a.cinemaButton(c.Key("fr-qr-refresh"), "刷新二维码", false).Clicked() {
						a.cloudShowSyncQR = true
						a.startDesktopQRAuthSession()
					}
				})
			} else {
				if a.cinemaButton(c.Key("fr-qr-gen"), "生成手机同步二维码", true).Clicked() {
					a.cloudShowSyncQR = true
					a.startDesktopQRAuthSession()
				}
			}
		})

		// 底部非强制操作区：随时可默认创建新卡直接进入
		ui.Column(c.Key("fr-id-actions")).FillWidth().Gap(8).Children(func() {
			ui.PrimaryButton(c.Key("fr-id-default-create"), "还没有手机端？直接新建身份卡进入").FillWidth().
				OnClick(func() {
					a.firstRunIdentityPrompted = false
					a.finishFirstRunWithDefaultCard()
				})
			ui.Text(c, "免手机号 · 私钥仅存于本机 · 后续仍可随时在左上角「身份卡」中扫码合并").
				FontSize(11).TextColor(p.faint)
		})
	})
}
