package vcp

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"vcp/pkg/edgemedia"
)

// RegisterOriginDevice uses the reviewed real device API at the already trusted
// Station HTTPS realm. principal may be a real authenticated guest audience/session;
// account login is not required. roots comes only from native trusted configuration
// (nil = system trust), never the guest/challenge response. Credentials are not saved.
func (a *StationAdapter) RegisterOriginDevice(ctx context.Context, d *NativeOriginDevice, realm OriginDeviceRealm, principal OriginDevicePrincipal, bearer, nonce string, roots *x509.CertPool) (DeviceReceipt, error) {
	var bad DeviceReceipt
	if err := deviceContext(ctx); err != nil {
		return bad, err
	}
	if a == nil || d == nil || !validOriginDeviceRealm(realm) || !originRef.MatchString(principal.AccountID) || !originRef.MatchString(principal.LoginSessionID) || !time.Now().Before(principal.ExpiresAt) || !originBase64(nonce, 32) {
		return bad, ErrNativeDeviceRejected
	}
	// Trust cannot be weakened by the generic Station HTTP test option.
	station, err := url.Parse(a.baseURL)
	if err != nil || station.Scheme != "https" {
		return bad, ErrNativeDeviceRejected
	}
	requested, err := url.Parse(realm.Origin)
	if err != nil || !strings.EqualFold(station.Host, requested.Host) || station.Scheme != requested.Scheme {
		return bad, ErrNativeDeviceRejected
	}
	normalized, err := normalizeStationField(bearer, 4096)
	if err != nil || normalized != bearer {
		return bad, ErrNativeDeviceRejected
	}
	client, err := edgemedia.NewMeshDeviceHTTPClient(a.baseURL, realm.AuthorityDomainID, realm.Environment, realm.RegionEpoch, roots)
	if err != nil {
		return bad, ErrNativeDeviceRejected
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	d.mu.Lock()
	defer d.mu.Unlock()
	m, err := d.load(ctx)
	if err != nil {
		return bad, err
	}
	defer m.clear()
	view, err := client.Register(ctx, bearer, principal.AccountID, nonce, m.encryption, m.signing)
	if ctx.Err() != nil {
		return bad, ctx.Err()
	}
	if err != nil {
		return bad, ErrNativeDeviceRejected
	}
	if !time.Now().Before(principal.ExpiresAt) {
		return bad, ErrNativeDeviceRejected
	}
	raw, err := json.Marshal(view)
	if err != nil {
		return bad, ErrNativeDeviceRejected
	}
	var receipt DeviceReceipt
	if strictStationJSON(raw, &receipt) != nil || !validDeviceReceipt(receipt, m.public) || receipt.AccountID != principal.AccountID {
		return bad, ErrNativeDeviceRejected
	}
	if err := d.persistReceipt(ctx, m, realm, receipt); err != nil {
		return bad, err
	}
	return receipt, nil
}
