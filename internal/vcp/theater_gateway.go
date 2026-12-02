package vcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const theaterGatewayTimeout = 18 * time.Second

type theaterGatewayMedia struct {
	urls      []string
	qualities map[string]string
	keyHex    string
	codec     string
	quality   string
	userAgent string
	expiresAt time.Time
}

func normalizeTheaterQuality(raw string) (string, bool) {
	q := strings.ToUpper(strings.TrimSpace(raw))
	switch q {
	case "360P", "480P", "540P", "720P", "1080P":
		return q, true
	default:
		return "", false
	}
}

func allowedTheaterGatewayURL(endpoint, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Hostname() == "" || u.Opaque != "" || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	base, err := stationOrigin(endpoint)
	if err == nil && strings.EqualFold(u.Host, base.Host) {
		return theaterGatewayRelayPath.MatchString(u.EscapedPath())
	}
	host := strings.ToLower(u.Hostname())
	for _, domain := range []string{"qznovelvod.com", "douyinvod.com", "volcvod.com", "volcvideo.com", "snssdk.com", "bytevcloud.com", "fqnovel.com", "toutiaovod.com", "pstatp.com", "byteimg.com", "byteeffectcdn.com", "zjcdn.com", "ibytedtos.com", "vegslb.com", "bdcgslb.com", "ksyungslb.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

var theaterGatewayRelayPath = regexp.MustCompile(`^/api/v1/station/stream/ep-[A-Za-z0-9_-]+\.mp4$`)
var theaterGatewayKeyPath = regexp.MustCompile(`^/api/v1/station/l1/keys/[A-Za-z0-9_-]{1,128}$`)

type theaterGatewayEpisode struct {
	ID     string `json:"episodeId"`
	Number int    `json:"episodeNumber"`
}

func (a *StationAdapter) theaterGatewayEpisode(ctx context.Context, operator, drama string, number int) (theaterGatewayEpisode, error) {
	var empty theaterGatewayEpisode
	var raw json.RawMessage
	path := "/api/v1/station/dramas/" + url.PathEscape(drama) + "/episodes"
	if err := a.request(ctx, http.MethodGet, path, url.Values{"operatorId": {operator}}, nil, operator, "", "", &raw); err != nil {
		return empty, err
	}
	var result struct {
		Operator string                  `json:"operatorId"`
		Drama    string                  `json:"cloudDramaId"`
		Bundled  bool                    `json:"isBundledFullSeries"`
		Episodes []theaterGatewayEpisode `json:"episodes"`
	}
	if json.Unmarshal(raw, &result) != nil || result.Operator != operator || result.Drama != drama || (result.Bundled && number != 1) {
		return empty, stationError("invalid theater episode scope")
	}
	var selected theaterGatewayEpisode
	seen := make(map[string]bool, len(result.Episodes))
	for _, episode := range result.Episodes {
		if !stationIdentity(episode.ID) || episode.Number <= 0 || seen[episode.ID] {
			return empty, stationError("invalid theater episode directory")
		}
		seen[episode.ID] = true
		if episode.Number == number {
			if selected.ID != "" {
				return empty, stationError("ambiguous theater episode")
			}
			selected = episode
		}
	}
	if selected.ID == "" {
		return empty, stationError("requested theater episode absent")
	}
	return selected, nil
}

func (a *StationAdapter) theaterGatewayGuest(ctx context.Context, operator string) (string, error) {
	body, _ := json.Marshal(map[string]string{"operatorId": operator})
	var credential GuestSessionCredential
	// Edge and Go Station use the same guest envelope with different success statuses.
	if err := a.guestRequest(ctx, http.MethodPost, "/api/v1/station/guest-sessions", nil, body, operator, "", http.StatusCreated, &credential, http.StatusOK); err != nil {
		return "", err
	}
	info, now := credential.Session, time.Now()
	if !validStationGuestToken(credential.Token) || !stationIdentity(info.SessionID) || !stationIdentity(info.AudienceID) ||
		info.SessionID == info.AudienceID || info.OperatorID != operator || !info.ExpiresAt.After(now) || info.ExpiresAt.After(now.Add(7*24*time.Hour+time.Second)) {
		return "", stationError("invalid theater guest session")
	}
	return credential.Token, nil
}

type theaterGatewayCrypto struct {
	Scheme string `json:"scheme"`
	KeyHex string `json:"keyHex"`
	KeyID  string `json:"keyId"`
	Path   string `json:"keyUrl"`
	Token  string `json:"keyToken"`
}

func validTheaterKey(value string) bool {
	_, err := hex.DecodeString(value)
	return len(value) == 32 && err == nil
}

func (a *StationAdapter) theaterGatewayKey(ctx context.Context, d *theaterGatewayCrypto) (string, error) {
	if d.Scheme != "cenc-aes-ctr" || !validTheaterKey(d.KeyID) || !theaterGatewayKeyPath.MatchString(d.Path) {
		return "", stationError("invalid theater key descriptor")
	}
	token, err := normalizeStationField(d.Token, 4096)
	if err != nil || token != d.Token {
		return "", stationError("invalid theater key token")
	}
	body, _ := json.Marshal(map[string]string{"keyId": strings.ToLower(d.KeyID)})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+d.Path, strings.NewReader(string(body)))
	if err != nil {
		return "", stationError("invalid theater key request")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return "", stationError("theater key service unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.EqualFold(strings.TrimSpace(resp.Header.Get("Cache-Control")), "no-store") {
		return "", stationError("theater key request rejected")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
	var result struct {
		ID  string `json:"keyId"`
		Key string `json:"key"`
	}
	if err != nil || len(data) > 4096 || strictStationJSON(data, &result) != nil || !strings.EqualFold(result.ID, d.KeyID) || !validTheaterKey(result.Key) {
		return "", stationError("invalid theater key response")
	}
	return strings.ToLower(result.Key), nil
}

func (a *StationAdapter) resolveTheaterGateway(ctx context.Context, operator, drama string, number int) (theaterGatewayMedia, error) {
	var empty theaterGatewayMedia
	if !stationIdentity(operator) || !stationIdentity(drama) || number < 1 {
		return empty, stationError("invalid theater playback selector")
	}
	ctx, cancel := context.WithTimeout(ctx, theaterGatewayTimeout)
	defer cancel()
	episode, err := a.theaterGatewayEpisode(ctx, operator, drama, number)
	if err != nil {
		return empty, fmt.Errorf("station episode directory: %w", err)
	}
	token, err := a.theaterGatewayGuest(ctx, operator)
	if err != nil {
		return empty, fmt.Errorf("station guest session: %w", err)
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return empty, stationError("theater request identity unavailable")
	}
	body, _ := json.Marshal(map[string]any{
		"episodeNumber": episode.Number,
		"clientDevice":  map[string]any{"platform": "windows_desktop", "supportsHevc": true, "preferredCodec": "h264", "supportsCenc": true},
	})
	path := "/api/v1/station/dramas/" + url.PathEscape(drama) + "/episodes/" + url.PathEscape(episode.ID) + "/play-intent"
	var raw json.RawMessage
	// A cold gateway intent may wait for a backend resolver. The episode and
	// guest requests retain their normal shorter timeouts.
	intent := *a
	intent.timeout = 12 * time.Second
	intent.client.Timeout = intent.timeout
	if err := intent.request(ctx, http.MethodPost, path, url.Values{"operatorId": {operator}}, body, operator, token, hex.EncodeToString(random[:]), &raw); err != nil {
		return empty, fmt.Errorf("station play intent: %w", err)
	}
	var result struct {
		Operator    string                `json:"operatorId"`
		Drama       string                `json:"cloudDramaId"`
		Episode     string                `json:"episodeId"`
		Number      int                   `json:"episodeNumber"`
		State       string                `json:"state"`
		Authorized  bool                  `json:"isAuthorized"`
		Stream      string                `json:"l1StreamUrl"`
		Play        string                `json:"playUrl"`
		Fallback    string                `json:"cdnFallbackUrl"`
		Candidates  []string              `json:"candidateUrls"`
		Codec       string                `json:"selectedCodec"`
		Quality     string                `json:"quality"`
		TTL         int64                 `json:"ttlSeconds"`
		RefreshAt   *time.Time            `json:"l1RefreshAt"`
		L1ExpiresAt *time.Time            `json:"l1ExpiresAt"`
		ExpiresAt   *time.Time            `json:"expiresAt"`
		Bundled     bool                  `json:"isBundledFullSeries"`
		Headers     map[string]string     `json:"l1Headers"`
		Qualities   map[string]string     `json:"l1Qualities"`
		Encryption  *theaterGatewayCrypto `json:"encryption"`
		Crypto      *theaterGatewayCrypto `json:"l1Crypto"`
	}
	if json.Unmarshal(raw, &result) != nil || result.Drama != drama || result.Episode != episode.ID || result.Number != number ||
		(result.Operator != "" && result.Operator != operator) || result.State != "ready" || !result.Authorized || (result.Bundled && number != 1) {
		return empty, stationError("theater play intent not authorized for the requested episode")
	}
	codec := strings.ToLower(result.Codec)
	switch codec {
	case "h264", "avc", "avc1":
		codec = "h264"
	case "hevc", "h265", "hvc1", "hev1":
		codec = "hevc"
	default:
		return empty, stationError("unsupported theater gateway codec")
	}
	now := time.Now()
	expires := now.Add(30 * time.Minute)
	bounded := false
	if result.TTL > 0 {
		ttl := result.TTL
		if ttl > 1800 {
			ttl = 1800
		}
		expires = now.Add(time.Duration(ttl) * time.Second)
		bounded = true
	}
	for _, deadline := range []*time.Time{result.RefreshAt, result.L1ExpiresAt, result.ExpiresAt} {
		if deadline != nil {
			bounded = true
			if deadline.Before(expires) {
				expires = *deadline
			}
		}
	}
	if !bounded || !expires.After(now) {
		return empty, stationError("theater gateway material is expired")
	}
	var urls []string
	seen := make(map[string]bool)
	for _, candidate := range append([]string{result.Stream, result.Play, result.Fallback}, result.Candidates...) {
		if allowedTheaterGatewayURL(a.baseURL, candidate) && !seen[candidate] {
			seen[candidate] = true
			urls = append(urls, candidate)
		}
		if len(urls) == 4 {
			break
		}
	}
	if len(urls) == 0 {
		return empty, stationError("no trusted theater media route")
	}
	keyHex := ""
	for _, crypto := range []*theaterGatewayCrypto{result.Encryption, result.Crypto} {
		if crypto == nil {
			continue
		}
		if crypto.Scheme != "cenc" && crypto.Scheme != "cenc-aes-ctr" {
			return empty, stationError("unsupported theater encryption")
		}
		var candidate string
		if crypto.KeyHex != "" {
			if !validTheaterKey(crypto.KeyHex) {
				return empty, stationError("invalid theater media key")
			}
			candidate = strings.ToLower(crypto.KeyHex)
		} else {
			candidate, err = a.theaterGatewayKey(ctx, crypto)
			if err != nil {
				return empty, err
			}
		}
		if keyHex != "" && keyHex != candidate {
			return empty, stationError("mismatched theater media key")
		}
		keyHex = candidate
	}
	if ctx.Err() != nil || !expires.After(time.Now()) {
		return empty, stationError("theater gateway material is no longer current")
	}
	quality, ok := normalizeTheaterQuality(result.Quality)
	if !ok {
		quality = "720P"
	}
	qualities := make(map[string]string, len(result.Qualities)+1)
	for rawQ, rawU := range result.Qualities {
		q, qOk := normalizeTheaterQuality(rawQ)
		if !qOk {
			continue
		}
		if allowedTheaterGatewayURL(a.baseURL, rawU) {
			qualities[q] = rawU
		}
	}
	if _, exists := qualities[quality]; !exists {
		qualities[quality] = urls[0]
	}
	var userAgent string
	for k, value := range result.Headers {
		if strings.EqualFold(k, "User-Agent") && len(value) <= 512 && !strings.ContainsAny(value, "\r\n\x00") {
			userAgent = value
		}
	}
	return theaterGatewayMedia{urls: urls, qualities: qualities, keyHex: keyHex, codec: codec, quality: quality, userAgent: userAgent, expiresAt: expires}, nil
}
