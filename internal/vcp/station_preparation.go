package vcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
)

// GuestPreparationResult is preparation-only. It carries no playback capability.
type guestPreparationWire struct {
	OperatorID            string `json:"operatorId"`
	IntentID              string `json:"intentId"`
	CloudDramaID          string `json:"cloudDramaId"`
	EpisodeID             string `json:"episodeId"`
	EpisodeNumber         int    `json:"episodeNumber"`
	State                 string `json:"state"`
	SelectedCodec         string `json:"selectedCodec"`
	PreparationAuthorized *bool  `json:"preparationAuthorized"`
	PlaybackEnabled       *bool  `json:"playbackEnabled"`
}

// GuestPreparationResult is preparation-only. It carries no playback capability.
type GuestPreparationResult struct {
	OperatorID            string `json:"operatorId"`
	IntentID              string `json:"intentId"`
	CloudDramaID          string `json:"cloudDramaId"`
	EpisodeID             string `json:"episodeId"`
	EpisodeNumber         int    `json:"episodeNumber"`
	State                 string `json:"state"`
	SelectedCodec         string `json:"selectedCodec"`
	PreparationAuthorized bool   `json:"preparationAuthorized"`
	PlaybackEnabled       bool   `json:"playbackEnabled"`
}

// RequestGuestPreparation consumes the explicit preparation endpoint, not the
// closed playback intent route. Credentials and stable action are caller-owned
// memory values; a queued result must never initialize a player or authorize CK.
func (a *StationAdapter) RequestGuestPreparation(ctx context.Context, operatorID, token, dramaID, episodeID, action, codec string, supportsHevc bool) (*GuestPreparationResult, error) {
	if ctx == nil || a == nil {
		return nil, stationError("preparation unavailable")
	}
	op, e := normalizeStationIdentity(operatorID)
	if e != nil {
		return nil, e
	}
	drama, e := normalizeStationIdentity(dramaID)
	if e != nil {
		return nil, e
	}
	episode, e := normalizeStationIdentity(episodeID)
	if e != nil {
		return nil, e
	}
	key, e := normalizeStationField(action, 128)
	if e != nil {
		return nil, e
	}
	if !validStationGuestToken(token) || (codec != "h264" && codec != "hevc") || (codec == "hevc" && !supportsHevc) {
		return nil, stationError("invalid preparation input")
	}
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	body, _ := json.Marshal(map[string]any{"clientDevice": map[string]any{"platform": "windows_desktop", "supportsHevc": supportsHevc, "preferredCodec": codec}})
	path := "/api/v1/station/dramas/" + url.PathEscape(drama) + "/episodes/" + url.PathEscape(episode) + "/preparation-intent"
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+path+"?"+url.Values{"operatorId": {op}}.Encode(), bytes.NewReader(body))
	if e != nil {
		return nil, stationError("invalid preparation request")
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-VCP-Operator-ID", op)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Idempotency-Key", key)
	resp, e := a.client.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, stationError("preparation transport unavailable")
	}
	defer resp.Body.Close()
	media, _, mediaErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Content-Range") != "" || len(resp.Header.Values("Content-Range")) != 0 || mediaErr != nil || media != "application/json" {
		return nil, stationError("preparation service rejected request")
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 16*1024+1))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if e != nil || len(raw) > 16*1024 {
		return nil, stationError("invalid preparation response")
	}
	var envelope struct {
		Code    *int            `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if strictStationJSON(raw, &envelope) != nil || envelope.Code == nil || *envelope.Code != 0 || len(envelope.Data) == 0 {
		return nil, stationError("invalid preparation response")
	}
	var data guestPreparationWire
	if strictStationJSON(envelope.Data, &data) != nil || data.OperatorID != op || data.CloudDramaID != drama || data.EpisodeID != episode || !stationIdentity(data.IntentID) || data.EpisodeNumber <= 0 || data.State != "preparing" || data.SelectedCodec != codec || data.PreparationAuthorized == nil || !*data.PreparationAuthorized || data.PlaybackEnabled == nil || *data.PlaybackEnabled {
		return nil, stationError("unsafe preparation response")
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	return &GuestPreparationResult{OperatorID: data.OperatorID, IntentID: data.IntentID, CloudDramaID: data.CloudDramaID, EpisodeID: data.EpisodeID, EpisodeNumber: data.EpisodeNumber, State: data.State, SelectedCodec: data.SelectedCodec, PreparationAuthorized: true, PlaybackEnabled: false}, nil
}
