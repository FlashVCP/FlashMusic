package vcp

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"
)

var ErrNativeDeviceUnavailable = errors.New("native device custody unavailable")
var ErrNativeDeviceRejected = errors.New("native device operation rejected")
var ErrNativeDeviceNotRegistered = errors.New("native device not registered")

// protectedDeviceStore is a native-only boundary. Implementations must protect
// all stored bytes; the portable injected implementation exists in tests only.
// No private key getter is exported to the application or renderer.
type protectedDeviceStore interface {
	Load(context.Context) ([]byte, error)
	Save(context.Context, []byte) error
}

type protectedDeviceStoreIfAbsent interface {
	SaveIfAbsent(context.Context, []byte) error
}

type OriginDeviceRealm struct {
	Origin            string `json:"origin"`
	AuthorityDomainID string `json:"authorityDomainId"`
	Environment       string `json:"environment"`
	CenterID          string `json:"centerId"`
	RegionEpoch       string `json:"regionEpoch"`
	Issuer            string `json:"issuer"`
}

type DevicePublicKeys struct {
	SigningPublicKey    string `json:"signingPublicKey"`
	EncryptionPublicKey string `json:"encryptionPublicKey"`
}

// A receipt is historical registration metadata, NEVER permanent authorization.
// Callers must obtain current registration/revocation state from trusted Station.
type DeviceReceipt struct {
	DeviceID                string `json:"deviceId"`
	AccountID               string `json:"accountId"`
	SigningPublicKey        string `json:"signingPublicKey"`
	EncryptionPublicKey     string `json:"encryptionPublicKey"`
	DeviceKeyHash           string `json:"deviceKeyHash"`
	DeviceEncryptionKeyHash string `json:"deviceEncryptionKeyHash"`
	RegistrationVersion     string `json:"registrationVersion"`
	DeviceRevocationVersion string `json:"deviceRevocationVersion"`
	State                   string `json:"state"`
	CredentialID            string `json:"credentialId,omitempty"`
}

type devicePublicRecord struct {
	Realm   OriginDeviceRealm `json:"realm"`
	Receipt DeviceReceipt     `json:"receipt"`
}

// NativeOriginDevice retains only a protected-store handle, not private keys.
// DPAPI keys are user-protected, not hardware-backed/non-exportable. Erasure of
// owned byte buffers is best effort: Go/crypto/OS internal copies are not erasable.
type NativeOriginDevice struct {
	mu     sync.Mutex
	store  protectedDeviceStore
	closed bool
	now    func() time.Time
}

type deviceMaterial struct {
	raw        []byte
	signing    ed25519.PrivateKey
	encryption []byte
	public     DevicePublicKeys
	record     devicePublicRecord
}

func (m *deviceMaterial) clear() { clear(m.signing); clear(m.encryption); clear(m.raw) }

const deviceBlobMagic = "FMDEV01\x00"

func deviceHash(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
func deviceB64(raw []byte) string  { return base64.RawURLEncoding.EncodeToString(raw) }
func deviceContext(ctx context.Context) error {
	if ctx == nil {
		return ErrNativeDeviceRejected
	}
	return ctx.Err()
}

func openOriginDevice(ctx context.Context, store protectedDeviceStore) (*NativeOriginDevice, error) {
	if err := deviceContext(ctx); err != nil {
		return nil, err
	}
	if store == nil {
		return nil, ErrNativeDeviceUnavailable
	}
	d := &NativeOriginDevice{store: store, now: time.Now}
	raw, err := store.Load(ctx)
	if errors.Is(err, os.ErrNotExist) {
		initialRecord := []byte(`{"realm":{},"receipt":{}}`)
		raw = make([]byte, len(deviceBlobMagic)+64+len(initialRecord))
		defer func() { clear(raw) }()
		copy(raw, deviceBlobMagic)
		if _, err = rand.Read(raw[len(deviceBlobMagic) : len(deviceBlobMagic)+64]); err != nil {
			return nil, ErrNativeDeviceUnavailable
		}
		copy(raw[len(deviceBlobMagic)+64:], initialRecord)
		if atomicStore, ok := store.(protectedDeviceStoreIfAbsent); ok {
			if err = atomicStore.SaveIfAbsent(ctx, raw); err != nil && !errors.Is(err, os.ErrExist) {
				return nil, ErrNativeDeviceUnavailable
			}
		} else if err = store.Save(ctx, raw); err != nil {
			return nil, ErrNativeDeviceUnavailable
		}
		// A concurrent creator may have won the no-replace publication. Always reload
		// the persisted winner before deriving an identity for this process.
		winner, loadErr := store.Load(ctx)
		if loadErr != nil {
			clear(winner)
			return nil, ErrNativeDeviceUnavailable
		}
		clear(raw)
		raw = winner
	} else {
		defer clear(raw)
		if err != nil {
			return nil, ErrNativeDeviceUnavailable
		}
	}
	if err := deviceContext(ctx); err != nil {
		return nil, err
	}
	m, err := decodeDeviceMaterial(raw)
	if err != nil {
		return nil, err
	}
	defer m.clear()
	return d, nil
}

func decodeDeviceMaterial(raw []byte) (*deviceMaterial, error) {
	if len(raw) < len(deviceBlobMagic)+66 || len(raw) > 16*1024 || !bytes.HasPrefix(raw, []byte(deviceBlobMagic)) {
		return nil, ErrNativeDeviceRejected
	}
	owned := bytes.Clone(raw)
	m := &deviceMaterial{raw: owned}
	good := false
	defer func() {
		if !good {
			m.clear()
		}
	}()
	seed := owned[len(deviceBlobMagic) : len(deviceBlobMagic)+32]
	m.signing = ed25519.NewKeyFromSeed(seed)
	m.encryption = owned[len(deviceBlobMagic)+32 : len(deviceBlobMagic)+64]
	x, err := ecdh.X25519().NewPrivateKey(m.encryption)
	if err != nil {
		return nil, ErrNativeDeviceRejected
	}
	m.public = DevicePublicKeys{SigningPublicKey: deviceB64(m.signing[32:]), EncryptionPublicKey: deviceB64(x.PublicKey().Bytes())}
	if strictStationJSON(owned[len(deviceBlobMagic)+64:], &m.record) != nil {
		return nil, ErrNativeDeviceRejected
	}
	if m.record.Receipt != (DeviceReceipt{}) && !validDeviceReceipt(m.record.Receipt, m.public) {
		return nil, ErrNativeDeviceRejected
	}
	good = true
	return m, nil
}

func (d *NativeOriginDevice) load(ctx context.Context) (*deviceMaterial, error) {
	if err := deviceContext(ctx); err != nil {
		return nil, err
	}
	if d.closed {
		return nil, ErrNativeDeviceUnavailable
	}
	raw, err := d.store.Load(ctx)
	defer clear(raw)
	if err != nil {
		return nil, ErrNativeDeviceUnavailable
	}
	m, err := decodeDeviceMaterial(raw)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		m.clear()
		return nil, err
	}
	return m, nil
}

// Close prevents any subsequent key-delivery admission. Already admitted native
// callbacks may finish; Close never waits on arbitrary callbacks and is safe to
// invoke from one. Cancellation likewise prevents admission, not callback preemption.
func (d *NativeOriginDevice) Close() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
}
func (d *NativeOriginDevice) PublicKeys(ctx context.Context) (DevicePublicKeys, error) {
	if d == nil {
		return DevicePublicKeys{}, ErrNativeDeviceUnavailable
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	m, err := d.load(ctx)
	if err != nil {
		return DevicePublicKeys{}, err
	}
	defer m.clear()
	return m.public, nil
}
func (d *NativeOriginDevice) Receipt(ctx context.Context) (OriginDeviceRealm, DeviceReceipt, error) {
	if d == nil {
		return OriginDeviceRealm{}, DeviceReceipt{}, ErrNativeDeviceUnavailable
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	m, err := d.load(ctx)
	if err != nil {
		return OriginDeviceRealm{}, DeviceReceipt{}, err
	}
	defer m.clear()
	if m.record.Receipt == (DeviceReceipt{}) {
		return OriginDeviceRealm{}, DeviceReceipt{}, ErrNativeDeviceNotRegistered
	}
	return m.record.Realm, m.record.Receipt, nil
}

func validDeviceReceipt(r DeviceReceipt, p DevicePublicKeys) bool {
	if r.State != "ACTIVE" || !originRef.MatchString(r.DeviceID) || !originRef.MatchString(r.AccountID) || !originCounter(r.RegistrationVersion, 9007199254740991, false) || !originCounter(r.DeviceRevocationVersion, 9007199254740991, true) || r.SigningPublicKey != p.SigningPublicKey || r.EncryptionPublicKey != p.EncryptionPublicKey || !originBase64(p.SigningPublicKey, 32) || !originBase64(p.EncryptionPublicKey, 32) || (r.CredentialID != "" && !originRef.MatchString(r.CredentialID)) {
		return false
	}
	ed, _ := base64.RawURLEncoding.DecodeString(p.SigningPublicKey)
	x, _ := base64.RawURLEncoding.DecodeString(p.EncryptionPublicKey)
	return r.DeviceKeyHash == deviceHash(ed) && r.DeviceEncryptionKeyHash == deviceHash(x)
}
func (d *NativeOriginDevice) saveReceipt(ctx context.Context, realm OriginDeviceRealm, receipt DeviceReceipt) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	m, err := d.load(ctx)
	if err != nil {
		return err
	}
	defer m.clear()
	return d.persistReceipt(ctx, m, realm, receipt)
}
func (d *NativeOriginDevice) persistReceipt(ctx context.Context, m *deviceMaterial, realm OriginDeviceRealm, receipt DeviceReceipt) error {
	if !validOriginDeviceRealm(realm) || !validDeviceReceipt(receipt, m.public) {
		return ErrNativeDeviceRejected
	}
	record, err := json.Marshal(devicePublicRecord{realm, receipt})
	if err != nil {
		return ErrNativeDeviceRejected
	}
	raw := make([]byte, len(deviceBlobMagic)+64+len(record))
	copy(raw, m.raw[:len(deviceBlobMagic)+64])
	copy(raw[len(deviceBlobMagic)+64:], record)
	defer clear(raw)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := d.store.Save(ctx, raw); err != nil {
		return ErrNativeDeviceUnavailable
	}
	return ctx.Err()
}
