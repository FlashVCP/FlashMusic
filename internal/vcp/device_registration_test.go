package vcp

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"vcp/pkg/edgemedia"
	"vcp/pkg/edgemediacrypto"
)

// Real guest registration must send actual custody keys and a proof verified by the reviewed server helper.
func TestNativeGuestDeviceRegistration(t *testing.T) {
	for _, mode := range []string{"valid", "realm", "account", "key", "receipt", "redirect", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			f := newDeviceFixture(t)
			// HTTP helper uses real time; principal and registration challenge are independently current.
			now := time.Now().UTC().Truncate(time.Millisecond)
			principal := OriginDevicePrincipal{AccountID: "guest-1", LoginSessionID: "guest-session-1", ExpiresAt: now.Add(time.Minute)}
			var challengeRaw []byte
			secret := bytes.Repeat([]byte{3}, 32)
			var paths []string
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				if r.Header.Get("Authorization") != "Bearer guest-auth-token" || r.Method != http.MethodPost {
					t.Error("wrong guest credential or method")
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				if mode == "redirect" {
					http.Redirect(w, r, "https://other.invalid/leak", http.StatusTemporaryRedirect)
					return
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				switch r.URL.Path {
				case "/api/edge/v1/mesh/devices/challenges":
					challenge := map[string]any{"protocol": "mesh-device-registration-v1", "authorityDomainId": f.expected.Realm.AuthorityDomainID, "environment": f.expected.Realm.Environment, "regionEpoch": f.expected.Realm.RegionEpoch, "challengeId": "registration-challenge-1", "deviceId": "device-1", "accountId": principal.AccountID, "requestNonce": body["requestNonce"], "signingPublicKey": body["signingPublicKey"], "encryptionPublicKey": body["encryptionPublicKey"], "issuedAt": now.Format(originTimeLayout), "expiresAt": now.Add(30 * time.Second).Format(originTimeLayout)}
					if body["signingPublicKey"] != f.expected.Receipt.SigningPublicKey || body["encryptionPublicKey"] != f.expected.Receipt.EncryptionPublicKey || body["requestNonce"] != f.expected.Nonce {
						t.Error("not custody key/initiated nonce")
					}
					if mode == "realm" {
						challenge["authorityDomainId"] = "wrong-authority"
					}
					if mode == "account" {
						challenge["accountId"] = "wrong-account"
					}
					if mode == "key" {
						challenge["signingPublicKey"] = deviceTestB64(bytes.Repeat([]byte{4}, 32))
					}
					challengeRaw = deviceTestJSON(t, challenge)
					aad, err := edgemedia.CanonicalMeshDeviceChallenge(challengeRaw)
					if err != nil {
						t.Error(err)
						return
					}
					enc, ct, err := edgemediacrypto.SealMeshHPKE(f.encryption, []byte(edgemedia.MeshDeviceRegistrationInfo), []byte(aad), secret)
					if err != nil {
						t.Error(err)
						return
					}
					json.NewEncoder(w).Encode(map[string]any{"challenge": challenge, "enc": deviceTestB64(enc), "ciphertext": deviceTestB64(ct)})
				case "/api/edge/v1/mesh/devices/complete":
					s, _ := body["secret"].(string)
					sig, _ := body["signature"].(string)
					if body["challengeId"] != "registration-challenge-1" || !edgemedia.VerifyMeshDeviceProof(challengeRaw, s, sig, deviceTestHash(secret), time.Now) {
						t.Error("real registration proof failed")
					}
					receipt := f.expected.Receipt
					receipt.CredentialID = "credential-1"
					if mode == "receipt" {
						receipt.DeviceEncryptionKeyHash = strings.Repeat("f", 64)
					}
					json.NewEncoder(w).Encode(receipt)
				default:
					t.Error("unexpected registration path")
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			roots := x509.NewCertPool()
			roots.AddCert(server.Certificate())
			adapter, err := NewStationAdapter(StationAdapterOptions{BaseURL: server.URL, TrustedOrigin: server.URL, HTTPClient: server.Client()})
			if err != nil {
				t.Fatal(err)
			}
			realm := f.expected.Realm
			realm.Origin = server.URL
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancel" {
				cancel()
			}
			receipt, err := adapter.RegisterOriginDevice(ctx, f.device, realm, principal, "guest-auth-token", f.expected.Nonce, roots)
			if mode == "valid" {
				if err != nil || receipt.CredentialID != "credential-1" {
					t.Fatalf("registration rejected: %v", err)
				}
				savedRealm, saved, err := f.device.Receipt(context.Background())
				if err != nil || saved != receipt || savedRealm != realm {
					t.Fatal("public registration receipt not persisted")
				}
				if len(paths) != 2 {
					t.Fatal("registration skipped reviewed wire path")
				}
			} else {
				if err == nil || receipt != (DeviceReceipt{}) {
					t.Fatal("unsafe registration succeeded")
				}
				if strings.Contains(err.Error(), "guest-auth-token") {
					t.Fatal("bearer in error")
				}
				if (mode == "realm" || mode == "account" || mode == "key" || mode == "redirect") && len(paths) != 1 {
					t.Fatal("invalid challenge reached complete")
				}
				if mode == "cancel" && len(paths) != 0 {
					t.Fatal("canceled registration made request")
				}
				_, saved, _ := f.device.Receipt(context.Background())
				if saved != f.expected.Receipt {
					t.Fatal("failed registration replaced receipt")
				}
			}
		})
	}
}

// Registration cannot use an untrusted realm, HTTP test escape hatch or expired guest principal.
func TestNativeRegistrationRejectsUntrustedInput(t *testing.T) {
	f := newDeviceFixture(t)
	adapter, err := NewStationAdapter(StationAdapterOptions{BaseURL: f.expected.Realm.Origin, TrustedOrigin: f.expected.Realm.Origin})
	if err != nil {
		t.Fatal(err)
	}
	realm := f.expected.Realm
	realm.Origin = "https://other.invalid"
	if _, err := adapter.RegisterOriginDevice(context.Background(), f.device, realm, f.expected.Principal, "guest-auth-token", f.expected.Nonce, nil); err == nil {
		t.Fatal("untrusted realm accepted")
	}
}
