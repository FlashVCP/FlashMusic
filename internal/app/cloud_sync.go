package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

	"github.com/egoist/mygo/ui"
	"rsc.io/qr"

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

func (a *app) bootstrapIdentityAndCloudSync() {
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

		var localItems []cloudProgressItem
		done := make(chan struct{})
		a.post(func() {
			for _, rec := range a.cinema.records {
				if rec.VodID == "" && rec.Title == "" {
					continue
				}
				localItems = append(localItems, cloudProgressItem{
					MediaType:   "cinema",
					MediaID:     rec.VodID,
					Title:       rec.Title,
					Cover:       rec.Cover,
					Category:    rec.Category,
					Episode:     rec.Episode,
					PositionSec: rec.Seconds,
					DeviceID:    a.cloudDeviceID,
					UpdatedAt:   rec.WatchedAt.UnixMilli(),
				})
			}
			for _, rec := range a.dramaLibrary.records {
				if rec == nil || rec.Drama.ID == 0 || rec.WatchedAt.IsZero() {
					continue
				}
				localItems = append(localItems, cloudProgressItem{
					MediaType:   "drama",
					MediaID:     strconv.FormatInt(rec.Drama.ID, 10),
					Title:       rec.Drama.Title,
					Cover:       resolveDramaCoverURL(&rec.Drama),
					Category:    rec.Drama.Category,
					Episode:     rec.EpisodeIndex,
					PositionSec: rec.Second,
					DeviceID:    a.cloudDeviceID,
					UpdatedAt:   rec.WatchedAt.UnixMilli(),
				})
			}
			close(done)
		})
		<-done

		payload := map[string]any{
			"identityId": id.Address,
			"deviceId":   a.cloudDeviceID,
			"items":      localItems,
		}
		raw, _ := json.Marshal(payload)
		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Post(a.cloudGatewayBaseURL()+"/api/v1/user/progress/sync", "application/json", bytes.NewReader(raw))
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
				Items []cloudProgressItem `json:"items"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil || parsed.Code != 0 {
			a.post(func() {
				a.cloudSyncStatus = "云同步返回异常"
			})
			return
		}

		a.post(func() {
			a.mergeCloudProgressItems(parsed.Data.Items)
			a.cloudSyncStatus = fmt.Sprintf("云同步完成 · %s", time.Now().Format("15:04:05"))
		})
	}()
}

func (a *app) mergeCloudProgressItems(items []cloudProgressItem) {
	if len(items) == 0 {
		return
	}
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

func (a *app) pushSingleCloudProgress(mediaType, mediaID, title, cover, category string, episode int, positionSec float64, watchedAt time.Time) {
	id := a.ensureLocalIdentityCard()
	if id == nil || mediaID == "" {
		return
	}
	if watchedAt.IsZero() {
		watchedAt = time.Now()
	}
	item := cloudProgressItem{
		MediaType:   mediaType,
		MediaID:     mediaID,
		Title:       title,
		Cover:       cover,
		Category:    category,
		Episode:     episode,
		PositionSec: positionSec,
		DeviceID:    a.cloudDeviceID,
		UpdatedAt:   watchedAt.UnixMilli(),
	}
	go func() {
		payload := map[string]any{
			"identityId": id.Address,
			"deviceId":   a.cloudDeviceID,
			"items":      []cloudProgressItem{item},
		}
		raw, _ := json.Marshal(payload)
		client := &http.Client{Timeout: 6 * time.Second}
		resp, err := client.Post(a.cloudGatewayBaseURL()+"/api/v1/user/progress/sync", "application/json", bytes.NewReader(raw))
		if err == nil {
			resp.Body.Close()
		}
	}()
}

// unifiedIdentityModal renders the decentralized identity card & cloud sync management modal.
func (a *app) unifiedIdentityModal(c *ui.Context) {
	if !a.cloudIdentityOpen {
		return
	}
	p := a.pal
	id := a.ensureLocalIdentityCard()

	ui.DialogBase(c.Key("identity-card-modal"), &a.cloudIdentityOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(480).Padding(24, 28, 24, 28).Radius(16).Gap(14).
			Background(p.card).Border(1, p.hairline).Shadow(0, 20, 50, -10, ui.RGBA(0, 0, 0, 0.4))

		ui.Row(c.Key("id-modal-header")).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				ui.Text(c, "去中心化加密身份卡").FontSize(20).FontWeight(800).TextColor(p.text)
				ui.Text(c, "免手机号 · 免密码 · 跨设备统一观影资产凭证").FontSize(12).TextColor(p.muted)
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

		ui.Scroll(c.Key("id-modal-scroll")).MaxHeight(560).FillWidth().Gap(12).Children(func() {
			// 身份卡地址卡片
		ui.Column(c.Key("id-address-box")).Padding(14, 16, 14, 16).Radius(12).Gap(8).
			Background(p.bg).Border(1, p.hairline).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "身份卡 ID").FontSize(12).FontWeight(600).TextColor(p.muted)
				ui.Spacer(c)
				ui.Box(c).Padding(2, 8, 2, 8).Radius(999).Background(ui.Hex("#10b981").Alpha(0.14)).Children(func() {
					ui.Text(c, "本地已加密激活").FontSize(11).FontWeight(650).TextColor(ui.Hex("#10b981"))
				})
			})
			addr := "生成中..."
			if id != nil {
				addr = id.Address
			}
			ui.Text(c, addr).FontSize(12.5).FontWeight(650).TextColor(p.text)

			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if id != nil {
					if a.cinemaButton(c.Key("id-copy-addr"), "复制身份卡 ID", false).Clicked() {
						_ = copyText(id.Address)
						a.cloudSyncStatus = "已复制身份卡地址"
					}
					syncLabel := "立即云同步"
					if a.cloudSyncBusy {
						syncLabel = "同步中..."
					}
					if a.cinemaButton(c.Key("id-sync-now"), syncLabel, true).Clicked() && !a.cloudSyncBusy {
						a.syncCloudProgressAsync()
					}
					backupLabel := "查看助记词备份"
					if a.cloudShowMnemonic {
						backupLabel = "隐藏助记词"
					}
					if a.cinemaButton(c.Key("id-toggle-mnemonic"), backupLabel, false).Clicked() {
						a.cloudShowMnemonic = !a.cloudShowMnemonic
					}
					qrLabel := "同步二维码"
					if a.cloudShowSyncQR {
						qrLabel = "收起二维码"
					}
					if a.cinemaButton(c.Key("id-toggle-sync-qr"), qrLabel, false).Clicked() {
						a.cloudShowSyncQR = !a.cloudShowSyncQR
					}
				}
			})
			if a.cloudShowSyncQR && id != nil {
				if code, err := qr.Encode("FVCP-ID1:"+id.Mnemonic, qr.M); err == nil {
					ui.Column(c.Key("id-sync-qr-wrap")).AlignItems(ui.Center).Gap(6).Padding(8, 0, 4, 0).Children(func() {
						ui.Box(c).Size(156, 156).Radius(12).Background(ui.RGB(255, 255, 255)).Border(1, p.hairline).Center().Children(func() {
							ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).
								Draw(func(pt *ui.Painter, r ui.Rect) { drawQR(pt, r, code, 10) })
						})
						ui.Text(c, "手机端打开「统一身份卡」粘贴或扫码即可秒迁同步").FontSize(11).TextColor(p.faint)
					})
				}
			}
			if a.cloudSyncStatus != "" {
				ui.Text(c, a.cloudSyncStatus).FontSize(11.5).TextColor(p.muted)
			}
		})

		// 60分钟全品类观影活跃度进度条
		eng := a.cloudEngagement
		target := eng.TargetSeconds
		if target <= 0 {
			target = 3600
		}
		mins := eng.TotalSeconds / 60
		targetMins := target / 60
		ui.Column(c.Key("id-engagement-box")).Padding(12, 16, 12, 16).Radius(12).Gap(6).
			Background(p.bg).Border(1, p.hairline).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "推荐推广有效活跃时长").FontSize(12.5).FontWeight(700).TextColor(p.text)
				ui.Spacer(c)
				if eng.Qualified {
					ui.Text(c, "已满 60 分钟 · 已达标").FontSize(12).FontWeight(700).TextColor(ui.Hex("#10b981"))
				} else {
					ui.Textf(c, "已累计 %d / %d 分钟", mins, targetMins).FontSize(12).FontWeight(650).TextColor(p.accent)
				}
			})
			ui.Text(c, "刷短剧、短视频、院线影视、听音乐均计入有效时长，免手机/邮箱防刷分").FontSize(11).TextColor(p.faint)
		})

		// 已绑定设备列表 (最多 5 台)
		maxDevs := a.cloudMaxDevices
		if maxDevs <= 0 {
			maxDevs = 5
		}
		ui.Column(c.Key("id-devices-box")).Padding(12, 16, 12, 16).Radius(12).Gap(8).
			Background(p.bg).Border(1, p.hairline).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "已绑定设备").FontSize(12.5).FontWeight(700).TextColor(p.text)
				ui.Spacer(c)
				ui.Textf(c, "%d / %d 台", len(a.cloudDevices), maxDevs).FontSize(12).FontWeight(650).TextColor(p.muted)
			})
			if a.cloudDeviceLimitHit {
				ui.Text(c, "设备数已达 5 台上限，请先移除一台旧设备后再同步").FontSize(11.5).TextColor(ui.Hex("#ef4444"))
			}
			for _, d := range a.cloudDevices {
				dev := d
				ui.Row(c.Key("dev-"+dev.DeviceID)).AlignItems(ui.Center).Gap(8).Children(func() {
					label := dev.DeviceName
					if label == "" {
						label = dev.DeviceID
					}
					if dev.DeviceID == a.cloudDeviceID {
						label += "（本机）"
					}
					ui.Text(c, label).FontSize(12).TextColor(p.text).Grow(1).MaxLines(1)
					ui.Text(c, dev.Platform).FontSize(11).TextColor(p.faint)
					if dev.DeviceID != a.cloudDeviceID {
						if a.cinemaButton(c.Key("kick-"+dev.DeviceID), "踢出", false).Clicked() {
							go a.removeBoundDevice(dev.DeviceID)
						}
					}
				})
			}
		})

		// 推广激励与防作弊看板
		ref := a.cloudReferral
		ui.Column(c.Key("id-referral-box")).Padding(12, 16, 12, 16).Radius(12).Gap(8).
			Background(p.bg).Border(1, p.hairline).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "推广有礼 · T+1 观察结算").FontSize(12.5).FontWeight(700).TextColor(p.text)
				ui.Spacer(c)
				if ref.ShareCode != "" {
					if a.cinemaButton(c.Key("copy-ref-code"), "邀请码: "+ref.ShareCode, false).Clicked() {
						_ = copyText(ref.ShareCode)
						a.cloudSyncStatus = "已复制我的推广邀请码 " + ref.ShareCode
					}
				}
			})
			ui.Textf(c, "待达标(Pending): %d  ·  观察期(Verified): %d  ·  已到账奖励: %d 天",
				ref.PendingCount, ref.VerifiedCount, ref.TotalRewardDays).FontSize(11.5).TextColor(p.muted)
			if ref.InvitedByCode == "" {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.TextInputBase(c.Key("ref-bind-input"), &a.cloudInviterInput).
						Placeholder("输入好友邀请码（选填，一机仅限一次）").
						Grow(1).Height(32).PaddingX(10).Radius(8).Background(p.card).Border(1, p.hairline)
					if a.cinemaButton(c.Key("ref-bind-btn"), "绑定邀请码", false).Clicked() {
						go a.bindReferralCode(a.cloudInviterInput)
					}
				})
			} else {
				ui.Textf(c, "已绑定推荐人：%s", ref.InvitedByCode).FontSize(11.5).TextColor(ui.Hex("#10b981"))
			}
			if a.cloudInviterStatus != "" {
				ui.Text(c, a.cloudInviterStatus).FontSize(11.5).TextColor(p.accent)
			}
		})

		// 助记词备份展示
		if a.cloudShowMnemonic && id != nil {
			ui.Column(c.Key("id-mnemonic-box")).Padding(12, 14, 12, 14).Radius(10).Gap(6).
				Background(p.accent.Alpha(0.08)).Border(1, p.accent.Alpha(0.25)).Children(func() {
				ui.Text(c, "12 词加密恢复助记词（请勿截图外泄，可在其他设备导入同步进度）").FontSize(11.5).FontWeight(650).TextColor(p.accent)
				ui.Text(c, id.Mnemonic).FontSize(12.5).FontWeight(600).TextColor(p.text)
			})
		}

		// 导入恢复已有身份卡
		ui.Column(c.Key("id-import-box")).Gap(6).Children(func() {
			ui.Text(c, "在其他设备已有身份卡？输入 12 词助记词即可合并同步进度").FontSize(12).TextColor(p.muted)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.TextInputBase(c.Key("id-import-input"), &a.cloudImportInput).
					Placeholder("输入 12 个英文助记词（空格分隔）").
					Grow(1).Height(34).PaddingX(10).Radius(8).Background(p.bg).Border(1, p.hairline)
				if a.cinemaButton(c.Key("id-import-btn"), "导入并同步", false).Clicked() {
					cleanMnemonic := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(a.cloudImportInput), "FVCP-ID1:"))
					imported, err := identity.ImportFromMnemonic(cleanMnemonic, "")
					if err != nil {
						a.cloudImportErr = "助记词无效，请检查空格与拼写"
					} else {
						_ = identity.SaveToLocalStore(identityStateRoot(), imported)
						a.cloudIdentity = imported
						if a.nodeService != nil {
							a.nodeService.activeIdentity = imported
							a.nodeService.username = imported.Address
						}
						a.cloudImportErr = ""
						a.cloudImportInput = ""
						a.cloudDevices = nil
						a.cloudDeviceLimitHit = false
						a.cloudReferral = cloudReferralDashboard{}
						a.cloudEngagement = cloudEngagementSummary{}
						a.cloudInviterStatus = ""
						a.cloudSyncStatus = "已切换新身份卡，正在拉取云端记录..."
						a.syncCloudProgressAsync()
					}
				}
			})
			if a.cloudImportErr != "" {
				ui.Text(c, a.cloudImportErr).FontSize(11.5).TextColor(ui.Hex("#ef4444"))
			}
		})

		// 保留网易云音乐账号入口（仅用于音乐个人歌单）
		ui.Row(c.Key("id-netease-link")).AlignItems(ui.Center).Padding(6, 0, 0, 0).Children(func() {
			if a.profile != nil {
				ui.Textf(c, "音乐账号：%s", a.profile.Nickname).FontSize(12).TextColor(p.muted)
			} else {
				ui.Text(c, "如需同步网易云个人歌单，可单独登录音乐账号").FontSize(12).TextColor(p.faint)
			}
			ui.Spacer(c)
			label := "登录网易云"
			if a.profile != nil {
				label = "管理音乐账号"
			}
			if a.cinemaButton(c.Key("id-open-netease"), label, false).Clicked() {
				a.cloudIdentityOpen = false
				if a.profile == nil {
					a.openLogin()
				} else {
					a.accountOpen = true
				}
			}
		})
		})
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
	resp, err := client.Post(a.cloudGatewayBaseURL()+"/api/v1/user/devices/remove", "application/json", bytes.NewReader(raw))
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
	resp, err := client.Post(a.cloudGatewayBaseURL()+"/api/v1/user/referral/bind", "application/json", bytes.NewReader(raw))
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
