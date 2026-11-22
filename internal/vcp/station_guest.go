package vcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"time"
)

// Guest credentials are memory-only caller values, not registered accounts or media tickets.
type GuestSessionInfo struct {
	SessionID  string    `json:"sessionId"`
	AudienceID string    `json:"audienceId"`
	OperatorID string    `json:"operatorId"`
	ExpiresAt  time.Time `json:"expiresAt"`
}
type GuestSessionCredential struct {
	Token   string           `json:"token"`
	Session GuestSessionInfo `json:"session"`
}

func validStationGuestToken(token string) bool {
	if len(token) != 43 {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	return err == nil && len(raw) == 32 && base64.RawURLEncoding.EncodeToString(raw) == token
}
func validStationGuestInfo(info GuestSessionInfo, operator string) bool {
	now := time.Now().UTC()
	return stationIdentity(info.SessionID) && stationIdentity(info.AudienceID) && info.SessionID != info.AudienceID && info.OperatorID == operator && info.ExpiresAt.After(now) && !info.ExpiresAt.After(now.Add(15*time.Minute+time.Second))
}
func (a *StationAdapter) guestRequest(ctx context.Context, method, path string, query url.Values, payload []byte, operator, token string, want int, target any, otherStatuses ...int) error {
	if ctx == nil || a == nil {
		return stationError("guest context unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	address := a.baseURL + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(payload))
	if err != nil {
		return stationError("invalid guest request")
	}
	req.Header.Set("X-VCP-Operator-ID", operator)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := a.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return stationError("guest transport unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != want && !slices.Contains(otherStatuses, response.StatusCode) || response.Header.Get("Cache-Control") != "no-store" {
		return stationError("guest service rejected request")
	}
	if want == http.StatusNoContent {
		return ctx.Err()
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 16*1024+1))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || len(raw) > 16*1024 {
		return stationError("invalid guest response")
	}
	var envelope struct {
		Code    *int            `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := strictStationJSON(raw, &envelope); err != nil {
		return stationError("invalid guest response")
	}
	if envelope.Code == nil || *envelope.Code != 0 || len(envelope.Data) == 0 || bytes.Equal(bytes.TrimSpace(envelope.Data), []byte("null")) {
		return stationError("invalid guest response")
	}
	if err := strictStationJSON(envelope.Data, target); err != nil {
		return stationError("invalid guest response")
	}
	return ctx.Err()
}
func (a *StationAdapter) CreateGuestSession(ctx context.Context, operator string) (GuestSessionCredential, error) {
	var empty GuestSessionCredential
	op, err := normalizeStationIdentity(operator)
	if err != nil {
		return empty, err
	}
	body, _ := json.Marshal(struct {
		OperatorID string `json:"operatorId"`
	}{op})
	var data GuestSessionCredential
	if err := a.guestRequest(ctx, http.MethodPost, "/api/v1/station/guest-sessions", nil, body, op, "", http.StatusCreated, &data); err != nil {
		return empty, err
	}
	if !validStationGuestToken(data.Token) || !validStationGuestInfo(data.Session, op) {
		return empty, stationError("invalid guest session")
	}
	return data, nil
}
func (a *StationAdapter) ResolveGuestSession(ctx context.Context, operator, token string) (GuestSessionInfo, error) {
	var empty GuestSessionInfo
	op, err := normalizeStationIdentity(operator)
	if err != nil {
		return empty, err
	}
	if !validStationGuestToken(token) {
		return empty, stationError("invalid guest credential")
	}
	var data GuestSessionInfo
	if err := a.guestRequest(ctx, http.MethodGet, "/api/v1/station/guest-session", url.Values{"operatorId": {op}}, nil, op, token, http.StatusOK, &data); err != nil {
		return empty, err
	}
	if !validStationGuestInfo(data, op) {
		return empty, stationError("invalid guest session")
	}
	return data, nil
}
func (a *StationAdapter) RevokeGuestSession(ctx context.Context, operator, token string) error {
	op, err := normalizeStationIdentity(operator)
	if err != nil {
		return err
	}
	if !validStationGuestToken(token) {
		return stationError("invalid guest credential")
	}
	return a.guestRequest(ctx, http.MethodDelete, "/api/v1/station/guest-session", url.Values{"operatorId": {op}}, nil, op, token, http.StatusNoContent, nil)
}
