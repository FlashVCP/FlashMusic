//go:build windows

package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"netease-music-mygo/internal/vcp"
	"vcp/pkg/edgemedia"
	"vcp/pkg/edgemediacrypto"
)

const stationTLSTime = "2006-01-02T15:04:05.000Z"

func stationTLSHash(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }
func stationTLSB64(raw []byte) string  { return base64.RawURLEncoding.EncodeToString(raw) }
func stationTLSJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}

type stationTLSRuntime struct {
	t                 *testing.T
	mu                sync.Mutex
	now               time.Time
	guest             vcp.GuestSessionCredential
	signing           ed25519.PrivateKey
	receipt           vcp.DeviceReceipt
	registration      map[string]any
	registrationCount int
	challenge         edgemedia.OriginSessionChallenge
	descriptor        vcp.OriginRuntimeDescriptor
	born              vcp.OriginRuntimeDescriptor
	proofSecret       []byte
	paths             chan string
	release           chan struct{}
	blockBirth        chan struct{}
	birthStarted      chan struct{}
}

func newStationTLSRuntime(t *testing.T) *stationTLSRuntime {
	t.Helper()
	_, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	r := &stationTLSRuntime{t: t, now: now, signing: key, proofSecret: bytes.Repeat([]byte{9}, 32), paths: make(chan string, 64), release: make(chan struct{}, 2), birthStarted: make(chan struct{}, 1)}
	r.guest = vcp.GuestSessionCredential{Token: stationTLSB64(bytes.Repeat([]byte{4}, 32)), Session: vcp.GuestSessionInfo{OperatorID: "tenant-ui", SessionID: "guest-tls-session", AudienceID: "guest-tls-audience", ExpiresAt: now.Add(5 * time.Minute)}}
	t.Cleanup(func() { clear(key) })
	return r
}
func (r *stationTLSRuntime) envelope(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "OK", "data": data})
}
func (r *stationTLSRuntime) serve(w http.ResponseWriter, req *http.Request) {
	r.paths <- req.Method + " " + req.URL.Path
	if req.URL.Path != "/api/v1/station/guest-sessions" && req.Header.Get("Authorization") != "Bearer "+r.guest.Token {
		r.t.Error("TLS flow lost actual guest bearer")
		w.WriteHeader(401)
		return
	}
	var body map[string]any
	if req.Method == http.MethodPost {
		raw, _ := io.ReadAll(io.LimitReader(req.Body, 65536))
		if e := json.Unmarshal(raw, &body); e != nil {
			r.t.Error(e)
			w.WriteHeader(400)
			return
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	switch req.URL.Path {
	case "/api/v1/station/guest-sessions":
		r.envelope(w, 201, r.guest)
	case "/api/v1/station/guest-session":
		r.envelope(w, 200, r.guest.Session)
	case "/api/v1/station/dramas/cloud-1-0/episodes/real-one/preparation-intent", "/api/v1/station/dramas/cloud-1-0/episodes/real-two/preparation-intent":
		if req.Header.Get("Idempotency-Key") == "" {
			r.t.Error("missing stable action")
		}
		episode, number := "real-one", 1
		if strings.Contains(req.URL.Path, "real-two") {
			episode, number = "real-two", 2
		}
		r.envelope(w, 200, vcp.GuestPreparationResult{OperatorID: "tenant-ui", IntentID: "prepare-tls", CloudDramaID: "cloud-1-0", EpisodeID: episode, EpisodeNumber: number, State: "preparing", SelectedCodec: "h264", PreparationAuthorized: true, PlaybackEnabled: false})
	case "/api/edge/v1/mesh/devices/challenges":
		r.registrationCount++
		if r.registrationCount > 1 {
			r.t.Errorf("device registration repeated")
			r.envelope(w, 409, nil)
			return
		}
		now := time.Now().UTC().Truncate(time.Millisecond)
		r.registration = map[string]any{"protocol": "mesh-device-registration-v1", "authorityDomainId": "authority-1", "environment": "test", "regionEpoch": "1", "challengeId": "registration-tls", "deviceId": "device-tls", "accountId": r.guest.Session.AudienceID, "requestNonce": body["requestNonce"], "signingPublicKey": body["signingPublicKey"], "encryptionPublicKey": body["encryptionPublicKey"], "issuedAt": now.Format(stationTLSTime), "expiresAt": now.Add(time.Minute).Format(stationTLSTime)}
		aad, e := edgemedia.CanonicalMeshDeviceChallenge(stationTLSJSON(r.t, r.registration))
		if e != nil {
			r.t.Error(e)
			return
		}
		x, _ := base64.RawURLEncoding.DecodeString(body["encryptionPublicKey"].(string))
		enc, ct, e := edgemediacrypto.SealMeshHPKE(x, []byte(edgemedia.MeshDeviceRegistrationInfo), []byte(aad), r.proofSecret)
		if e != nil {
			r.t.Error(e)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(map[string]any{"challenge": r.registration, "enc": stationTLSB64(enc), "ciphertext": stationTLSB64(ct)})
	case "/api/edge/v1/mesh/devices/complete":
		if !edgemedia.VerifyMeshDeviceProof(stationTLSJSON(r.t, r.registration), body["secret"].(string), body["signature"].(string), stationTLSHash(r.proofSecret), time.Now) {
			r.t.Error("registration proof not verified")
		}
		signing := r.registration["signingPublicKey"].(string)
		encryption := r.registration["encryptionPublicKey"].(string)
		sp, _ := base64.RawURLEncoding.DecodeString(signing)
		xp, _ := base64.RawURLEncoding.DecodeString(encryption)
		r.receipt = vcp.DeviceReceipt{DeviceID: "device-tls", AccountID: r.guest.Session.AudienceID, SigningPublicKey: signing, EncryptionPublicKey: encryption, DeviceKeyHash: stationTLSHash(sp), DeviceEncryptionKeyHash: stationTLSHash(xp), RegistrationVersion: "1", DeviceRevocationVersion: "0", State: "ACTIVE", CredentialID: "credential-tls"}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(r.receipt)
	case "/v1/origin/intent":
		var input struct {
			Selector vcp.OriginSelector `json:"selector"`
		}
		json.Unmarshal(stationTLSJSON(r.t, body), &input)
		if input.Selector.OperatorID != "tenant-ui" || (input.Selector.EpisodeID != "real-one" && input.Selector.EpisodeID != "real-two") || input.Selector.CloudDramaID != "cloud-1-0" || input.Selector.DeviceID != r.receipt.DeviceID {
			r.t.Error("selector changed before intent")
		}
		r.descriptor = r.describe(input.Selector)
		r.envelope(w, 200, r.descriptor)
	case "/v1/origin/challenge":
		var input struct {
			Selector vcp.OriginSelector `json:"selector"`
			Nonce    string             `json:"nonce"`
		}
		json.Unmarshal(stationTLSJSON(r.t, body), &input)
		now := time.Now().UTC().Truncate(time.Millisecond)
		r.challenge = edgemedia.OriginSessionChallenge{Protocol: edgemedia.OriginSessionProtocol, AuthorityDomainID: "authority-1", Environment: "test", CenterID: "center-1", RegionEpoch: "1", ChallengeID: "origin-challenge-tls", RequestNonce: input.Nonce, Issuer: "guest-issuer", AccountID: r.guest.Session.AudienceID, LoginSessionID: r.guest.Session.SessionID, PrincipalExpiresAt: r.guest.Session.ExpiresAt.Format(time.RFC3339Nano), DeviceID: r.receipt.DeviceID, RegistrationVersion: "1", DeviceRevocationVersion: "0", DeviceKeyHash: r.receipt.DeviceKeyHash, DeviceEncryptionKeyHash: r.receipt.DeviceEncryptionKeyHash, Intent: edgemedia.OriginSessionIntent(r.descriptor.Intent), IssuedAt: now.Format(stationTLSTime), ExpiresAt: now.Add(50 * time.Second).Format(stationTLSTime)}
		aad, e := edgemedia.CanonicalOriginSessionChallenge(r.challenge)
		if e != nil {
			r.t.Error(e)
			return
		}
		x, _ := base64.RawURLEncoding.DecodeString(r.receipt.EncryptionPublicKey)
		enc, ct, e := edgemediacrypto.SealMeshHPKE(x, []byte("vcp.origin.session.hpke.v1"), []byte(aad), r.proofSecret)
		if e != nil {
			r.t.Error(e)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(edgemedia.OriginChallengeResponse{Challenge: r.challenge, Enc: stationTLSB64(enc), Ciphertext: stationTLSB64(ct)})
	case "/v1/origin/session":
		var input struct {
			Proof edgemedia.OriginSessionProof `json:"proof"`
		}
		json.Unmarshal(stationTLSJSON(r.t, body), &input)
		pub, _ := base64.RawURLEncoding.DecodeString(r.receipt.SigningPublicKey)
		if e := edgemedia.VerifyOriginSessionProof(r.challenge, input.Proof, pub, stationTLSHash(r.proofSecret), time.Now()); e != nil {
			r.t.Error(e)
		}
		r.born = r.descriptor
		r.born.SessionID = "born-tls"
		r.born.Window.ExpiresAt = r.now.Add(45 * time.Second)
		r.birthStarted <- struct{}{}
		if r.blockBirth != nil {
			select {
			case <-r.blockBirth:
			case <-req.Context().Done():
				return
			}
		}
		r.envelope(w, 200, vcp.OriginSession{SessionID: r.born.SessionID, AssetVersion: r.born.AssetVersion, Profile: r.born.Profile, Route: "origin", Window: r.born.Window})
	case "/v1/origin/sessions/born-tls":
		r.envelope(w, 200, r.born)
	case "/v1/origin/sessions/born-tls/release":
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(204)
		r.release <- struct{}{}
	default:
		r.t.Errorf("unexpected TLS request %s", req.URL.Path)
		w.WriteHeader(404)
	}
}
func (r *stationTLSRuntime) describe(selector vcp.OriginSelector) vcp.OriginRuntimeDescriptor {
	t := r.t
	block := bytes.Repeat([]byte{11}, 16)
	mapping := edgemedia.SegmentTransportMap{Protocol: edgemedia.SegmentTransportMapProtocol, AuthorityDomainID: "authority-1", CloudEpisodeID: "real-one", MediaID: "media-tls", AssetVersion: "asset-tls", RenditionID: "asset-tls/full", Profile: "full", Codec: "h264", SourceVersion: "source-1", PolicyVersion: "policy-1", ContentKeyID: "key-tls", KeyVersion: 1}
	for i := -1; i < 1; i++ {
		kind := "segment"
		duration := int64(1000000)
		if i < 0 {
			kind = "init"
			duration = 0
		}
		mapping.Parents = append(mapping.Parents, edgemedia.SegmentTransportParent{Kind: kind, Index: int64(i), DurationUs: duration, CipherBytes: 16, CipherSHA256: stationTLSHash(block), IV: strings.Repeat("0", 32), Blocks: []edgemedia.SegmentTransportBlock{{Length: 16, CipherSHA256: stationTLSHash(block)}}})
	}
	mapRaw := stationTLSJSON(t, mapping)
	canonical, e := edgemedia.CanonicalSegmentTransportMap(mapRaw)
	if e != nil {
		t.Fatal(e)
	}
	playlist, e := edgemedia.BuildOriginSourcePlaylist(mapRaw)
	if e != nil {
		t.Fatal(e)
	}
	start := r.now.Add(-time.Second)
	end := r.now.Add(time.Minute)
	binding := map[string]any{"protocol": edgemedia.OriginTransportBindingProtocol, "domain": edgemedia.OriginTransportBindingDomain, "issuerId": "source-issuer", "signingKeyId": "source-signing", "authorityDomainId": "authority-1", "environment": "test", "regionEpoch": "1", "cloudEpisodeId": "real-one", "mediaId": "media-tls", "assetVersion": "asset-tls", "renditionId": "asset-tls/full", "profile": "full", "codec": "h264", "sourceVersion": "source-1", "policyVersion": "policy-1", "contentKeyId": "key-tls", "keyVersion": 1, "mapDigest": stationTLSHash([]byte(canonical)), "publicationDigest": strings.Repeat("a", 64), "issuedAt": start.Format(stationTLSTime), "expiresAt": end.Format(stationTLSTime)}
	publication := map[string]any{}
	for k, v := range binding {
		publication[k] = v
	}
	delete(publication, "mapDigest")
	delete(publication, "publicationDigest")
	publication["protocol"] = edgemedia.OriginSourcePublicationProtocol
	publication["domain"] = edgemedia.OriginSourcePublicationDomain
	publication["canonicalMapDigest"] = stationTLSHash([]byte(canonical))
	publication["mediaPlaylistSha256"] = stationTLSHash(playlist)
	for _, k := range []string{"sourceSha256", "rangesSha256", "ciphertextSha256"} {
		publication[k] = strings.Repeat("d", 64)
	}
	pubRaw := stationTLSJSON(t, publication)
	pc, e := edgemedia.CanonicalOriginSourcePublication(pubRaw, mapRaw, playlist)
	if e != nil {
		t.Fatal(e)
	}
	ps, e := edgemedia.SignOriginSourcePublication(pubRaw, mapRaw, playlist, r.signing)
	if e != nil {
		t.Fatal(e)
	}
	binding["publicationDigest"] = stationTLSHash([]byte(pc))
	bindRaw := stationTLSJSON(t, binding)
	bc, e := edgemedia.CanonicalOriginTransportBinding(bindRaw, mapRaw)
	if e != nil {
		t.Fatal(e)
	}
	bs, e := edgemedia.SignOriginTransportBinding(bindRaw, mapRaw, r.signing)
	if e != nil {
		t.Fatal(e)
	}
	intent := vcp.OriginSessionIntent{Route: "origin", ActionID: selector.ActionID, SessionID: "intent-tls", OperatorID: selector.OperatorID, CloudEpisodeID: selector.EpisodeID, MediaID: "media-tls", AssetVersion: "asset-tls", RenditionID: "asset-tls/full", Profile: "full", Codec: "h264", DeviceID: r.receipt.DeviceID, SourceVersion: "source-1", PolicyVersion: "policy-1", ContentKeyID: "key-tls", KeyVersion: "1", EntitlementRef: "entitlement-tls", EntitlementVersion: "0", RevocationVersion: "0", EntitlementDigest: strings.Repeat("a", 64), PublicationDigest: stationTLSHash([]byte(pc)), TransportBindingDigest: stationTLSHash([]byte(bc)), StartsAt: start.Format(stationTLSTime), ExpiresAt: end.Format(stationTLSTime)}
	fingerprint := stationTLSHash(stationTLSJSON(t, []any{"guest-issuer", r.guest.Session.AudienceID, r.guest.Session.SessionID, r.guest.Session.ExpiresAt.Format(time.RFC3339Nano), intent}))
	return vcp.OriginRuntimeDescriptor{SessionID: intent.SessionID, AssetVersion: intent.AssetVersion, Profile: intent.Profile, Route: "origin", Window: vcp.OriginSessionWindow{StartsAt: start, ExpiresAt: end}, Intent: intent, IntentFingerprint: fingerprint, ConsumerID: "consumer-tls", ConsumerGeneration: "1", AuthorityDomainID: "authority-1", Environment: "test", CenterID: "center-1", RegionEpoch: "1", DeviceID: r.receipt.DeviceID, DeviceKeyHash: r.receipt.DeviceKeyHash, DeviceEncryptionKeyHash: r.receipt.DeviceEncryptionKeyHash, RegistrationVersion: "1", DeviceRevocationVersion: "0", KeyIssuerID: "key-issuer", KeySigningID: "key-signing", SourceIssuerID: "source-issuer", SourceSigningKeyID: "source-signing", MapRaw: string(mapRaw), MapDigest: stationTLSHash([]byte(canonical)), PublicationRaw: string(pubRaw), PublicationSignature: ps, PublicationDigest: stationTLSHash([]byte(pc)), BindingRaw: string(bindRaw), BindingSignature: bs, BindingDigest: stationTLSHash([]byte(bc)), PlaylistDigest: stationTLSHash(playlist)}
}

// A real play click traverses production guest/register/intent/proof/birth TLS clients and hands off the born native session.
func TestStationPlaybackClickTLSBornHandoff(t *testing.T) {
	t.Run("handoff", func(t *testing.T) { stationPlaybackTLSClick(t, false) })
	t.Run("cancel-queued-born-handoff", func(t *testing.T) { stationPlaybackTLSClick(t, true) })
}

func stationPlaybackTLSClick(t *testing.T, cancelQueued bool) {
	a, _, posted := stationCatalogFixture(t)
	a.selectStationDrama(stationCatalogItems(1, 1)[0])
	vm := a.stationCatalog
	vm.episodes = []vcp.StationCatalogEpisodeItem{{EpisodeID: "real-one", EpisodeNumber: 1}, {EpisodeID: "real-two", EpisodeNumber: 2}}
	vm.selectedEpisodeID = "real-one"
	runtime := newStationTLSRuntime(t)
	server := httptest.NewTLSServer(http.HandlerFunc(runtime.serve))
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	adapter, e := vcp.NewStationAdapter(vcp.StationAdapterOptions{BaseURL: server.URL, TrustedOrigin: server.URL, HTTPClient: server.Client()})
	if e != nil {
		t.Fatal(e)
	}
	pub := runtime.signing.Public().(ed25519.PublicKey)
	trust := vcp.OriginPlaybackTrust{StationOrigin: server.URL, MediaOrigin: server.URL, Realm: vcp.OriginDeviceRealm{Origin: server.URL, AuthorityDomainID: "authority-1", Environment: "test", CenterID: "center-1", RegionEpoch: "1", Issuer: "guest-issuer"}, Source: vcp.OriginKeyIssuer{IssuerID: "source-issuer", SigningKeyID: "source-signing", PublicKey: pub}, Key: vcp.OriginKeyIssuer{IssuerID: "key-issuer", SigningKeyID: "key-signing", PublicKey: pub}}
	oldAdapter, oldNative, oldMount := stationPlaybackAdapter, stationOriginNativeConfig, stationOriginMount
	t.Cleanup(func() {
		stationPlaybackAdapter = oldAdapter
		stationOriginNativeConfig = oldNative
		stationOriginMount = oldMount
	})
	stationPlaybackAdapter = func() (*vcp.StationAdapter, error) { return adapter, nil }
	privateDir := t.TempDir()
	stationOriginNativeConfig = func() (stationOriginConfig, error) {
		return stationOriginConfig{trust: trust, deviceDir: privateDir, roots: roots, mediaClient: server.Client()}, nil
	}
	handed := make(chan *vcp.NativeOriginPlayback, 1)
	stationOriginMount = func(_ *app, p *vcp.NativeOriginPlayback, _ uint64) error { handed <- p; return nil }
	// Reconstruct with production callbacks, retaining only offline catalog metadata.
	live := newStationCatalog()
	vm.createGuest, vm.resolveGuest, vm.prepareGuest, vm.authorizeOrigin = live.createGuest, live.resolveGuest, live.prepareGuest, live.authorizeOrigin
	tt := stationTheaterTester(a)
	tt.Frame()
	if e = tt.Click("Station 播放"); e != nil {
		t.Fatal(e)
	}
	tt.Frame()
	stationCatalogReceive(t, runtime.birthStarted)
	if cancelQueued {
		a.selectStationEpisode("real-two")
	}
	stationCatalogReceive(t, posted)()
	if cancelQueued {
		select {
		case p := <-handed:
			t.Fatalf("canceled birth reached mount: %v", p)
		case <-time.After(200 * time.Millisecond):
		}
		if vm.originPlayback != nil || vm.playbackReady || vm.playbackLoading {
			t.Fatal("canceled birth retained playback state")
		}
		return
	}
	p := stationCatalogReceive(t, handed)
	if vm.originPlayback != p || p.Descriptor().SessionID != "born-tls" || vm.playbackLoading || vm.playbackReady || a.videoWeb != nil || a.videoWebURL != "" {
		t.Fatal("click did not hand off real born scope without claiming frames")
	}
	if e = p.CheckCurrent(context.Background()); e != nil {
		t.Fatal(e)
	}
	a.selectStationEpisode("real-two")
	if vm.originPlayback != nil || vm.playbackReady || p.CheckCurrent(context.Background()) == nil {
		t.Fatal("episode switch retained old native capability")
	}
	stationCatalogReceive(t, runtime.release)
	runtime.mu.Lock()
	got := runtime.born.Intent.ActionID
	runtime.mu.Unlock()
	if got == "" {
		t.Fatal("missing stable action")
	}
	// The old born object is already retired; a later generation cannot use it.
	vm.playbackGeneration++
	if vm.originPlayback != nil || vm.playbackReady || p.CheckCurrent(context.Background()) == nil {
		t.Fatal("late born capability repopulated canceled generation")
	}
}
