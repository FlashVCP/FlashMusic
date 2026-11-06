package vcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"vcp/pkg/edgemedia"
)

type OriginDevicePrincipal struct {
	AccountID      string
	LoginSessionID string
	ExpiresAt      time.Time
}

// All fields MUST be supplied by native trusted configuration, authenticated
// principal/registration and initiated operation/intent sources, not a response
// or renderer. A receipt alone does not establish current device authorization.
type OriginProofExpectation struct {
	Realm     OriginDeviceRealm
	Principal OriginDevicePrincipal
	Receipt   DeviceReceipt
	Selector  OriginSelector
	Nonce     string
	Intent    OriginSessionIntent
}

type NativeOriginProof struct {
	device   *NativeOriginDevice
	expected OriginProofExpectation
}

var ErrOriginDeviceProofRejected = errors.New("origin device proof rejected")
var _ OriginDeviceProofProvider = (*NativeOriginProof)(nil)

func validOriginDeviceRealm(r OriginDeviceRealm) bool {
	u, err := url.Parse(r.Origin)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && (u.Path == "" || u.Path == "/") && u.Opaque == "" && u.RawPath == "" && originRef.MatchString(r.AuthorityDomainID) && (r.Environment == "production" || r.Environment == "test" || r.Environment == "development" || r.Environment == "preview") && originRef.MatchString(r.CenterID) && originCounter(r.RegionEpoch, 9007199254740991, false) && len(r.Issuer) > 0 && len(r.Issuer) <= 2048
}
func validOriginProofExpectation(e OriginProofExpectation) bool {
	if !validOriginDeviceRealm(e.Realm) || !originRef.MatchString(e.Principal.AccountID) || !originRef.MatchString(e.Principal.LoginSessionID) || e.Principal.ExpiresAt.IsZero() || !originBase64(e.Nonce, 32) || e.Receipt.AccountID != e.Principal.AccountID {
		return false
	}
	if e.Selector.DeviceID != e.Receipt.DeviceID || e.Intent.DeviceID != e.Receipt.DeviceID || e.Intent.ActionID != e.Selector.ActionID || e.Intent.OperatorID != e.Selector.OperatorID || e.Intent.CloudEpisodeID != e.Selector.EpisodeID {
		return false
	}
	for _, value := range []string{e.Selector.OperatorID, e.Selector.CloudDramaID, e.Selector.EpisodeID, e.Selector.ActionID, e.Selector.DeviceID} {
		if !originRef.MatchString(value) {
			return false
		}
	}
	if !validDeviceReceipt(e.Receipt, DevicePublicKeys{e.Receipt.SigningPublicKey, e.Receipt.EncryptionPublicKey}) {
		return false
	}
	raw, err := json.Marshal(e.Intent)
	if err != nil {
		return false
	}
	_, err = edgemedia.DecodeOriginSessionIntent(raw)
	return err == nil
}
func (d *NativeOriginDevice) NewProofProvider(expected OriginProofExpectation) (*NativeOriginProof, error) {
	if d == nil || !validOriginProofExpectation(expected) {
		return nil, ErrNativeDeviceRejected
	}
	return &NativeOriginProof{d, expected}, nil
}

func (p *NativeOriginProof) CreateOriginSessionProof(ctx context.Context, selector OriginSelector, response OriginChallengeResponse) (OriginSessionProof, error) {
	var bad OriginSessionProof
	if err := deviceContext(ctx); err != nil {
		return bad, err
	}
	if p == nil || p.device == nil || selector != p.expected.Selector {
		return bad, ErrOriginDeviceProofRejected
	}
	d := p.device
	d.mu.Lock()
	defer d.mu.Unlock()
	m, err := d.load(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return bad, ctx.Err()
		}
		return bad, ErrOriginDeviceProofRejected
	}
	defer m.clear()
	e := p.expected
	if m.record.Realm != e.Realm || m.record.Receipt != e.Receipt {
		return bad, ErrOriginDeviceProofRejected
	}
	now := d.now().UTC()
	if !validOriginChallenge(response, selector, e.Nonce, now) {
		return bad, ErrOriginDeviceProofRejected
	}
	raw, err := json.Marshal(response)
	if err != nil {
		return bad, ErrOriginDeviceProofRejected
	}
	defer clear(raw)
	shared, err := edgemedia.DecodeOriginChallengeResponse(raw)
	if err != nil {
		return bad, ErrOriginDeviceProofRejected
	}
	intentRaw, _ := json.Marshal(e.Intent)
	intent, err := edgemedia.DecodeOriginSessionIntent(intentRaw)
	if err != nil {
		return bad, ErrOriginDeviceProofRejected
	}
	c := shared.Challenge
	// Validate every independently known binding BEFORE using the server-issued
	// challenge ID/times. Do not assign expected = response wholesale.
	if c.AuthorityDomainID != e.Realm.AuthorityDomainID || c.Environment != e.Realm.Environment || c.CenterID != e.Realm.CenterID || c.RegionEpoch != e.Realm.RegionEpoch || c.Issuer != e.Realm.Issuer || c.AccountID != e.Principal.AccountID || c.LoginSessionID != e.Principal.LoginSessionID || c.PrincipalExpiresAt != e.Principal.ExpiresAt.UTC().Format(time.RFC3339Nano) || c.DeviceID != e.Receipt.DeviceID || c.RegistrationVersion != e.Receipt.RegistrationVersion || c.DeviceRevocationVersion != e.Receipt.DeviceRevocationVersion || c.DeviceKeyHash != e.Receipt.DeviceKeyHash || c.DeviceEncryptionKeyHash != e.Receipt.DeviceEncryptionKeyHash || c.RequestNonce != e.Nonce || c.Intent != intent {
		return bad, ErrOriginDeviceProofRejected
	}
	expected := edgemedia.OriginSessionChallenge{Protocol: edgemedia.OriginSessionProtocol, AuthorityDomainID: e.Realm.AuthorityDomainID, Environment: e.Realm.Environment, CenterID: e.Realm.CenterID, RegionEpoch: e.Realm.RegionEpoch, ChallengeID: c.ChallengeID, RequestNonce: e.Nonce, Issuer: e.Realm.Issuer, LoginSessionID: e.Principal.LoginSessionID, AccountID: e.Principal.AccountID, PrincipalExpiresAt: e.Principal.ExpiresAt.UTC().Format(time.RFC3339Nano), DeviceID: e.Receipt.DeviceID, RegistrationVersion: e.Receipt.RegistrationVersion, DeviceRevocationVersion: e.Receipt.DeviceRevocationVersion, DeviceKeyHash: e.Receipt.DeviceKeyHash, DeviceEncryptionKeyHash: e.Receipt.DeviceEncryptionKeyHash, Intent: intent, IssuedAt: c.IssuedAt, ExpiresAt: c.ExpiresAt}
	if err := ctx.Err(); err != nil {
		return bad, err
	}
	proof, err := edgemedia.CreateOriginSessionProof(shared, expected, m.encryption, m.signing, d.now)
	if err != nil {
		return bad, ErrOriginDeviceProofRejected
	}
	if err := ctx.Err(); err != nil {
		return bad, err
	}
	if !validOriginChallenge(response, selector, e.Nonce, d.now().UTC()) {
		return bad, ErrOriginDeviceProofRejected
	}
	return OriginSessionProof(proof), nil
}
