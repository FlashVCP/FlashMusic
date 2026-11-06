package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"path/filepath"
	"time"

	"netease-music-mygo/internal/vcp"
)

// The production path reads only explicit native public trust configuration.
// Guest token/proof and private keys never enter settings, player URLs or JS.
func authorizeStationOrigin(ctx context.Context, guest vcp.GuestSessionCredential, selector vcp.OriginSelector) (*vcp.NativeOriginPlayback, error) {
	adapter, err := stationPlaybackAdapter()
	if err != nil {
		return nil, err
	}
	config, err := stationOriginNativeConfig()
	if err != nil {
		return nil, err
	}
	trust := config.trust
	if err != nil {
		return nil, err
	}
	// Refresh actual identity before registration; configuration contributes issuer
	// and realm only, never account/login or principal expiry.
	current, err := adapter.ResolveGuestSession(ctx, selector.OperatorID, guest.Token)
	if err != nil || current.SessionID != guest.Session.SessionID || current.AudienceID != guest.Session.AudienceID {
		return nil, vcp.ErrOriginPlaybackUnavailable
	}
	principal := vcp.OriginDevicePrincipal{AccountID: current.AudienceID, LoginSessionID: current.SessionID, ExpiresAt: current.ExpiresAt}
	dir := config.deviceDir
	if dir == "" {
		return nil, vcp.ErrNativeDeviceUnavailable
	}
	// Per authenticated audience custody avoids a new anonymous audience silently
	// replacing another audience's registration for the same key pair.
	path := filepath.Join(dir, current.SessionID+".dpapi")
	device, err := vcp.OpenNativeOriginDevice(ctx, path)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			device.Close()
		}
	}()
	var raw [32]byte
	if _, err = rand.Read(raw[:]); err != nil {
		return nil, vcp.ErrNativeDeviceUnavailable
	}
	receipt, err := adapter.RegisterOriginDevice(ctx, device, trust.Realm, principal, guest.Token, base64.RawURLEncoding.EncodeToString(raw[:]), config.roots)
	if err != nil {
		return nil, err
	}
	selector.DeviceID = receipt.DeviceID
	// Real preparing status is not playable. Intent may be retried only when the
	// server explicitly reports not-ready; malformed/pin/proof failures are final.
	lastHeartbeat := time.Now()
	deadline := time.Now().Add(120 * time.Second)
	for attempt := 0; attempt < 100 && time.Now().Before(deadline); attempt++ {
		playback, e := adapter.AuthorizeOriginPlayback(ctx, guest.Token, selector, device, trust, principal, receipt, trust.MediaOrigin, config.mediaClient)
		if e == nil {
			ok = true
			return playback, nil
		}
		if !vcp.OriginPreparationPending(e) {
			return nil, e
		}
		if time.Since(lastHeartbeat) >= 5*time.Second {
			pending, renewErr := adapter.RequestGuestPreparation(ctx, selector.OperatorID, guest.Token, selector.CloudDramaID, selector.EpisodeID, selector.ActionID, "h264", false)
			if renewErr != nil {
				return nil, renewErr
			}
			if pending == nil || !pending.PreparationAuthorized || pending.PlaybackEnabled {
				return nil, vcp.ErrOriginPlaybackUnavailable
			}
			lastHeartbeat = time.Now()
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return nil, vcp.ErrOriginPlaybackUnavailable
}
