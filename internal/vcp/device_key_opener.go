package vcp

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"time"

	"vcp/pkg/edgemedia"
)

type OriginKeyIssuer struct {
	IssuerID     string
	SigningKeyID string
	PublicKey    ed25519.PublicKey
}

// Expected facts must originate in the native authenticated born session and
// verified map/publication, not the key envelope or renderer. The later playback
// controller must check current session/generation/revocation before every call.
type OriginKeyExpectation struct {
	Proof              OriginProofExpectation
	Session            OriginSession
	IntentFingerprint  string
	ConsumerID         string
	ConsumerGeneration string
	IssuedAt           time.Time
	ExpiresAt          time.Time
}
type NativeOriginKeyOpener struct {
	device *NativeOriginDevice
	issuer OriginKeyIssuer
}

func (d *NativeOriginDevice) NewKeyOpener(issuer OriginKeyIssuer) (*NativeOriginKeyOpener, error) {
	if d == nil || !originRef.MatchString(issuer.IssuerID) || !originRef.MatchString(issuer.SigningKeyID) || edgemedia.ValidateOriginSessionSigningKey(issuer.PublicKey) != nil {
		return nil, ErrNativeDeviceRejected
	}
	issuer.PublicKey = ed25519.PublicKey(bytes.Clone(issuer.PublicKey))
	return &NativeOriginKeyOpener{d, issuer}, nil
}

// Open is native-only and performs no fetch. CK is delivered once to an internal
// bridge callback, never a public URL/renderer key getter. Owned CK is cleared
// after callback completion/error/panic. The callback MUST NOT retain/copy it to
// storage, logs or public UI. Go/crypto backend copies cannot be guaranteed wiped.
func (o *NativeOriginKeyOpener) Open(ctx context.Context, e OriginKeyExpectation, wrap []byte, signature string, deliver func([]byte) error) error {
	if err := deviceContext(ctx); err != nil {
		return err
	}
	if o == nil || o.device == nil || deliver == nil || !validKeyExpectation(e) || len(wrap) > 16*1024 {
		return ErrNativeDeviceRejected
	}
	d := o.device
	// Do not run the bridge callback under the custody mutex.
	d.mu.Lock()
	m, err := d.load(ctx)
	if err != nil {
		d.mu.Unlock()
		return err
	}
	defer m.clear()
	if m.record.Receipt != e.Proof.Receipt || m.record.Realm != e.Proof.Realm {
		d.mu.Unlock()
		return ErrNativeDeviceRejected
	}
	contextRaw, err := keyContext(e, o.issuer)
	if err != nil {
		d.mu.Unlock()
		return ErrNativeDeviceRejected
	}
	ck, err := edgemedia.OpenOriginContentKey(wrap, signature, contextRaw, m.encryption, o.issuer.PublicKey, d.now)
	d.mu.Unlock()
	defer clear(ck)
	if err != nil || len(ck) != 16 {
		return ErrNativeDeviceRejected
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A concurrent close invalidates delivery; the callback itself remains a
	// trusted native currentness boundary, not an authorization source.
	d.mu.Lock()
	closed := d.closed
	d.mu.Unlock()
	if closed {
		return ErrNativeDeviceUnavailable
	}
	if err := deliver(ck); err != nil {
		return ErrNativeDeviceRejected
	}
	return ctx.Err()
}
func validKeyExpectation(e OriginKeyExpectation) bool {
	if !validOriginProofExpectation(e.Proof) || e.Session.Route != "origin" || !originRef.MatchString(e.Session.SessionID) || e.Session.AssetVersion != e.Proof.Intent.AssetVersion || e.Session.Profile != e.Proof.Intent.Profile || !e.Session.Window.StartsAt.Before(e.Session.Window.ExpiresAt) || !e.IssuedAt.Before(e.ExpiresAt) || e.IssuedAt.Before(e.Session.Window.StartsAt) || e.ExpiresAt.After(e.Session.Window.ExpiresAt) || e.ExpiresAt.After(e.Proof.Principal.ExpiresAt) || !originDigest.MatchString(e.IntentFingerprint) || !originRef.MatchString(e.ConsumerID) || !originCounter(e.ConsumerGeneration, 9007199254740991, false) {
		return false
	}
	start, a := originTime(e.Proof.Intent.StartsAt)
	end, b := originTime(e.Proof.Intent.ExpiresAt)
	return a && b && !e.Session.Window.StartsAt.Before(start) && !e.Session.Window.ExpiresAt.After(end) && e.IssuedAt.Equal(e.IssuedAt.Truncate(time.Millisecond)) && e.ExpiresAt.Equal(e.ExpiresAt.Truncate(time.Millisecond))
}
func keyContext(e OriginKeyExpectation, issuer OriginKeyIssuer) ([]byte, error) {
	r, i, a := e.Proof.Receipt, e.Proof.Intent, e.Proof.Realm
	return json.Marshal(map[string]any{"protocol": edgemedia.OriginKeyWrapProtocol, "suite": edgemedia.OriginKeyWrapSuite, "issuerId": issuer.IssuerID, "signingKeyId": issuer.SigningKeyID, "authorityDomainId": a.AuthorityDomainID, "environment": a.Environment, "regionEpoch": a.RegionEpoch, "originSessionId": e.Session.SessionID, "intentFingerprint": e.IntentFingerprint, "mediaId": i.MediaID, "assetVersion": i.AssetVersion, "renditionId": i.RenditionID, "profile": i.Profile, "codec": i.Codec, "contentKeyId": i.ContentKeyID, "keyVersion": i.KeyVersion, "entitlementDigest": i.EntitlementDigest, "publicationDigest": i.PublicationDigest, "transportBindingDigest": i.TransportBindingDigest, "deviceId": r.DeviceID, "deviceKeyHash": r.DeviceKeyHash, "deviceEncryptionKeyHash": r.DeviceEncryptionKeyHash, "registrationVersion": r.RegistrationVersion, "deviceRevocationVersion": r.DeviceRevocationVersion, "consumerId": e.ConsumerID, "consumerGeneration": e.ConsumerGeneration, "issuedAt": e.IssuedAt.UTC().Format(originTimeLayout), "expiresAt": e.ExpiresAt.UTC().Format(originTimeLayout)})
}
