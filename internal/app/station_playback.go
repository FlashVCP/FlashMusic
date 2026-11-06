package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"

	"netease-music-mygo/internal/vcp"
)

// The UI owns the request generation. Cancellation is not a server detach receipt.
func (a *app) cancelStationPlayback() {
	vm := a.stationCatalog
	if vm == nil {
		return
	}
	vm.playbackGeneration++
	if vm.playbackCancel != nil {
		vm.playbackCancel()
		vm.playbackCancel = nil
	}
	vm.playbackLoading = false
	vm.playbackAction = ""
	vm.preparation = nil
	vm.playbackReady = false
	vm.playbackMetrics = stationOriginMetrics{}
	a.dramaPlaying = false
	if a.stationBridge != nil {
		a.stationBridge.retire()
	}
	if a.stationWeb != nil {
		web := a.stationWeb
		a.stationWeb = nil
		web.Destroy()
	}
	if p := vm.originPlayback; p != nil {
		vm.originPlayback = nil
		p.Invalidate()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = p.Release(ctx)
		}()
	}
}

func (a *app) selectStationEpisode(id string) {
	vm := a.stationCatalog
	if vm == nil || id == vm.selectedEpisodeID {
		return
	}
	for _, episode := range vm.episodes {
		if episode.EpisodeID == id {
			a.cancelStationPlayback()
			vm.selectedEpisodeID = id
			vm.notice = "已选集，点击播放开始准备。"
			return
		}
	}
}

// Only an explicit play gesture prepares media. A preparing response cannot open
// the WebView or become a session, key, gateway, or playback authorization.
func (a *app) startStationPlayback() {
	vm := a.stationCatalog
	if vm == nil || vm.playbackLoading {
		return
	}
	if vm.playbackReady {
		if vm.playbackMetrics.State == "playing" {
			a.stationMediaCommand("pause", 0)
		} else {
			a.stationMediaCommand("play", 0)
		}
		return
	}
	var episodeNumber int
	for _, episode := range vm.episodes {
		if episode.EpisodeID == vm.selectedEpisodeID {
			episodeNumber = episode.EpisodeNumber
			break
		}
	}
	if a.route.page != pageDramas || vm.selectedID == "" || episodeNumber < 1 {
		vm.notice = "请先选择可用集数。"
		return
	}
	if vm.createGuest == nil || vm.resolveGuest == nil || vm.prepareGuest == nil {
		vm.notice = "播放准备服务暂不可用。"
		return
	}
	if vm.playbackAction == "" {
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			vm.notice = "无法创建播放动作，请重试。"
			return
		}
		vm.playbackAction = hex.EncodeToString(nonce[:])
	}
	vm.playbackGeneration++
	generation := vm.playbackGeneration
	operator, drama, episode, action := vm.operatorID, vm.selectedID, vm.selectedEpisodeID, vm.playbackAction
	guest, hasGuest := vm.guest, vm.guestValid
	create, resolve, prepare, authorize := vm.createGuest, vm.resolveGuest, vm.prepareGuest, vm.authorizeOrigin
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	vm.playbackCancel, vm.playbackLoading, vm.preparation = cancel, true, nil
	vm.notice = "正在请求本集准备…"
	go func() {
		defer cancel()
		var err error
		if !hasGuest {
			guest, err = create(ctx, operator)
		} else {
			var current vcp.GuestSessionInfo
			current, err = resolve(ctx, operator, guest.Token)
			if err == nil && (current.OperatorID != operator || current.SessionID != guest.Session.SessionID || current.AudienceID != guest.Session.AudienceID) {
				err = vcp.ErrStationContractUnavailable
			}
			if err == nil {
				guest.Session = current
			}
		}
		identityOK := err == nil && ctx.Err() == nil && guest.Token != "" && guest.Session.OperatorID == operator && guest.Session.SessionID != "" && guest.Session.AudienceID != "" && guest.Session.SessionID != guest.Session.AudienceID
		var result *vcp.GuestPreparationResult
		if !identityOK && err == nil {
			err = vcp.ErrStationContractUnavailable
		}
		if err == nil {
			result, err = prepare(ctx, operator, guest.Token, drama, episode, action, "h264", false)
		}
		var playback *vcp.NativeOriginPlayback
		if err == nil && result != nil && result.PreparationAuthorized && !result.PlaybackEnabled && authorize != nil {
			playback, err = authorize(ctx, guest, vcp.OriginSelector{OperatorID: operator, CloudDramaID: drama, EpisodeID: episode, ActionID: action})
		}
		if err == nil {
			err = ctx.Err()
		}
		// Snapshot the response before queuing UI work; providers cannot mutate it later.
		var snapshot vcp.GuestPreparationResult
		if result != nil {
			snapshot = *result
		}
		valid := err == nil && playback != nil && result != nil && snapshot.OperatorID == operator && snapshot.CloudDramaID == drama && snapshot.EpisodeID == episode && snapshot.EpisodeNumber == episodeNumber && snapshot.IntentID != "" && snapshot.State == "preparing" && snapshot.SelectedCodec == "h264" && snapshot.PreparationAuthorized && !snapshot.PlaybackEnabled
		releaseLate := func() {
			if playback != nil {
				playback.Invalidate()
				go func() {
					c, stop := context.WithTimeout(context.Background(), 5*time.Second)
					defer stop()
					_ = playback.Release(c)
				}()
			}
		}
		a.post(func() {
			if a.stationCatalog != vm || vm.playbackGeneration != generation || vm.operatorID != operator || vm.selectedID != drama || vm.selectedEpisodeID != episode || a.route.page != pageDramas {
				releaseLate()
				return
			}
			vm.playbackLoading, vm.playbackCancel = false, nil
			if identityOK {
				vm.guest, vm.guestValid = guest, true
			} else if !hasGuest {
				vm.guest, vm.guestValid = vcp.GuestSessionCredential{}, false
			}
			// Inconclusive resolution/transport failures do not replace a prior
			// guest/action. Every retry must verify it again before preparing.
			if !valid {
				releaseLate()
				// Preparation stays metadata, even when explicit native trust is absent.
				if result != nil && snapshot.PreparationAuthorized && !snapshot.PlaybackEnabled {
					vm.preparation = &snapshot
				}
				vm.notice = "本集准备中或原生播放信任配置不可用；尚未加载播放器。"
				return
			}
			vm.preparation = &snapshot
			vm.originPlayback = playback
			if e := stationOriginMount(a, playback, generation); e != nil {
				a.cancelStationPlayback()
				vm.notice = "原生播放器不可用。"
				return
			}
			vm.notice = "播放会话已验证，正在加载固定播放器。"
		})
	}()
}
