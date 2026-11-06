package vcp

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"vcp/pkg/edgemedia"
	"vcp/pkg/edgemediacrypto"
)

// This store is test-only injection at the OS protected-store boundary, not a proof provider.
type memoryDeviceStore struct {
	raw  []byte
	fail bool
}

func (s *memoryDeviceStore) Load(context.Context) ([]byte, error) {
	if s.fail {
		return nil, errors.New("private diagnostic")
	}
	if s.raw == nil {
		return nil, os.ErrNotExist
	}
	return bytes.Clone(s.raw), nil
}
func (s *memoryDeviceStore) Save(_ context.Context, raw []byte) error {
	if s.fail {
		return errors.New("private diagnostic")
	}
	clear(s.raw)
	s.raw = bytes.Clone(raw)
	return nil
}
func deviceTestHash(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }
func deviceTestB64(raw []byte) string  { return base64.RawURLEncoding.EncodeToString(raw) }
func deviceTestJSON(t *testing.T, value any) []byte {
	t.Helper()
	b, e := json.Marshal(value)
	if e != nil {
		t.Fatal(e)
	}
	return b
}

type deviceFixture struct {
	device              *NativeOriginDevice
	store               *memoryDeviceStore
	expected            OriginProofExpectation
	challenge           edgemedia.OriginSessionChallenge
	response            OriginChallengeResponse
	secret              []byte
	signing, encryption []byte
	now                 time.Time
}

func newDeviceFixture(t *testing.T) deviceFixture {
	t.Helper()
	store := &memoryDeviceStore{}
	d, err := openOriginDevice(context.Background(), store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close(); clear(store.raw) })
	now := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	d.now = func() time.Time { return now }
	pub, err := d.PublicKeys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	signing, _ := base64.RawURLEncoding.DecodeString(pub.SigningPublicKey)
	encryption, _ := base64.RawURLEncoding.DecodeString(pub.EncryptionPublicKey)
	receipt := DeviceReceipt{DeviceID: "device-1", AccountID: "guest-1", SigningPublicKey: pub.SigningPublicKey, EncryptionPublicKey: pub.EncryptionPublicKey, DeviceKeyHash: deviceTestHash(signing), DeviceEncryptionKeyHash: deviceTestHash(encryption), RegistrationVersion: "1", DeviceRevocationVersion: "0", State: "ACTIVE"}
	realm := OriginDeviceRealm{Origin: "https://station.invalid", AuthorityDomainID: "authority-1", Environment: "test", CenterID: "center-1", RegionEpoch: "1", Issuer: "issuer-1"}
	if err := d.saveReceipt(context.Background(), realm, receipt); err != nil {
		t.Fatal(err)
	}
	selector := OriginSelector{OperatorID: "operator-1", CloudDramaID: "drama-1", EpisodeID: "episode-1", ActionID: "action-1", DeviceID: "device-1"}
	intent := OriginSessionIntent{Route: "origin", ActionID: selector.ActionID, SessionID: "intent-session-1", OperatorID: selector.OperatorID, CloudEpisodeID: selector.EpisodeID, MediaID: "media-1", AssetVersion: "asset-1", RenditionID: "asset-1/full", Profile: "full", Codec: "h264", DeviceID: selector.DeviceID, SourceVersion: "source-1", PolicyVersion: "policy-1", ContentKeyID: "key-1", KeyVersion: "1", EntitlementRef: "entitlement-1", EntitlementVersion: "0", RevocationVersion: "0", EntitlementDigest: strings.Repeat("a", 64), PublicationDigest: strings.Repeat("b", 64), TransportBindingDigest: strings.Repeat("c", 64), StartsAt: now.Format(originTimeLayout), ExpiresAt: now.Add(time.Minute).Format(originTimeLayout)}
	expected := OriginProofExpectation{Realm: realm, Principal: OriginDevicePrincipal{AccountID: "guest-1", LoginSessionID: "guest-session-1", ExpiresAt: now.Add(2 * time.Minute)}, Receipt: receipt, Selector: selector, Nonce: deviceTestB64(bytes.Repeat([]byte{7}, 32)), Intent: intent}
	var sharedIntent edgemedia.OriginSessionIntent
	if err := json.Unmarshal(deviceTestJSON(t, intent), &sharedIntent); err != nil {
		t.Fatal(err)
	}
	challenge := edgemedia.OriginSessionChallenge{Protocol: edgemedia.OriginSessionProtocol, AuthorityDomainID: realm.AuthorityDomainID, Environment: realm.Environment, CenterID: realm.CenterID, RegionEpoch: realm.RegionEpoch, ChallengeID: "challenge-1", RequestNonce: expected.Nonce, Issuer: realm.Issuer, LoginSessionID: expected.Principal.LoginSessionID, AccountID: expected.Principal.AccountID, PrincipalExpiresAt: expected.Principal.ExpiresAt.Format(time.RFC3339Nano), DeviceID: receipt.DeviceID, RegistrationVersion: receipt.RegistrationVersion, DeviceRevocationVersion: receipt.DeviceRevocationVersion, DeviceKeyHash: receipt.DeviceKeyHash, DeviceEncryptionKeyHash: receipt.DeviceEncryptionKeyHash, Intent: sharedIntent, IssuedAt: now.Format(originTimeLayout), ExpiresAt: now.Add(30 * time.Second).Format(originTimeLayout)}
	aad, err := edgemedia.CanonicalOriginSessionChallenge(challenge)
	if err != nil {
		t.Fatal(err)
	}
	secret := bytes.Repeat([]byte{9}, 32)
	enc, ct, err := edgemediacrypto.SealMeshHPKE(encryption, []byte("vcp.origin.session.hpke.v1"), []byte(aad), secret)
	if err != nil {
		t.Fatal(err)
	}
	var response OriginChallengeResponse
	if err := json.Unmarshal(deviceTestJSON(t, edgemedia.OriginChallengeResponse{Challenge: challenge, Enc: deviceTestB64(enc), Ciphertext: deviceTestB64(ct)}), &response); err != nil {
		t.Fatal(err)
	}
	return deviceFixture{d, store, expected, challenge, response, secret, signing, encryption, now}
}

// Real reviewed HPKE and Ed25519 proof output must verify with the original VCP verifier.
func TestNativeOriginDeviceMissingReceiptIsDistinct(t *testing.T) {
	store := &memoryDeviceStore{}
	d, err := openOriginDevice(context.Background(), store)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	_, _, err = d.Receipt(context.Background())
	if !errors.Is(err, ErrNativeDeviceNotRegistered) {
		t.Fatalf("missing receipt error=%v", err)
	}
}

func TestNativeOriginProofVerifiedByReviewedSDK(t *testing.T) {
	f := newDeviceFixture(t)
	provider, err := f.device.NewProofProvider(f.expected)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := provider.CreateOriginSessionProof(context.Background(), f.expected.Selector, f.response)
	if err != nil {
		t.Fatal(err)
	}
	if err := edgemedia.VerifyOriginSessionProof(f.challenge, edgemedia.OriginSessionProof(proof), f.signing, deviceTestHash(f.secret), f.now); err != nil {
		t.Fatal(err)
	}
}

// Independently pinned scope must reject altered server or caller bindings without returning any proof.
func TestNativeOriginProofRejectsBindings(t *testing.T) {
	edits := map[string]func(*OriginChallengeResponse){
		"nonce": func(r *OriginChallengeResponse) {
			r.Challenge.RequestNonce = deviceTestB64(bytes.Repeat([]byte{8}, 32))
		},
		"action":           func(r *OriginChallengeResponse) { r.Challenge.Intent.ActionID = "action-2" },
		"device":           func(r *OriginChallengeResponse) { r.Challenge.DeviceID = "device-2" },
		"authority":        func(r *OriginChallengeResponse) { r.Challenge.AuthorityDomainID = "authority-2" },
		"environment":      func(r *OriginChallengeResponse) { r.Challenge.Environment = "production" },
		"center":           func(r *OriginChallengeResponse) { r.Challenge.CenterID = "center-2" },
		"epoch":            func(r *OriginChallengeResponse) { r.Challenge.RegionEpoch = "2" },
		"issuer":           func(r *OriginChallengeResponse) { r.Challenge.Issuer = "issuer-2" },
		"principal":        func(r *OriginChallengeResponse) { r.Challenge.AccountID = "account-2" },
		"login":            func(r *OriginChallengeResponse) { r.Challenge.LoginSessionID = "login-2" },
		"principal expiry": func(r *OriginChallengeResponse) { r.Challenge.PrincipalExpiresAt = futurePrincipal() },
		"registration":     func(r *OriginChallengeResponse) { r.Challenge.RegistrationVersion = "2" },
		"revocation":       func(r *OriginChallengeResponse) { r.Challenge.DeviceRevocationVersion = "1" },
		"signing key":      func(r *OriginChallengeResponse) { r.Challenge.DeviceKeyHash = strings.Repeat("d", 64) },
		"encryption key":   func(r *OriginChallengeResponse) { r.Challenge.DeviceEncryptionKeyHash = strings.Repeat("d", 64) },
		"publication":      func(r *OriginChallengeResponse) { r.Challenge.Intent.PublicationDigest = strings.Repeat("d", 64) },
		"expired":          func(r *OriginChallengeResponse) { r.Challenge.ExpiresAt = r.Challenge.IssuedAt },
		"future":           func(r *OriginChallengeResponse) { r.Challenge.IssuedAt = r.Challenge.ExpiresAt },
		"ciphertext":       func(r *OriginChallengeResponse) { r.Ciphertext = deviceTestB64(bytes.Repeat([]byte{1}, 48)) },
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			f := newDeviceFixture(t)
			provider, err := f.device.NewProofProvider(f.expected)
			if err != nil {
				t.Fatal(err)
			}
			response := f.response
			edit(&response)
			proof, err := provider.CreateOriginSessionProof(context.Background(), f.expected.Selector, response)
			if err == nil || proof != (OriginSessionProof{}) {
				t.Fatal("mismatch returned proof")
			}
		})
	}
}
func futurePrincipal() string { return "2026-11-06T13:00:00Z" }

// Cancellation, close, changed custody keys and store errors must fail closed without secret diagnostics.
func TestNativeDeviceLifecycle(t *testing.T) {
	f := newDeviceFixture(t)
	provider, err := f.device.NewProofProvider(f.expected)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if proof, err := provider.CreateOriginSessionProof(ctx, f.expected.Selector, f.response); !errors.Is(err, context.Canceled) || proof != (OriginSessionProof{}) {
		t.Fatal("cancellation ignored")
	}
	f.store.fail = true
	if proof, err := provider.CreateOriginSessionProof(context.Background(), f.expected.Selector, f.response); err == nil || strings.Contains(err.Error(), "private diagnostic") || proof != (OriginSessionProof{}) {
		t.Fatal("store failure leaked or succeeded")
	}
	f.store.fail = false
	// Reopening must use the same OS-protected identity, not generate a replacement.
	original, _ := f.device.PublicKeys(context.Background())
	reopened, err := openOriginDevice(context.Background(), f.store)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	actual, _ := reopened.PublicKeys(context.Background())
	if original != actual {
		t.Fatal("identity changed")
	}
	f.device.Close()
	if proof, err := provider.CreateOriginSessionProof(context.Background(), f.expected.Selector, f.response); err == nil || proof != (OriginSessionProof{}) {
		t.Fatal("closed provider succeeded")
	}
	// A newly generated custody key cannot use the old public receipt.
	other, err := openOriginDevice(context.Background(), &memoryDeviceStore{})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := other.saveReceipt(context.Background(), f.expected.Realm, f.expected.Receipt); err == nil {
		t.Fatal("foreign receipt accepted")
	}
}

func deviceKeyFixture(t *testing.T, f deviceFixture) (OriginKeyExpectation, OriginKeyIssuer, []byte, string, []byte) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(priv)
	issuer := OriginKeyIssuer{IssuerID: "issuer-1", SigningKeyID: "signer-1", PublicKey: pub}
	expected := OriginKeyExpectation{Proof: f.expected, Session: OriginSession{SessionID: "born-session-1", Window: OriginSessionWindow{StartsAt: f.now, ExpiresAt: f.now.Add(30 * time.Second)}, AssetVersion: "asset-1", Profile: "full", Route: "origin"}, IntentFingerprint: strings.Repeat("d", 64), ConsumerID: "consumer-1", ConsumerGeneration: "1", IssuedAt: f.now, ExpiresAt: f.now.Add(20 * time.Second)}
	// Build server context independently of the production opener.
	m := map[string]any{"protocol": edgemedia.OriginKeyWrapProtocol, "suite": edgemedia.OriginKeyWrapSuite, "issuerId": issuer.IssuerID, "signingKeyId": issuer.SigningKeyID, "authorityDomainId": "authority-1", "environment": "test", "regionEpoch": "1", "originSessionId": "born-session-1", "intentFingerprint": expected.IntentFingerprint, "mediaId": "media-1", "assetVersion": "asset-1", "renditionId": "asset-1/full", "profile": "full", "codec": "h264", "contentKeyId": "key-1", "keyVersion": "1", "entitlementDigest": f.expected.Intent.EntitlementDigest, "publicationDigest": f.expected.Intent.PublicationDigest, "transportBindingDigest": f.expected.Intent.TransportBindingDigest, "deviceId": "device-1", "deviceKeyHash": f.expected.Receipt.DeviceKeyHash, "deviceEncryptionKeyHash": f.expected.Receipt.DeviceEncryptionKeyHash, "registrationVersion": "1", "deviceRevocationVersion": "0", "consumerId": "consumer-1", "consumerGeneration": "1", "issuedAt": f.now.Format(originTimeLayout), "expiresAt": f.now.Add(20 * time.Second).Format(originTimeLayout)}
	ck := bytes.Repeat([]byte{42}, 16)
	wrap, sig, err := edgemedia.SealOriginContentKey(deviceTestJSON(t, m), f.encryption, ck, priv, func() time.Time { return f.now })
	if err != nil {
		t.Fatal(err)
	}
	return expected, issuer, wrap, sig, ck
}

// The CK reaches only the native callback and owned key buffers are wiped after the callback.
func TestNativeOriginKeyOpenAndClear(t *testing.T) {
	f := newDeviceFixture(t)
	expected, issuer, wrap, sig, ck := deviceKeyFixture(t, f)
	opener, err := f.device.NewKeyOpener(issuer)
	if err != nil {
		t.Fatal(err)
	}
	var retained []byte
	err = opener.Open(context.Background(), expected, wrap, sig, func(key []byte) error {
		if !bytes.Equal(key, ck) {
			t.Fatal("wrong CK")
		}
		retained = key
		return nil
	})
	if err != nil || len(retained) != 16 || !bytes.Equal(retained, make([]byte, 16)) {
		t.Fatal("open failed or CK not cleared")
	}
	err = opener.Open(context.Background(), expected, wrap, sig, func(key []byte) error { retained = key; return errors.New("private callback diagnostic") })
	if err == nil || strings.Contains(err.Error(), "private callback") || !bytes.Equal(retained, make([]byte, 16)) {
		t.Fatal("callback failure leaked CK or diagnostic")
	}
}

// Private seed/signing/X25519 buffers must already be cleared when CK crypto returns, before any callback.
func TestNativeOriginKeyClearsMaterialBeforeDelivery(t *testing.T) {
	f := newDeviceFixture(t)
	expected, issuer, wrap, sig, ck := deviceKeyFixture(t, f)
	f.device.mu.Lock()
	m, err := f.device.load(context.Background())
	f.device.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	raw, signing, encryption := m.raw, m.signing, m.encryption
	contextRaw, err := keyContext(expected, issuer)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := openOriginKeyMaterial(m, wrap, sig, contextRaw, issuer.PublicKey, f.device.now)
	defer clear(opened)
	if err != nil || !bytes.Equal(opened, ck) {
		t.Fatal("CK crypto failed")
	}
	for _, owned := range [][]byte{raw, signing, encryption} {
		if !bytes.Equal(owned, make([]byte, len(owned))) {
			t.Fatal("private device material survived crypto boundary")
		}
	}
}

// Cancellation after crypto starts but before delivery admission must suppress the callback deterministically.
func TestNativeOriginKeyCancelBeforeAdmission(t *testing.T) {
	f := newDeviceFixture(t)
	expected, issuer, wrap, sig, _ := deviceKeyFixture(t, f)
	opener, err := f.device.NewKeyOpener(issuer)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Reviewed crypto evaluates this clock under the custody mutex before it
	// returns; cancellation here occurs after load and before the admission check.
	f.device.now = func() time.Time { cancel(); return f.now }
	called := false
	err = opener.Open(ctx, expected, wrap, sig, func([]byte) error { called = true; return nil })
	if !errors.Is(err, context.Canceled) || called {
		t.Fatal("pre-admission cancellation delivered CK")
	}
}

// Admission is serialized with Close and checks cancellation at that boundary; admitted callbacks may finish after Close.
func TestNativeOriginKeyDeliveryAdmission(t *testing.T) {
	for _, mode := range []string{"closed", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			f := newDeviceFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "closed" {
				f.device.Close()
			} else {
				cancel()
			}
			if err := f.device.admitKeyDelivery(ctx); err == nil {
				t.Fatal("closed/cancelled delivery admitted")
			}
		})
	}
	f := newDeviceFixture(t)
	expected, issuer, wrap, sig, _ := deviceKeyFixture(t, f)
	opener, err := f.device.NewKeyOpener(issuer)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err = opener.Open(ctx, expected, wrap, sig, func([]byte) error {
		// Close is nonblocking, invalidates future admissions, and does not revoke an
		// already admitted callback (including when invoked by that callback itself).
		f.device.Close()
		cancel()
		if err := f.device.admitKeyDelivery(context.Background()); err == nil {
			t.Fatal("Close allowed new delivery admission")
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("post-admission cancellation not surfaced: %v", err)
	}
}

// Signed envelopes cannot override the born session, map digests, device identity or configured issuer.
func TestNativeOriginKeyRejectsContextAndIssuer(t *testing.T) {
	edits := map[string]func(*OriginKeyExpectation){
		"session":     func(e *OriginKeyExpectation) { e.Session.SessionID = "born-session-2" },
		"device":      func(e *OriginKeyExpectation) { e.Proof.Receipt.DeviceID = "device-2" },
		"publication": func(e *OriginKeyExpectation) { e.Proof.Intent.PublicationDigest = strings.Repeat("e", 64) },
		"binding":     func(e *OriginKeyExpectation) { e.Proof.Intent.TransportBindingDigest = strings.Repeat("e", 64) },
		"consumer":    func(e *OriginKeyExpectation) { e.ConsumerGeneration = "2" },
		"window":      func(e *OriginKeyExpectation) { e.ExpiresAt = e.Session.Window.ExpiresAt.Add(time.Second) },
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			f := newDeviceFixture(t)
			expected, issuer, wrap, sig, _ := deviceKeyFixture(t, f)
			opener, err := f.device.NewKeyOpener(issuer)
			if err != nil {
				t.Fatal(err)
			}
			edit(&expected)
			called := false
			err = opener.Open(context.Background(), expected, wrap, sig, func([]byte) error { called = true; return nil })
			if err == nil || called {
				t.Fatal("foreign context delivered CK")
			}
		})
	}
	f := newDeviceFixture(t)
	expected, issuer, wrap, sig, _ := deviceKeyFixture(t, f)
	issuer.PublicKey, _, _ = ed25519.GenerateKey(rand.Reader)
	opener, err := f.device.NewKeyOpener(issuer)
	if err != nil {
		t.Fatal(err)
	}
	if err := opener.Open(context.Background(), expected, wrap, sig, func([]byte) error { t.Fatal("foreign issuer delivered CK"); return nil }); err == nil {
		t.Fatal("issuer mismatch accepted")
	}
}
