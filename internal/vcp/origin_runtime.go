package vcp

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"vcp/pkg/edgemedia"
)

var ErrOriginPlaybackUnavailable = errors.New("origin playback unavailable")
var ErrOriginPlaybackCurrent = errors.New("origin playback is not current")
var errOriginPreparationPending = errors.New("origin preparation pending")
var ErrOriginPreparationPending = errOriginPreparationPending

func OriginPreparationPending(err error) bool { return errors.Is(err, errOriginPreparationPending) }

const OriginPlayerDocument = "https://origin.flashvcp.org/origin-player.html"
const OriginMediaOrigin = "https://origin.flashvcp.org"

const originMediaTimeout = 30 * time.Second

func originMediaRequestTimeout(configured time.Duration) time.Duration {
	if configured <= 0 || configured > originMediaTimeout {
		return originMediaTimeout
	}
	return configured
}

const OriginStationOrigin = "https://open.flashvcp.org"

// Raw documents are text, not nested objects. This mirrors the runtime wire DTO.
type OriginRuntimeDescriptor struct {
	SessionID               string              `json:"sessionId"`
	AssetVersion            string              `json:"assetVersion"`
	Profile                 string              `json:"profile"`
	Route                   string              `json:"route"`
	Window                  OriginSessionWindow `json:"window"`
	Intent                  OriginSessionIntent `json:"intent"`
	IntentFingerprint       string              `json:"intentFingerprint"`
	ConsumerID              string              `json:"consumerId"`
	ConsumerGeneration      string              `json:"consumerGeneration"`
	AuthorityDomainID       string              `json:"authorityDomainId"`
	Environment             string              `json:"environment"`
	CenterID                string              `json:"centerId"`
	RegionEpoch             string              `json:"regionEpoch"`
	DeviceID                string              `json:"deviceId"`
	DeviceKeyHash           string              `json:"deviceKeyHash"`
	DeviceEncryptionKeyHash string              `json:"deviceEncryptionKeyHash"`
	RegistrationVersion     string              `json:"registrationVersion"`
	DeviceRevocationVersion string              `json:"deviceRevocationVersion"`
	KeyIssuerID             string              `json:"keyIssuerId"`
	KeySigningID            string              `json:"keySigningId"`
	SourceIssuerID          string              `json:"sourceIssuerId"`
	SourceSigningKeyID      string              `json:"sourceSigningKeyId"`
	MapRaw                  string              `json:"mapRaw"`
	MapDigest               string              `json:"mapDigest"`
	PublicationRaw          string              `json:"publicationRaw"`
	PublicationSignature    string              `json:"publicationSignature"`
	PublicationDigest       string              `json:"publicationDigest"`
	BindingRaw              string              `json:"bindingRaw"`
	BindingSignature        string              `json:"bindingSignature"`
	BindingDigest           string              `json:"bindingDigest"`
	PlaylistDigest          string              `json:"playlistDigest"`
}

// Native deployment configuration only. Never populated from a descriptor.
type OriginPlaybackTrust struct {
	StationOrigin, MediaOrigin string
	Realm                      OriginDeviceRealm
	Source, Key                OriginKeyIssuer
}

type originTrustIssuerWire struct {
	IssuerID     string `json:"issuerId"`
	SigningKeyID string `json:"signingKeyId"`
	PublicKey    string `json:"publicKey"`
}

// LoadOriginPlaybackTrust reads public deployment pins, never secrets or URL overrides.
func LoadOriginPlaybackTrust(path string) (OriginPlaybackTrust, error) {
	var bad OriginPlaybackTrust
	if path == "" {
		return bad, ErrOriginPlaybackUnavailable
	}
	f, err := os.Open(path)
	if err != nil {
		return bad, ErrOriginPlaybackUnavailable
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 16*1024+1))
	if err != nil || len(raw) > 16*1024 || !originJSONUnicodeValid(raw) {
		return bad, ErrOriginPlaybackUnavailable
	}
	var wire struct {
		StationOrigin string `json:"stationOrigin"`
		MediaOrigin   string `json:"mediaOrigin"`
		Realm         struct {
			AuthorityDomainID string `json:"authorityDomainId"`
			Environment       string `json:"environment"`
			CenterID          string `json:"centerId"`
			RegionEpoch       string `json:"regionEpoch"`
			Issuer            string `json:"issuer"`
		} `json:"realm"`
		SourceIssuer originTrustIssuerWire `json:"sourceIssuer"`
		KeyIssuer    originTrustIssuerWire `json:"keyIssuer"`
	}
	if strictStationJSON(raw, &wire) != nil || wire.StationOrigin != OriginStationOrigin || wire.MediaOrigin != OriginMediaOrigin {
		return bad, ErrOriginPlaybackUnavailable
	}
	decode := func(w originTrustIssuerWire) (OriginKeyIssuer, error) {
		key, e := base64.RawURLEncoding.Strict().DecodeString(w.PublicKey)
		if e != nil || base64.RawURLEncoding.EncodeToString(key) != w.PublicKey || !originRef.MatchString(w.IssuerID) || !originRef.MatchString(w.SigningKeyID) || edgemedia.ValidateOriginSessionSigningKey(key) != nil {
			return OriginKeyIssuer{}, ErrOriginPlaybackUnavailable
		}
		return OriginKeyIssuer{w.IssuerID, w.SigningKeyID, ed25519.PublicKey(key)}, nil
	}
	source, err := decode(wire.SourceIssuer)
	if err != nil {
		return bad, err
	}
	key, err := decode(wire.KeyIssuer)
	if err != nil {
		return bad, err
	}
	realm := OriginDeviceRealm{Origin: wire.StationOrigin, AuthorityDomainID: wire.Realm.AuthorityDomainID, Environment: wire.Realm.Environment, CenterID: wire.Realm.CenterID, RegionEpoch: wire.Realm.RegionEpoch, Issuer: wire.Realm.Issuer}
	if !validOriginDeviceRealm(realm) {
		return bad, ErrOriginPlaybackUnavailable
	}
	return OriginPlaybackTrust{wire.StationOrigin, wire.MediaOrigin, realm, source, key}, nil
}

type OriginPlaybackBytes struct {
	Bytes               []byte
	ContentType, SHA256 string
}

// NativeOriginPlayback owns immutable verified scope and the transient bearer.
// No renderer-supplied expected authority or URL enters this object.
type NativeOriginPlayback struct {
	adapter        *StationAdapter
	mediaClient    http.Client
	mediaOrigin    string
	descriptor     OriginRuntimeDescriptor
	mapping        edgemedia.SegmentTransportMap
	expected       OriginProofExpectation
	opener         *NativeOriginKeyOpener
	device         *NativeOriginDevice
	lifetime       context.Context
	cancel         context.CancelFunc
	mu             sync.Mutex
	token          string
	releaseStarted bool
	releaseDone    chan struct{}
	releaseErr     error
}

func originNonce() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", ErrOriginPlaybackUnavailable
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func (a *StationAdapter) runtimeRequest(ctx context.Context, method, path, token string, payload []byte, target any) error {
	if a == nil || ctx == nil || !strings.HasPrefix(a.baseURL, "https://") || !strings.HasPrefix(path, "/v1/origin/") {
		return ErrOriginPlaybackUnavailable
	}
	normalized, err := normalizeStationField(token, 4096)
	if err != nil || normalized != token {
		return ErrOriginPlaybackUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, a.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		return ErrOriginPlaybackUnavailable
	}
	req.GetBody = nil
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Cache-Control", "no-store")
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := a.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrOriginPlaybackUnavailable
	}
	defer resp.Body.Close()
	if method == http.MethodPost && path == "/v1/origin/intent" && resp.StatusCode == http.StatusServiceUnavailable {
		var failure struct {
			Code    *int            `json:"code"`
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		}
		media, _, mimeErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 16*1024+1))
		if readErr == nil && len(raw) <= 16*1024 && originJSONUnicodeValid(raw) && strictStationJSON(raw, &failure) == nil && failure.Code != nil && *failure.Code == 503002 && bytes.Equal(bytes.TrimSpace(failure.Data), []byte("null")) && (failure.Message == "ORIGIN_PREPARING" || failure.Message == "ORIGIN_NOT_READY") && mimeErr == nil && media == "application/json" && len(resp.Header.Values("Content-Type")) == 1 && len(resp.Header.Values("Cache-Control")) == 1 && resp.Header.Get("Cache-Control") == "no-store" && len(resp.Header.Values("Content-Range")) == 0 && resp.Header.Get("Content-Encoding") == "" {
			return errOriginPreparationPending
		}
		return ErrOriginPlaybackUnavailable
	}
	want := http.StatusOK
	if target == nil {
		want = http.StatusNoContent
	}
	if resp.StatusCode != want || len(resp.Header.Values("Cache-Control")) != 1 || resp.Header.Get("Cache-Control") != "no-store" || len(resp.Header.Values("Content-Range")) != 0 || resp.Header.Get("Content-Encoding") != "" {
		return ErrOriginPlaybackUnavailable
	}
	if target == nil {
		raw, e := io.ReadAll(io.LimitReader(resp.Body, 1))
		if e != nil || len(raw) != 0 {
			return ErrOriginPlaybackUnavailable
		}
		return ctx.Err()
	}
	typ, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || typ != "application/json" || len(resp.Header.Values("Content-Type")) != 1 {
		return ErrOriginPlaybackUnavailable
	}
	// A formal map is <=4 MiB; its escaped JSON text plus source documents is bounded.
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024+1))
	defer clear(raw)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || len(raw) > 8*1024*1024 || !originJSONUnicodeValid(raw) {
		return ErrOriginPlaybackUnavailable
	}
	var env struct {
		Code    *int            `json:"code"`
		Message *string         `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if strictStationJSON(raw, &env) != nil || env.Code == nil || *env.Code != 0 || env.Message == nil || len(env.Data) == 0 || bytes.Equal(bytes.TrimSpace(env.Data), []byte("null")) || strictStationJSON(env.Data, target) != nil {
		return ErrOriginPlaybackUnavailable
	}
	return ctx.Err()
}

func verifyRuntimeDescriptor(d OriginRuntimeDescriptor, expected OriginProofExpectation, trust OriginPlaybackTrust, prebirth bool, now time.Time) (edgemedia.SegmentTransportMap, error) {
	bad := edgemedia.SegmentTransportMap{}
	i, r := d.Intent, expected.Receipt
	intentRaw, _ := json.Marshal(i)
	if _, err := edgemedia.DecodeOriginSessionIntent(intentRaw); err != nil {
		return bad, ErrOriginPlaybackUnavailable
	}
	start, _ := originTime(i.StartsAt)
	end, _ := originTime(i.ExpiresAt)
	fingerprintRaw, _ := json.Marshal([]any{expected.Realm.Issuer, expected.Principal.AccountID, expected.Principal.LoginSessionID, expected.Principal.ExpiresAt.UTC().Format(time.RFC3339Nano), i})
	if !originRef.MatchString(d.SessionID) || d.Route != "origin" || d.AssetVersion != i.AssetVersion || d.Profile != i.Profile || i.ActionID != expected.Selector.ActionID || i.OperatorID != expected.Selector.OperatorID || i.CloudEpisodeID != expected.Selector.EpisodeID || i.DeviceID != expected.Selector.DeviceID || d.IntentFingerprint != deviceHash(fingerprintRaw) || !originRef.MatchString(d.ConsumerID) || !originCounter(d.ConsumerGeneration, 9007199254740991, false) || d.PublicationDigest != i.PublicationDigest || d.BindingDigest != i.TransportBindingDigest {
		return bad, ErrOriginPlaybackUnavailable
	}
	if prebirth && (d.SessionID != i.SessionID || !d.Window.StartsAt.Equal(start) || !d.Window.ExpiresAt.Equal(end)) {
		return bad, ErrOriginPlaybackUnavailable
	}
	if !prebirth && (d.SessionID == i.SessionID || expected.Intent != i) {
		return bad, ErrOriginPlaybackUnavailable
	}
	if !d.Window.StartsAt.Before(d.Window.ExpiresAt) || now.Before(d.Window.StartsAt) || !now.Before(d.Window.ExpiresAt) || d.Window.StartsAt.Before(start) || d.Window.ExpiresAt.After(end) || d.Window.ExpiresAt.After(expected.Principal.ExpiresAt) {
		return bad, ErrOriginPlaybackUnavailable
	}
	realm := trust.Realm
	if d.AuthorityDomainID != realm.AuthorityDomainID || d.Environment != realm.Environment || d.CenterID != realm.CenterID || d.RegionEpoch != realm.RegionEpoch || d.DeviceID != r.DeviceID || d.DeviceKeyHash != r.DeviceKeyHash || d.DeviceEncryptionKeyHash != r.DeviceEncryptionKeyHash || d.RegistrationVersion != r.RegistrationVersion || d.DeviceRevocationVersion != r.DeviceRevocationVersion || d.KeyIssuerID != trust.Key.IssuerID || d.KeySigningID != trust.Key.SigningKeyID || d.SourceIssuerID != trust.Source.IssuerID || d.SourceSigningKeyID != trust.Source.SigningKeyID {
		return bad, ErrOriginPlaybackUnavailable
	}
	mapRaw := []byte(d.MapRaw)
	mapping, err := edgemedia.DecodeSegmentTransportMap(mapRaw)
	if err != nil {
		return bad, ErrOriginPlaybackUnavailable
	}
	canonical, err := edgemedia.CanonicalSegmentTransportMap(mapRaw)
	if err != nil || deviceHash([]byte(canonical)) != d.MapDigest {
		return bad, ErrOriginPlaybackUnavailable
	}
	playlist, err := edgemedia.BuildOriginSourcePlaylist(mapRaw)
	if err != nil || deviceHash(playlist) != d.PlaylistDigest {
		return bad, ErrOriginPlaybackUnavailable
	}
	keyVersion, err := strconv.ParseInt(i.KeyVersion, 10, 64)
	if err != nil {
		return bad, ErrOriginPlaybackUnavailable
	}
	bt := edgemedia.OriginTransportBindingTrust{IssuerID: trust.Source.IssuerID, SigningKeyID: trust.Source.SigningKeyID, PublicKey: trust.Source.PublicKey, AuthorityDomainID: realm.AuthorityDomainID, Environment: realm.Environment, RegionEpoch: realm.RegionEpoch, CloudEpisodeID: i.CloudEpisodeID, MediaID: i.MediaID, AssetVersion: i.AssetVersion, RenditionID: i.RenditionID, Profile: i.Profile, Codec: i.Codec, SourceVersion: i.SourceVersion, PolicyVersion: i.PolicyVersion, ContentKeyID: i.ContentKeyID, KeyVersion: keyVersion, PublicationDigest: d.PublicationDigest}
	pub, err := edgemedia.DecodeOriginSourcePublication([]byte(d.PublicationRaw))
	if err != nil {
		return bad, ErrOriginPlaybackUnavailable
	}
	str := func(m map[string]any, k string) string { v, _ := m[k].(string); return v }
	// Source/range/cipher hashes are signed facts, not independent authority. Scope,
	// issuer and key above are independent; the canonical signature authenticates facts.
	pt := edgemedia.OriginSourcePublicationTrust{OriginTransportBindingTrust: bt, SourceSHA256: str(pub, "sourceSha256"), RangesSHA256: str(pub, "rangesSha256"), CiphertextSHA256: str(pub, "ciphertextSha256")}
	if edgemedia.VerifyOriginSourcePublication([]byte(d.PublicationRaw), d.PublicationSignature, mapRaw, playlist, pt, now) != nil || edgemedia.VerifyOriginTransportBinding([]byte(d.BindingRaw), d.BindingSignature, mapRaw, bt, now) != nil {
		return bad, ErrOriginPlaybackUnavailable
	}
	pc, err := edgemedia.CanonicalOriginSourcePublication([]byte(d.PublicationRaw), mapRaw, playlist)
	if err != nil || deviceHash([]byte(pc)) != d.PublicationDigest {
		return bad, ErrOriginPlaybackUnavailable
	}
	bc, err := edgemedia.CanonicalOriginTransportBinding([]byte(d.BindingRaw), mapRaw)
	if err != nil || deviceHash([]byte(bc)) != d.BindingDigest {
		return bad, ErrOriginPlaybackUnavailable
	}
	binding, err := edgemedia.DecodeOriginTransportBinding([]byte(d.BindingRaw))
	if err != nil {
		return bad, ErrOriginPlaybackUnavailable
	}
	for _, doc := range []map[string]any{pub, binding} {
		s, ok := originTime(str(doc, "issuedAt"))
		e, ok2 := originTime(str(doc, "expiresAt"))
		if !ok || !ok2 || d.Window.StartsAt.Before(s) || d.Window.ExpiresAt.After(e) {
			return bad, ErrOriginPlaybackUnavailable
		}
	}
	return mapping, nil
}

// AuthorizeOriginPlayback uses real authenticated intent, reviewed proof, birth
// and resolve requests. The caller already registered this actual native device.
func (a *StationAdapter) AuthorizeOriginPlayback(ctx context.Context, token string, selector OriginSelector, device *NativeOriginDevice, trust OriginPlaybackTrust, principal OriginDevicePrincipal, receipt DeviceReceipt, mediaOrigin string, mediaClient *http.Client) (*NativeOriginPlayback, error) {
	if a == nil || device == nil || mediaClient == nil || !validOriginDeviceRealm(trust.Realm) || trust.Realm.Origin != a.baseURL || mediaOrigin != trust.MediaOrigin || edgemedia.ValidateOriginSessionSigningKey(trust.Source.PublicKey) != nil || edgemedia.ValidateOriginSessionSigningKey(trust.Key.PublicKey) != nil {
		return nil, ErrOriginPlaybackUnavailable
	}
	u, err := stationOrigin(mediaOrigin)
	if err != nil || u.Scheme != "https" {
		return nil, ErrOriginPlaybackUnavailable
	}
	if err = a.originInput(ctx, token, selector); err != nil {
		return nil, err
	}
	savedRealm, saved, err := device.Receipt(ctx)
	if err != nil || savedRealm != trust.Realm || saved != receipt {
		return nil, ErrOriginPlaybackUnavailable
	}
	nonce, err := originNonce()
	if err != nil {
		return nil, err
	}
	expected := OriginProofExpectation{Realm: trust.Realm, Principal: principal, Receipt: receipt, Selector: selector, Nonce: nonce}
	body, _ := json.Marshal(struct {
		Selector OriginSelector `json:"selector"`
	}{selector})
	var pre OriginRuntimeDescriptor
	if err = a.runtimeRequest(ctx, http.MethodPost, "/v1/origin/intent", token, body, &pre); err != nil {
		return nil, err
	}
	if _, err = verifyRuntimeDescriptor(pre, expected, trust, true, time.Now().UTC()); err != nil {
		return nil, err
	}
	expected.Intent = pre.Intent
	provider, err := device.NewProofProvider(expected)
	if err != nil {
		return nil, err
	}
	challenge, err := a.BeginOrigin(ctx, token, selector, nonce)
	if err != nil {
		return nil, err
	}
	session, err := a.CreateOriginSession(ctx, token, selector, *challenge, provider)
	if err != nil {
		return nil, err
	}
	// Any failure after birth must release the actual born ID, not the prebirth ID.
	bornOK := false
	defer func() {
		if !bornOK {
			releaseCtx, cancel := context.WithTimeout(context.Background(), a.timeout)
			defer cancel()
			payload, _ := json.Marshal(map[string]string{"actionId": selector.ActionID})
			_ = a.runtimeRequest(releaseCtx, http.MethodPost, "/v1/origin/sessions/"+url.PathEscape(session.SessionID)+"/release", token, payload, nil)
		}
	}()
	var born OriginRuntimeDescriptor
	if err = a.runtimeRequest(ctx, http.MethodGet, "/v1/origin/sessions/"+url.PathEscape(session.SessionID), token, nil, &born); err != nil {
		return nil, fmt.Errorf("origin admission bornResolve: %w", err)
	}
	mapping, err := verifyRuntimeDescriptor(born, expected, trust, false, time.Now().UTC())
	if err != nil {
		return nil, fmt.Errorf("origin admission bornVerify: %w", err)
	}
	original := born
	original.SessionID = pre.SessionID
	original.Window = pre.Window
	if original != pre || born.SessionID != session.SessionID || !originWindowEqual(born.Window, session.Window) {
		return nil, fmt.Errorf("origin admission originalCompare immutableEqual=%t sessionIdEqual=%t windowStructEqual=%t startsInstantEqual=%t expiresInstantEqual=%t: %w", original == pre, born.SessionID == session.SessionID, originWindowEqual(born.Window, session.Window), born.Window.StartsAt.Equal(session.Window.StartsAt), born.Window.ExpiresAt.Equal(session.Window.ExpiresAt), ErrOriginPlaybackUnavailable)
	}
	opener, err := device.NewKeyOpener(trust.Key)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	life, cancel := context.WithDeadline(context.Background(), born.Window.ExpiresAt)
	client := *mediaClient
	client.Timeout = originMediaRequestTimeout(client.Timeout)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	p := &NativeOriginPlayback{adapter: a, mediaClient: client, mediaOrigin: mediaOrigin, descriptor: born, mapping: mapping, expected: expected, opener: opener, device: device, lifetime: life, cancel: cancel, token: token, releaseDone: make(chan struct{})}
	bornOK = true
	return p, nil
}

// Timestamps crossing TLS/JSON/DB boundaries bind instants, not Go locations.
func originWindowEqual(a, b OriginSessionWindow) bool {
	return a.StartsAt.Equal(b.StartsAt) && a.ExpiresAt.Equal(b.ExpiresAt)
}

func originDescriptorEqual(a, b OriginRuntimeDescriptor) bool {
	if !originWindowEqual(a.Window, b.Window) {
		return false
	}
	b.Window = a.Window
	return a == b // All non-window authority and raw signed documents remain exact.
}

func (p *NativeOriginPlayback) Descriptor() OriginRuntimeDescriptor {
	if p == nil {
		return OriginRuntimeDescriptor{}
	}
	return p.descriptor
}
func (p *NativeOriginPlayback) requestContext(ctx context.Context) (context.Context, context.CancelFunc, string, error) {
	if p == nil || ctx == nil {
		return nil, nil, "", ErrOriginPlaybackCurrent
	}
	return p.requestContextWithTimeout(ctx, p.adapter.timeout)
}

func (p *NativeOriginPlayback) requestContextWithTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc, string, error) {
	if p == nil || ctx == nil {
		return nil, nil, "", ErrOriginPlaybackCurrent
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.releaseStarted || p.lifetime.Err() != nil {
		return nil, nil, "", ErrOriginPlaybackCurrent
	}
	linked, cancel := context.WithTimeout(ctx, timeout)
	stop := context.AfterFunc(p.lifetime, cancel)
	return linked, func() { stop(); cancel() }, p.token, nil
}
func (p *NativeOriginPlayback) live(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.releaseStarted || p.lifetime.Err() != nil {
		return ErrOriginPlaybackCurrent
	}
	return nil
}
func (p *NativeOriginPlayback) CheckCurrent(ctx context.Context) error {
	linked, cancel, token, err := p.requestContext(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	var d OriginRuntimeDescriptor
	err = p.adapter.runtimeRequest(linked, http.MethodGet, "/v1/origin/sessions/"+url.PathEscape(p.descriptor.SessionID), token, nil, &d)
	if err == nil && !originDescriptorEqual(d, p.descriptor) {
		err = ErrOriginPlaybackCurrent
	}
	if err == nil {
		err = p.live(linked)
	}
	if err != nil {
		p.cancel()
	}
	return err
}
func (p *NativeOriginPlayback) LoadResource(ctx context.Context, kind, suffix string) (OriginPlaybackBytes, error) {
	if p == nil || !(kind == "playlist" && suffix == "playlist" || kind == "key" && suffix == "key/"+p.expected.Intent.ContentKeyID) {
		return OriginPlaybackBytes{}, ErrOriginPlaybackUnavailable
	}
	typ := "application/octet-stream"
	pinned := ""
	if kind == "playlist" {
		typ = "application/vnd.apple.mpegurl"
		pinned = p.descriptor.PlaylistDigest
	}
	return p.fetch(ctx, suffix, 256*1024, typ, pinned, -1)
}
func (p *NativeOriginPlayback) ReadBlock(ctx context.Context, kind string, index, blockIndex int) (OriginPlaybackBytes, error) {
	if p == nil || blockIndex < 0 || index < -1 || !(kind == "init" && index == -1 || kind == "segment" && index >= 0) {
		return OriginPlaybackBytes{}, ErrOriginPlaybackUnavailable
	}
	pos := index + 1
	if pos < 0 || pos >= len(p.mapping.Parents) {
		return OriginPlaybackBytes{}, ErrOriginPlaybackUnavailable
	}
	parent := p.mapping.Parents[pos]
	if parent.Kind != kind || parent.Index != int64(index) || blockIndex >= len(parent.Blocks) {
		return OriginPlaybackBytes{}, ErrOriginPlaybackUnavailable
	}
	block := parent.Blocks[blockIndex]
	return p.fetch(ctx, "blocks/"+kind+"/"+strconv.Itoa(index)+"/"+strconv.Itoa(blockIndex), 4*1024*1024, "application/octet-stream", block.CipherSHA256, block.Length)
}
func (p *NativeOriginPlayback) fetch(ctx context.Context, suffix string, max int, typ, pinned string, length int64) (OriginPlaybackBytes, error) {
	var bad OriginPlaybackBytes
	if err := p.CheckCurrent(ctx); err != nil {
		return bad, err
	}
	linked, cancel, token, err := p.requestContextWithTimeout(ctx, originMediaRequestTimeout(p.mediaClient.Timeout))
	if err != nil {
		return bad, err
	}
	defer cancel()
	d := p.descriptor
	path := "/v1/origin/playback/" + url.PathEscape(d.SessionID) + "/" + url.PathEscape(d.AssetVersion) + "/" + d.Profile + "/" + suffix
	req, err := http.NewRequestWithContext(linked, http.MethodGet, p.mediaOrigin+path, nil)
	if err != nil {
		return bad, ErrOriginPlaybackUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Cache-Control", "no-store")
	req.Header.Set("Accept", typ)
	resp, err := p.mediaClient.Do(req)
	if err != nil {
		if linked.Err() != nil {
			return bad, linked.Err()
		}
		return bad, ErrOriginPlaybackUnavailable
	}
	defer resp.Body.Close()
	media, _, mimeErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	validType := media == typ || typ == "application/vnd.apple.mpegurl" && media == "application/x-mpegURL"
	if resp.StatusCode != 200 || !validType || mimeErr != nil || len(resp.Header.Values("Content-Type")) != 1 || len(resp.Header.Values("Cache-Control")) != 1 || resp.Header.Get("Cache-Control") != "no-store" || len(resp.Header.Values("Content-Range")) != 0 || resp.Header.Get("Content-Encoding") != "" || len(resp.Header.Values("X-Content-SHA256")) != 1 || !originDigest.MatchString(resp.Header.Get("X-Content-SHA256")) {
		return bad, ErrOriginPlaybackUnavailable
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, int64(max)+1))
	good := false
	defer func() {
		if !good {
			clear(b)
		}
	}()
	if err != nil || len(b) == 0 || len(b) > max || length >= 0 && int64(len(b)) != length {
		return bad, ErrOriginPlaybackUnavailable
	}
	digest := deviceHash(b)
	if digest != resp.Header.Get("X-Content-SHA256") || pinned != "" && pinned != digest {
		return bad, ErrOriginPlaybackUnavailable
	}
	if err = p.CheckCurrent(linked); err != nil {
		return bad, err
	}
	if err = p.live(linked); err != nil {
		return bad, err
	}
	good = true
	return OriginPlaybackBytes{b, media, digest}, nil
}

// OpenKey accepts only envelope bytes/opaque key ID; expected authority always
// comes from native immutable state. Signed times may narrow, never widen scope.
func (p *NativeOriginPlayback) OpenKey(ctx context.Context, keyID string, raw []byte, deliver func([]byte) error) error {
	if p == nil || keyID != p.expected.Intent.ContentKeyID || len(raw) > 256*1024 || deliver == nil || !originJSONUnicodeValid(raw) {
		return ErrOriginPlaybackUnavailable
	}
	if err := p.CheckCurrent(ctx); err != nil {
		return err
	}
	var env struct {
		Wrap      string          `json:"wrap"`
		Signature string          `json:"signature"`
		Context   json.RawMessage `json:"context"`
	}
	if strictStationJSON(raw, &env) != nil || len(env.Wrap) > 4*((16*1024+2)/3) || !originBase64(env.Signature, 64) {
		return ErrOriginPlaybackUnavailable
	}
	wrap, err := base64.StdEncoding.Strict().DecodeString(env.Wrap)
	defer clear(wrap)
	if err != nil || base64.StdEncoding.EncodeToString(wrap) != env.Wrap || len(wrap) > 16*1024 {
		return ErrOriginPlaybackUnavailable
	}
	if _, err = edgemedia.CanonicalOriginKeyWrapContext(env.Context); err != nil {
		return ErrOriginPlaybackUnavailable
	}
	var fields map[string]any
	if strictStationJSON(env.Context, &fields) != nil {
		return ErrOriginPlaybackUnavailable
	}
	issued, _ := fields["issuedAt"].(string)
	expires, _ := fields["expiresAt"].(string)
	start, ok := originTime(issued)
	end, ok2 := originTime(expires)
	now := time.Now().UTC()
	if !ok || !ok2 || now.Before(start) || !now.Before(end) {
		return ErrOriginPlaybackUnavailable
	}
	e := OriginKeyExpectation{Proof: p.expected, Session: OriginSession{SessionID: p.descriptor.SessionID, AssetVersion: p.descriptor.AssetVersion, Profile: p.descriptor.Profile, Route: "origin", Window: p.descriptor.Window}, IntentFingerprint: p.descriptor.IntentFingerprint, ConsumerID: p.descriptor.ConsumerID, ConsumerGeneration: p.descriptor.ConsumerGeneration, IssuedAt: start, ExpiresAt: end}
	expectedRaw, err := keyContext(e, p.opener.issuer)
	if err != nil {
		return ErrOriginPlaybackUnavailable
	}
	canonicalExpected, err := edgemedia.CanonicalOriginKeyWrapContext(expectedRaw)
	canonicalActual, err2 := edgemedia.CanonicalOriginKeyWrapContext(env.Context)
	if err != nil || err2 != nil || canonicalExpected != canonicalActual {
		return ErrOriginPlaybackUnavailable
	}
	linked, cancel, _, err := p.requestContext(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	// No CK reaches JS until a final real currentness check after crypto.
	return p.opener.Open(linked, e, wrap, env.Signature, func(ck []byte) error {
		if err := p.CheckCurrent(linked); err != nil {
			return err
		}
		if err := p.live(linked); err != nil {
			return err
		}
		return deliver(ck)
	})
}

// Invalidate is immediate and local; it is NOT a server release receipt.
func (p *NativeOriginPlayback) Invalidate() {
	if p != nil {
		p.cancel()
	}
}
func (p *NativeOriginPlayback) Release(ctx context.Context) error {
	if p == nil {
		return nil
	}
	p.cancel()
	p.mu.Lock()
	if p.releaseStarted {
		done := p.releaseDone
		p.mu.Unlock()
		select {
		case <-done:
			p.mu.Lock()
			err := p.releaseErr
			p.mu.Unlock()
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	p.releaseStarted = true
	token := p.token
	p.token = ""
	p.mu.Unlock()
	p.device.Close()
	body, _ := json.Marshal(map[string]string{"actionId": p.expected.Selector.ActionID})
	err := p.adapter.runtimeRequest(ctx, http.MethodPost, "/v1/origin/sessions/"+url.PathEscape(p.descriptor.SessionID)+"/release", token, body, nil)
	p.mu.Lock()
	p.releaseErr = err
	close(p.releaseDone)
	p.mu.Unlock()
	return err
}
