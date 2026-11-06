package vcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// OriginSelector identifies the initiated operation, not client-owned authority.
// The server alone resolves media, keys, policy, publication and entitlement.
type OriginSelector struct {
	OperatorID   string `json:"operatorId"`
	CloudDramaID string `json:"cloudDramaId"`
	EpisodeID    string `json:"episodeId"`
	ActionID     string `json:"actionId"`
	DeviceID     string `json:"deviceId"`
}

// OriginSessionIntent is response-only authority metadata. It is never sent in
// challenge or birth requests. ContentKeyID is an opaque identifier, not a CK.
type OriginSessionIntent struct {
	Route                  string `json:"route"`
	ActionID               string `json:"actionId"`
	SessionID              string `json:"sessionId"`
	OperatorID             string `json:"operatorId"`
	CloudEpisodeID         string `json:"cloudEpisodeId"`
	MediaID                string `json:"mediaId"`
	AssetVersion           string `json:"assetVersion"`
	RenditionID            string `json:"renditionId"`
	Profile                string `json:"profile"`
	Codec                  string `json:"codec"`
	DeviceID               string `json:"deviceId"`
	SourceVersion          string `json:"sourceVersion"`
	PolicyVersion          string `json:"policyVersion"`
	ContentKeyID           string `json:"contentKeyId"`
	KeyVersion             string `json:"keyVersion"`
	EntitlementRef         string `json:"entitlementRef"`
	EntitlementVersion     string `json:"entitlementVersion"`
	RevocationVersion      string `json:"revocationVersion"`
	EntitlementDigest      string `json:"entitlementDigest"`
	PublicationDigest      string `json:"publicationDigest"`
	TransportBindingDigest string `json:"transportBindingDigest"`
	StartsAt               string `json:"startsAt"`
	ExpiresAt              string `json:"expiresAt"`
}

type OriginSessionChallenge struct {
	Protocol                string              `json:"protocol"`
	AuthorityDomainID       string              `json:"authorityDomainId"`
	Environment             string              `json:"environment"`
	CenterID                string              `json:"centerId"`
	RegionEpoch             string              `json:"regionEpoch"`
	ChallengeID             string              `json:"challengeId"`
	RequestNonce            string              `json:"requestNonce"`
	Issuer                  string              `json:"issuer"`
	LoginSessionID          string              `json:"loginSessionId"`
	AccountID               string              `json:"accountId"`
	PrincipalExpiresAt      string              `json:"principalExpiresAt"`
	DeviceID                string              `json:"deviceId"`
	RegistrationVersion     string              `json:"registrationVersion"`
	DeviceRevocationVersion string              `json:"deviceRevocationVersion"`
	DeviceKeyHash           string              `json:"deviceKeyHash"`
	DeviceEncryptionKeyHash string              `json:"deviceEncryptionKeyHash"`
	Intent                  OriginSessionIntent `json:"intent"`
	IssuedAt                string              `json:"issuedAt"`
	ExpiresAt               string              `json:"expiresAt"`
}

type OriginChallengeResponse struct {
	Challenge  OriginSessionChallenge `json:"challenge"`
	Enc        string                 `json:"enc"`
	Ciphertext string                 `json:"ciphertext"`
}

// Secret is the origin possession proof secret, never a media content key.
// Proofs and credentials must remain transient caller-owned memory, never logs,
// settings, URLs or UI/player state.
type OriginSessionProof struct {
	ChallengeID string `json:"challengeId"`
	Secret      string `json:"secret"`
	Signature   string `json:"signature"`
}

// OriginDeviceProofProvider is implemented by NativeOriginProof using the
// source-pinned reviewed VCP SDK and native protected custody. Implementations
// MUST use that reviewed helper with independently authenticated expected authority,
// principal/device metadata and initiated-operation nonce, not copy an expected
// intent from the response. They own private keys and must honor cancellation.
// Structural parsing here is NOT signature/HPKE verification or authorization.
type OriginDeviceProofProvider interface {
	CreateOriginSessionProof(context.Context, OriginSelector, OriginChallengeResponse) (OriginSessionProof, error)
}

var ErrOriginDeviceProofUnavailable = errors.New("origin device proof provider unavailable")

// OriginSession contains only opaque non-secret facts, not a playback URL/key.
// It is not a playback capability or evidence that resource/key routes exist.
type OriginSession struct {
	SessionID    string              `json:"sessionId"`
	Window       OriginSessionWindow `json:"window"`
	AssetVersion string              `json:"assetVersion"`
	Profile      string              `json:"profile"`
	Route        string              `json:"route"`
}

type OriginSessionWindow struct {
	StartsAt  time.Time `json:"startsAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// BeginOrigin sends selector+nonce only to the already trusted Station origin.
func (a *StationAdapter) BeginOrigin(ctx context.Context, token string, selector OriginSelector, nonce string) (*OriginChallengeResponse, error) {
	if err := a.originInput(ctx, token, selector); err != nil {
		return nil, err
	}
	if !originBase64(nonce, 32) {
		return nil, stationError("invalid origin nonce")
	}
	payload, _ := json.Marshal(struct {
		Selector OriginSelector `json:"selector"`
		Nonce    string         `json:"nonce"`
	}{selector, nonce})
	var response OriginChallengeResponse
	if err := a.originRequest(ctx, "/v1/origin/challenge", token, selector.OperatorID, payload, false, &response); err != nil {
		return nil, err
	}
	if !validOriginChallenge(response, selector, nonce, time.Now().UTC()) {
		return nil, stationError("invalid origin challenge")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &response, nil
}

// CreateOriginSession obtains a device proof and sends selector+challengeId+proof
// only. Nothing is persisted, retried, resolved to a URL or passed to a player.
func (a *StationAdapter) CreateOriginSession(ctx context.Context, token string, selector OriginSelector, challenge OriginChallengeResponse, provider OriginDeviceProofProvider) (*OriginSession, error) {
	if err := a.originInput(ctx, token, selector); err != nil {
		return nil, err
	}
	if provider == nil || originNilProvider(provider) {
		return nil, ErrOriginDeviceProofUnavailable
	}
	if !validOriginChallenge(challenge, selector, challenge.Challenge.RequestNonce, time.Now().UTC()) {
		return nil, stationError("invalid origin challenge")
	}
	// One deadline covers device proof creation, HTTP and body decoding.
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	proof, err := provider.CreateOriginSessionProof(ctx, selector, challenge)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, stationError("origin device proof rejected")
	}
	defer func() { proof = OriginSessionProof{} }()
	if proof.ChallengeID != challenge.Challenge.ChallengeID || !originBase64(proof.Secret, 32) || !originBase64(proof.Signature, 64) || !validOriginChallenge(challenge, selector, challenge.Challenge.RequestNonce, time.Now().UTC()) {
		return nil, stationError("invalid origin proof")
	}
	payload, _ := json.Marshal(struct {
		ChallengeID string             `json:"challengeId"`
		Proof       OriginSessionProof `json:"proof"`
		Selector    OriginSelector     `json:"selector"`
	}{proof.ChallengeID, proof, selector})
	defer clear(payload)
	var session OriginSession
	if err := a.originRequest(ctx, "/v1/origin/session", token, selector.OperatorID, payload, true, &session); err != nil {
		return nil, err
	}
	intent := challenge.Challenge.Intent
	start, _ := originTime(intent.StartsAt)
	end, _ := originTime(intent.ExpiresAt)
	challengeEnd, _ := originTime(challenge.Challenge.ExpiresAt)
	principalEnd, _ := time.Parse(time.RFC3339Nano, challenge.Challenge.PrincipalExpiresAt)
	now := time.Now().UTC()
	// Birth allocates a fresh opaque ID; intent.SessionID is only the pre-birth
	// intent binding, not the resulting session identity. The authenticated POST
	// and the validated asset/profile/window bind this result to that operation.
	if !originRef.MatchString(session.SessionID) || session.AssetVersion != intent.AssetVersion || session.Profile != intent.Profile || session.Route != "origin" || !session.Window.StartsAt.Before(session.Window.ExpiresAt) || now.Before(session.Window.StartsAt) || !now.Before(session.Window.ExpiresAt) || session.Window.StartsAt.Before(start) || session.Window.ExpiresAt.After(end) || session.Window.ExpiresAt.After(challengeEnd) || session.Window.ExpiresAt.After(principalEnd) {
		return nil, stationError("invalid origin session")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &session, nil
}

func originNilProvider(provider OriginDeviceProofProvider) bool {
	v := reflect.ValueOf(provider)
	switch v.Kind() {
	case reflect.Pointer, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan, reflect.Interface:
		return v.IsNil()
	}
	return false
}

func (a *StationAdapter) originInput(ctx context.Context, token string, selector OriginSelector) error {
	if ctx == nil || a == nil {
		return stationError("origin context unavailable")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Origin credentials never use even Station's explicit HTTP test escape hatch.
	if !strings.HasPrefix(a.baseURL, "https://") {
		return stationError("origin HTTPS required")
	}
	if normalized, err := normalizeStationField(token, 4096); err != nil || normalized != token {
		return stationError("invalid origin credential")
	}
	for _, value := range []string{selector.OperatorID, selector.CloudDramaID, selector.EpisodeID, selector.ActionID, selector.DeviceID} {
		if !originRef.MatchString(value) {
			return stationError("invalid origin selector")
		}
	}
	return nil
}

// The bounded parser reuses Station's recursive canonical-name/duplicate checks.
// Required DTO members are then enforced by semantic validation, including the
// legitimate contentKeyId identifier. No generic map can become authority.
func (a *StationAdapter) originRequest(ctx context.Context, path, token, operator string, payload []byte, envelope bool, target any) error {
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		return stationError("invalid origin request")
	}
	// Do not allow the transport to replay a credential/proof-bearing POST.
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-VCP-Operator-ID", operator)
	// Defense in depth: no redirect even if a package-local caller changed client.
	client := a.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return stationError("origin transport unavailable")
	}
	defer response.Body.Close()
	media, _, mediaErr := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if response.StatusCode != http.StatusOK || len(response.Header.Values("Content-Type")) != 1 || mediaErr != nil || media != "application/json" || len(response.Header.Values("Cache-Control")) != 1 || response.Header.Get("Cache-Control") != "no-store" || len(response.Header.Values("Content-Range")) != 0 {
		return stationError("origin service rejected request")
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 16*1024+1))
	defer clear(raw)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || len(raw) > 16*1024 || !originJSONUnicodeValid(raw) {
		return stationError("invalid origin response")
	}
	if envelope {
		var result struct {
			Code    *int            `json:"code"`
			Data    json.RawMessage `json:"data"`
			Message *string         `json:"message"`
		}
		// No optional fields: canonical/unknown/duplicate checks plus non-nil
		// required values enforce the exact code/data/message envelope.
		if strictStationJSON(raw, &result) != nil || result.Code == nil || *result.Code != 0 || result.Message == nil || len(result.Data) == 0 || bytes.Equal(bytes.TrimSpace(result.Data), []byte("null")) {
			return stationError("invalid origin envelope")
		}
		if strictStationJSON(result.Data, target) != nil {
			return stationError("invalid origin response")
		}
	} else if strictStationJSON(raw, target) != nil {
		return stationError("invalid origin response")
	}
	return ctx.Err()
}

// originJSONUnicodeValid rejects invalid UTF-8 and unpaired UTF-16 escapes
// before encoding/json can repair them. The escape scan follows VCP
// backend/pkg/edgemedia/session_proof.go:sessionJSONUnicodeValid, pinned at
// 00f06079ed3f618fbdbb803ec7fec6529f57c2d5. It skips escaped backslashes so
// literal text such as "\\ud800" is not mistaken for a surrogate escape.
// JSON grammar/canonical field validation remains strictStationJSON's job.
func originJSONUnicodeValid(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++ // Skip an escaped backslash/quote, not just Unicode escapes.
		if i >= len(raw) || raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw) {
			return false
		}
		v, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		if v >= 0xdc00 && v <= 0xdfff {
			return false
		}
		if v >= 0xd800 && v <= 0xdbff {
			if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return true
}

var originRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]{0,127}$`)
var originDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

const originTimeLayout = "2006-01-02T15:04:05.000Z"

func originBase64(value string, size int) bool {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	defer clear(raw)
	return err == nil && len(raw) == size && base64.RawURLEncoding.EncodeToString(raw) == value
}
func originCounter(value string, max uint64, zero bool) bool {
	if len(value) == 0 || len(value) > 19 || (len(value) > 1 && value[0] == '0') || (!zero && value == "0") {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	n, err := strconv.ParseUint(value, 10, 64)
	return err == nil && n <= max
}
func originTime(value string) (time.Time, bool) {
	t, err := time.Parse(originTimeLayout, value)
	return t, err == nil && t.Format(originTimeLayout) == value
}
func validOriginChallenge(response OriginChallengeResponse, selector OriginSelector, nonce string, now time.Time) bool {
	c, i := response.Challenge, response.Challenge.Intent
	if c.Protocol != "vcp-origin-session-proof-v1" || (c.Environment != "production" && c.Environment != "test" && c.Environment != "development" && c.Environment != "preview") || c.RequestNonce != nonce || !originBase64(c.RequestNonce, 32) || !originBase64(response.Enc, 32) || !originBase64(response.Ciphertext, 48) || c.DeviceID != selector.DeviceID || i.DeviceID != selector.DeviceID || i.ActionID != selector.ActionID || i.OperatorID != selector.OperatorID || i.CloudEpisodeID != selector.EpisodeID || i.Route != "origin" || i.RenditionID != i.AssetVersion+"/"+i.Profile {
		return false
	}
	for _, value := range []string{c.AuthorityDomainID, c.CenterID, c.ChallengeID, c.LoginSessionID, c.AccountID, c.DeviceID, i.ActionID, i.SessionID, i.OperatorID, i.CloudEpisodeID, i.MediaID, i.AssetVersion, i.Profile, i.Codec, i.DeviceID, i.SourceVersion, i.PolicyVersion, i.ContentKeyID, i.EntitlementRef} {
		if !originRef.MatchString(value) {
			return false
		}
	}
	issuer, err := normalizeStationField(c.Issuer, 2048)
	if err != nil || issuer != c.Issuer {
		return false
	}
	for _, value := range []string{c.RegionEpoch, c.RegistrationVersion} {
		if !originCounter(value, 9223372036854775807, false) {
			return false
		}
	}
	for _, value := range []string{c.DeviceRevocationVersion, i.EntitlementVersion, i.RevocationVersion} {
		if !originCounter(value, 9223372036854775807, true) {
			return false
		}
	}
	if !originCounter(i.KeyVersion, 9007199254740991, false) {
		return false
	}
	for _, value := range []string{c.DeviceKeyHash, c.DeviceEncryptionKeyHash, i.EntitlementDigest, i.PublicationDigest, i.TransportBindingDigest} {
		if !originDigest.MatchString(value) {
			return false
		}
	}
	start, okStart := originTime(i.StartsAt)
	end, okEnd := originTime(i.ExpiresAt)
	issued, okIssued := originTime(c.IssuedAt)
	expires, okExpires := originTime(c.ExpiresAt)
	principal, err := time.Parse(time.RFC3339Nano, c.PrincipalExpiresAt)
	return okStart && okEnd && okIssued && okExpires && err == nil && principal.UTC().Format(time.RFC3339Nano) == c.PrincipalExpiresAt && start.Before(end) && end.Sub(start) <= 15*time.Minute && issued.Before(expires) && expires.Sub(issued) <= 120*time.Second && !expires.After(end) && !expires.After(principal) && issued.Before(principal) && !now.Before(issued) && now.Before(expires) && !now.Before(start) && now.Before(end)
}
