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

func openOriginKeyMaterial(m *deviceMaterial, wrap []byte, signature string, contextRaw []byte, issuer ed25519.PublicKey, now func() time.Time) ([]byte, error) {
	defer m.clear()
	return edgemedia.OpenOriginContentKey(wrap, signature, contextRaw, m.encryption, issuer, now)
}

// admitKeyDelivery atomically checks cancellation and close before callback
// admission. Once admitted, the callback may finish after Close; Close prevents
// subsequent admissions but cannot interrupt arbitrary native callback code.
func (d *NativeOriginDevice) admitKeyDelivery(ctx context.Context) error {
	if err := deviceContext(ctx); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.admitKeyDeliveryLocked(ctx)
}

func (d *NativeOriginDevice) admitKeyDeliveryLocked(ctx context.Context) error {
	if d.closed {
		return ErrNativeDeviceUnavailable
	}
	return ctx.Err()
}

// Open is native-only and performs no fetch. Device material is cleared before
// unlocking and callback delivery; only the 16-byte CK survives this boundary.
func (o *NativeOriginKeyOpener) Open(ctx context.Context, e OriginKeyExpectation, wrap []byte, signature string, deliver func([]byte) error) error {
	if err := deviceContext(ctx); err != nil {
		return err
	}
	if o == nil || o.device == nil || deliver == nil || !validKeyExpectation(e) || len(wrap) > 16*1024 {
		return ErrNativeDeviceRejected
	}
	d := o.device
	d.mu.Lock()
	m, err := d.load(ctx)
	if err != nil {
		d.mu.Unlock()
		return err
	}
	if m.record.Receipt != e.Proof.Receipt || m.record.Realm != e.Proof.Realm {
		m.clear()
		d.mu.Unlock()
		return ErrNativeDeviceRejected
	}
	contextRaw, err := keyContext(e, o.issuer)
	if err != nil {
		m.clear()
		d.mu.Unlock()
		return ErrNativeDeviceRejected
	}
	ck, err := openOriginKeyMaterial(m, wrap, signature, contextRaw, o.issuer.PublicKey, d.now)
	m.clear()
	// Admission is the same mutex critical section as crypto and Close. A cancel
	// before this point cannot result in callback delivery; an admitted callback
	// is allowed to complete even if it calls Close or its context is cancelled.
	if err != nil || len(ck) != 16 {
		clear(ck)
		d.mu.Unlock()
		return ErrNativeDeviceRejected
	}
	if err := d.admitKeyDeliveryLocked(ctx); err != nil {
		clear(ck)
		d.mu.Unlock()
		return err
	}
	d.mu.Unlock()
	defer clear(ck)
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
