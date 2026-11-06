package vcp

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vcp/pkg/edgemedia"
	"vcp/pkg/edgemediacrypto"
)

type runtimeFixture struct {
	deviceFixture
	descriptor      OriginRuntimeDescriptor
	trust           OriginPlaybackTrust
	block, playlist []byte
}

func newRuntimeFixture(t *testing.T) runtimeFixture {
	t.Helper()
	f := newDeviceFixture(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	f.now = now
	f.device.now = time.Now
	f.expected.Principal.ExpiresAt = now.Add(2 * time.Minute)
	f.expected.Intent.StartsAt = now.Add(-time.Second).Format(originTimeLayout)
	f.expected.Intent.ExpiresAt = now.Add(time.Minute).Format(originTimeLayout)
	block := bytes.Repeat([]byte{11}, 16)
	m := edgemedia.SegmentTransportMap{Protocol: edgemedia.SegmentTransportMapProtocol, AuthorityDomainID: "authority-1", CloudEpisodeID: "episode-1", MediaID: "media-1", AssetVersion: "asset-1", RenditionID: "asset-1/full", Profile: "full", Codec: "h264", SourceVersion: "source-1", PolicyVersion: "policy-1", ContentKeyID: "key-1", KeyVersion: 1}
	for n := int64(-1); n < 1; n++ {
		kind := "segment"
		duration := int64(1000000)
		if n < 0 {
			kind = "init"
			duration = 0
		}
		m.Parents = append(m.Parents, edgemedia.SegmentTransportParent{Kind: kind, Index: n, DurationUs: duration, CipherBytes: 16, CipherSHA256: deviceHash(block), IV: strings.Repeat("0", 32), Blocks: []edgemedia.SegmentTransportBlock{{BlockIndex: 0, Length: 16, CipherSHA256: deviceHash(block)}}})
	}
	mapRaw := deviceTestJSON(t, m)
	canonical, err := edgemedia.CanonicalSegmentTransportMap(mapRaw)
	if err != nil {
		t.Fatal(err)
	}
	playlist, err := edgemedia.BuildOriginSourcePlaylist(mapRaw)
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(priv)
	b := map[string]any{"protocol": edgemedia.OriginTransportBindingProtocol, "domain": edgemedia.OriginTransportBindingDomain, "issuerId": "source-issuer", "signingKeyId": "source-signing", "authorityDomainId": "authority-1", "environment": "test", "regionEpoch": "1", "cloudEpisodeId": "episode-1", "mediaId": "media-1", "assetVersion": "asset-1", "renditionId": "asset-1/full", "profile": "full", "codec": "h264", "sourceVersion": "source-1", "policyVersion": "policy-1", "contentKeyId": "key-1", "keyVersion": 1, "mapDigest": deviceHash([]byte(canonical)), "publicationDigest": strings.Repeat("a", 64), "issuedAt": f.expected.Intent.StartsAt, "expiresAt": f.expected.Intent.ExpiresAt}
	p := map[string]any{}
	for k, v := range b {
		p[k] = v
	}
	delete(p, "mapDigest")
	delete(p, "publicationDigest")
	p["protocol"] = edgemedia.OriginSourcePublicationProtocol
	p["domain"] = edgemedia.OriginSourcePublicationDomain
	p["canonicalMapDigest"] = deviceHash([]byte(canonical))
	p["mediaPlaylistSha256"] = deviceHash(playlist)
	for _, k := range []string{"sourceSha256", "rangesSha256", "ciphertextSha256"} {
		p[k] = strings.Repeat("d", 64)
	}
	publication := deviceTestJSON(t, p)
	pc, err := edgemedia.CanonicalOriginSourcePublication(publication, mapRaw, playlist)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := edgemedia.SignOriginSourcePublication(publication, mapRaw, playlist, priv)
	if err != nil {
		t.Fatal(err)
	}
	b["publicationDigest"] = deviceHash([]byte(pc))
	binding := deviceTestJSON(t, b)
	bc, err := edgemedia.CanonicalOriginTransportBinding(binding, mapRaw)
	if err != nil {
		t.Fatal(err)
	}
	bs, err := edgemedia.SignOriginTransportBinding(binding, mapRaw, priv)
	if err != nil {
		t.Fatal(err)
	}
	f.expected.Intent.PublicationDigest = deviceHash([]byte(pc))
	f.expected.Intent.TransportBindingDigest = deviceHash([]byte(bc))
	fingerprintRaw, _ := json.Marshal([]any{f.expected.Realm.Issuer, f.expected.Principal.AccountID, f.expected.Principal.LoginSessionID, f.expected.Principal.ExpiresAt.UTC().Format(time.RFC3339Nano), f.expected.Intent})
	d := OriginRuntimeDescriptor{SessionID: f.expected.Intent.SessionID, AssetVersion: "asset-1", Profile: "full", Route: "origin", Window: OriginSessionWindow{StartsAt: now.Add(-time.Second), ExpiresAt: now.Add(time.Minute)}, Intent: f.expected.Intent, IntentFingerprint: deviceHash(fingerprintRaw), ConsumerID: "consumer-1", ConsumerGeneration: "1", AuthorityDomainID: "authority-1", Environment: "test", CenterID: "center-1", RegionEpoch: "1", DeviceID: "device-1", DeviceKeyHash: f.expected.Receipt.DeviceKeyHash, DeviceEncryptionKeyHash: f.expected.Receipt.DeviceEncryptionKeyHash, RegistrationVersion: "1", DeviceRevocationVersion: "0", KeyIssuerID: "key-issuer", KeySigningID: "key-signing", SourceIssuerID: "source-issuer", SourceSigningKeyID: "source-signing", MapRaw: string(mapRaw), MapDigest: deviceHash([]byte(canonical)), PublicationRaw: string(publication), PublicationSignature: ps, PublicationDigest: deviceHash([]byte(pc)), BindingRaw: string(binding), BindingSignature: bs, BindingDigest: deviceHash([]byte(bc)), PlaylistDigest: deviceHash(playlist)}
	trust := OriginPlaybackTrust{Realm: f.expected.Realm, Source: OriginKeyIssuer{IssuerID: "source-issuer", SigningKeyID: "source-signing", PublicKey: pub}, Key: OriginKeyIssuer{IssuerID: "key-issuer", SigningKeyID: "key-signing", PublicKey: pub}}
	return runtimeFixture{f, d, trust, block, playlist}
}

// Public deployment pins load only from native configuration with fixed service origins.
func TestNativeOriginTrustFile(t *testing.T) {
	f := newRuntimeFixture(t)
	issuer := func(k OriginKeyIssuer) map[string]string {
		return map[string]string{"issuerId": k.IssuerID, "signingKeyId": k.SigningKeyID, "publicKey": base64.RawURLEncoding.EncodeToString(k.PublicKey)}
	}
	wire := map[string]any{"stationOrigin": OriginStationOrigin, "mediaOrigin": OriginMediaOrigin, "realm": map[string]string{"authorityDomainId": "authority-1", "environment": "test", "centerId": "center-1", "regionEpoch": "1", "issuer": "issuer-1"}, "sourceIssuer": issuer(f.trust.Source), "keyIssuer": issuer(f.trust.Key)}
	path := filepath.Join(t.TempDir(), "public-trust.json")
	raw := deviceTestJSON(t, wire)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	trust, err := LoadOriginPlaybackTrust(path)
	if err != nil || trust.Realm.Issuer != "issuer-1" || trust.MediaOrigin != OriginMediaOrigin {
		t.Fatal("explicit public pins rejected", err)
	}
	for _, bad := range [][]byte{bytes.Replace(raw, []byte(OriginMediaOrigin), []byte("https://evil.invalid"), 1), append([]byte(`{"unknown":true,`), raw[1:]...), append([]byte(`{"stationOrigin":"https://open.flashvcp.org",`), raw[1:]...), []byte(strings.Repeat("x", 16*1024+1))} {
		if os.WriteFile(path, bad, 0600) != nil {
			t.Fatal("write")
		}
		if _, e := LoadOriginPlaybackTrust(path); e == nil {
			t.Fatal("untrusted configuration accepted")
		}
	}
}

func runtimeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "OK", "data": v})
}

// The real TLS client must bind source signatures before proof/birth and read only pinned resources.
func TestNativeOriginRuntimeTLSLifecycle(t *testing.T) {
	for _, mode := range []string{"utc", "birth-offset", "resolve-offset"} {
		t.Run(mode, func(t *testing.T) { testNativeOriginRuntimeTLSLifecycle(t, mode) })
	}
}

func testNativeOriginRuntimeTLSLifecycle(t *testing.T, mode string) {
	f := newRuntimeFixture(t)
	var reads, releases atomic.Int32
	born := f.descriptor
	born.SessionID = "born-session-1"
	born.Window.ExpiresAt = f.now.Add(25 * time.Second)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer runtime-token" || r.URL.RawQuery != "" || r.Header.Get("Range") != "" {
			t.Error("credential scope")
		}
		switch r.URL.Path {
		case "/v1/origin/intent":
			var in struct {
				Selector OriginSelector `json:"selector"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			if in.Selector != f.expected.Selector {
				t.Error("selector changed")
			}
			runtimeJSON(w, f.descriptor)
		case "/v1/origin/challenge":
			var in struct {
				Selector OriginSelector `json:"selector"`
				Nonce    string         `json:"nonce"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			c := f.challenge
			c.RequestNonce = in.Nonce
			c.Intent = edgemedia.OriginSessionIntent(f.expected.Intent)
			c.IssuedAt = f.now.Format(originTimeLayout)
			c.ExpiresAt = f.now.Add(30 * time.Second).Format(originTimeLayout)
			c.PrincipalExpiresAt = f.expected.Principal.ExpiresAt.Format(time.RFC3339Nano)
			aad, _ := edgemedia.CanonicalOriginSessionChallenge(c)
			enc, ct, e := edgemediacrypto.SealMeshHPKE(f.encryption, []byte("vcp.origin.session.hpke.v1"), []byte(aad), f.secret)
			if e != nil {
				t.Error(e)
			}
			f.challenge = c
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			json.NewEncoder(w).Encode(edgemedia.OriginChallengeResponse{Challenge: c, Enc: deviceTestB64(enc), Ciphertext: deviceTestB64(ct)})
		case "/v1/origin/session":
			var in struct {
				Proof       edgemedia.OriginSessionProof `json:"proof"`
				Selector    OriginSelector               `json:"selector"`
				ChallengeID string                       `json:"challengeId"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			if e := edgemedia.VerifyOriginSessionProof(f.challenge, in.Proof, f.signing, deviceHash(f.secret), time.Now()); e != nil {
				t.Error(e)
			}
			window := born.Window
			if mode == "birth-offset" {
				window.StartsAt = window.StartsAt.In(time.FixedZone("birth", 2*60*60))
				window.ExpiresAt = window.ExpiresAt.In(time.FixedZone("birth", 2*60*60))
			}
			runtimeJSON(w, OriginSession{SessionID: born.SessionID, AssetVersion: born.AssetVersion, Profile: born.Profile, Route: born.Route, Window: window})
		case "/v1/origin/sessions/born-session-1":
			count := reads.Add(1)
			current := born
			if mode == "resolve-offset" && count > 1 {
				current.Window.StartsAt = current.Window.StartsAt.In(time.FixedZone("resolve", -3*60*60))
				current.Window.ExpiresAt = current.Window.ExpiresAt.In(time.FixedZone("resolve", -3*60*60))
			}
			runtimeJSON(w, current)
		case "/v1/origin/sessions/born-session-1/release":
			releases.Add(1)
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(204)
		case "/v1/origin/playback/born-session-1/asset-1/full/blocks/segment/0/0":
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("X-Content-SHA256", deviceHash(f.block))
			w.Write(f.block)
		default:
			t.Error("unapproved path", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	f.trust.StationOrigin = server.URL
	f.trust.MediaOrigin = server.URL
	f.trust.Realm.Origin = server.URL
	f.expected.Realm = f.trust.Realm
	if e := f.device.saveReceipt(context.Background(), f.trust.Realm, f.expected.Receipt); e != nil {
		t.Fatal(e)
	}
	adapter, e := NewStationAdapter(StationAdapterOptions{BaseURL: server.URL, TrustedOrigin: server.URL, HTTPClient: server.Client()})
	if e != nil {
		t.Fatal(e)
	}
	playback, e := adapter.AuthorizeOriginPlayback(context.Background(), "runtime-token", f.expected.Selector, f.device, f.trust, f.expected.Principal, f.expected.Receipt, server.URL, server.Client())
	if e != nil {
		t.Fatal(e)
	}
	data, e := playback.ReadBlock(context.Background(), "segment", 0, 0)
	if e != nil || !bytes.Equal(data.Bytes, f.block) {
		t.Fatalf("block: %v", e)
	}
	clear(data.Bytes)
	if _, e = playback.ReadBlock(context.Background(), "segment", 0, 1); e == nil {
		t.Fatal("unmapped block accepted")
	}
	if e = playback.Release(context.Background()); e != nil {
		t.Fatal(e)
	}
	if e = playback.Release(context.Background()); e != nil {
		t.Fatal(e)
	}
	if e = playback.CheckCurrent(context.Background()); e == nil {
		t.Fatal("released generation current")
	}
	if releases.Load() != 1 || reads.Load() < 2 {
		t.Fatal("missing real currentness/release")
	}
}

// The complete native key path rejects substituted session/context before delivery.
func TestNativeOriginPlaybackOpenKeyContext(t *testing.T) {
	f := newDeviceFixture(t)
	f.now = time.Now().UTC().Truncate(time.Millisecond)
	f.device.now = time.Now
	f.expected.Principal.ExpiresAt = f.now.Add(2 * time.Minute)
	f.expected.Intent.StartsAt = f.now.Add(-time.Second).Format(originTimeLayout)
	f.expected.Intent.ExpiresAt = f.now.Add(time.Minute).Format(originTimeLayout)
	expected, issuer, wrap, signature, ck := deviceKeyFixture(t, f)
	opener, err := f.device.NewKeyOpener(issuer)
	if err != nil {
		t.Fatal(err)
	}
	descriptor := OriginRuntimeDescriptor{SessionID: expected.Session.SessionID, AssetVersion: expected.Session.AssetVersion, Profile: expected.Session.Profile, Route: "origin", Intent: expected.Proof.Intent, IntentFingerprint: expected.IntentFingerprint, ConsumerID: expected.ConsumerID, ConsumerGeneration: expected.ConsumerGeneration, DeviceID: expected.Proof.Receipt.DeviceID, Window: expected.Session.Window}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/origin/sessions/"+descriptor.SessionID {
			t.Error("unexpected currentness path")
		}
		runtimeJSON(w, descriptor)
	}))
	defer server.Close()
	adapter, err := NewStationAdapter(StationAdapterOptions{BaseURL: server.URL, TrustedOrigin: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	lifetime, cancel := context.WithDeadline(context.Background(), expected.Session.Window.ExpiresAt)
	defer cancel()
	playback := &NativeOriginPlayback{adapter: adapter, mediaClient: *server.Client(), mediaOrigin: server.URL, descriptor: descriptor, expected: expected.Proof, opener: opener, device: f.device, lifetime: lifetime, cancel: cancel, token: "runtime-token", releaseDone: make(chan struct{})}
	envelope := func(contextRaw []byte) []byte {
		return deviceTestJSON(t, map[string]any{"wrap": base64.StdEncoding.EncodeToString(wrap), "signature": signature, "context": json.RawMessage(contextRaw)})
	}
	contextRaw, err := keyContext(expected, issuer)
	if err != nil {
		t.Fatal(err)
	}
	var delivered []byte
	if err = playback.OpenKey(context.Background(), expected.Proof.Intent.ContentKeyID, envelope(contextRaw), func(value []byte) error { delivered = bytes.Clone(value); return nil }); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(delivered, ck) {
		t.Fatal("valid native key not delivered")
	}
	clear(delivered)
	for _, field := range []string{"originSessionId", "consumerGeneration", "deviceKeyHash", "expiresAt", "publicationDigest"} {
		var fields map[string]any
		if strictStationJSON(contextRaw, &fields) != nil {
			t.Fatal("context parse")
		}
		switch field {
		case "originSessionId":
			fields[field] = "other-session"
		case "consumerGeneration":
			fields[field] = "2"
		case "deviceKeyHash", "publicationDigest":
			fields[field] = strings.Repeat("f", 64)
		case "expiresAt":
			fields[field] = f.now.Add(40 * time.Second).Format(originTimeLayout)
		}
		err = playback.OpenKey(context.Background(), expected.Proof.Intent.ContentKeyID, envelope(deviceTestJSON(t, fields)), func([]byte) error { t.Fatal("substituted context delivered key", field); return nil })
		if err == nil {
			t.Fatal("substituted context accepted", field)
		}
	}
	playback.Invalidate()
	if err = playback.OpenKey(context.Background(), expected.Proof.Intent.ContentKeyID, envelope(contextRaw), func([]byte) error { t.Fatal("retired key delivered"); return nil }); err == nil {
		t.Fatal("retired key accepted")
	}
}

// Only explicit machine readiness is retriable; conflicts and generic 503 fail closed.
func TestNativeOriginRuntimeReadinessCodes(t *testing.T) {
	for _, tc := range []struct {
		status  int
		message string
		pending bool
	}{{503, "ORIGIN_PREPARING", true}, {503, "ORIGIN_NOT_READY", true}, {503, "ORIGIN_RUNTIME_UNAVAILABLE", false}, {409, "ORIGIN_PREPARING", false}} {
		t.Run(tc.message+string(rune(tc.status)), func(t *testing.T) {
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				json.NewEncoder(w).Encode(map[string]any{"code": tc.status*1000 + 2, "message": tc.message, "data": nil})
			}))
			defer s.Close()
			a, _ := NewStationAdapter(StationAdapterOptions{BaseURL: s.URL, TrustedOrigin: s.URL, HTTPClient: s.Client()})
			var d OriginRuntimeDescriptor
			err := a.runtimeRequest(context.Background(), http.MethodPost, "/v1/origin/intent", "runtime-token", []byte(`{}`), &d)
			if err == nil || OriginPreparationPending(err) != tc.pending {
				t.Fatalf("readiness=%v error=%v", tc.pending, err)
			}
		})
	}
}

// Tampered signed metadata and unpinned issuer references cannot reach proof or birth.
func TestNativeOriginRuntimeRejectsDescriptor(t *testing.T) {
	for _, mode := range []string{"map", "publication", "binding", "issuer", "scope", "expired", "duplicate", "redirect"} {
		t.Run(mode, func(t *testing.T) {
			f := newRuntimeFixture(t)
			d := f.descriptor
			switch mode {
			case "map":
				d.MapRaw = strings.Replace(d.MapRaw, "source-1", "source-2", 1)
			case "publication":
				d.PublicationSignature = strings.Repeat("A", 86)
			case "binding":
				d.BindingDigest = strings.Repeat("0", 64)
			case "issuer":
				d.SourceIssuerID = "untrusted"
			case "scope":
				d.Intent.ActionID = "other"
			case "expired":
				d.Window.ExpiresAt = f.now.Add(-time.Second)
			}
			var calls atomic.Int32
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if mode == "redirect" {
					http.Redirect(w, r, "https://untrusted.invalid", 307)
					return
				}
				if mode == "duplicate" {
					w.Header().Set("Content-Type", "application/json")
					w.Header().Set("Cache-Control", "no-store")
					w.Write([]byte(`{"code":0,"code":0,"message":"OK","data":{}}`))
					return
				}
				runtimeJSON(w, d)
			}))
			defer s.Close()
			f.trust.Realm.Origin = s.URL
			f.trust.StationOrigin = s.URL
			f.trust.MediaOrigin = s.URL
			if e := f.device.saveReceipt(context.Background(), f.trust.Realm, f.expected.Receipt); e != nil {
				t.Fatal(e)
			}
			a, _ := NewStationAdapter(StationAdapterOptions{BaseURL: s.URL, TrustedOrigin: s.URL, HTTPClient: s.Client()})
			p, e := a.AuthorizeOriginPlayback(context.Background(), "runtime-token", f.expected.Selector, f.device, f.trust, f.expected.Principal, f.expected.Receipt, s.URL, s.Client())
			if e == nil || p != nil {
				t.Fatal("unsafe descriptor accepted")
			}
			if calls.Load() != 1 {
				t.Fatal("unsafe descriptor reached proof")
			}
		})
	}
}
