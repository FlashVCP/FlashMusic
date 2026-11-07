//go:build windows

package app

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows/registry"
	"netease-music-mygo/internal/vcp"
)

func stationOriginTrustFixture(t *testing.T, label string) string {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	issuer := func(name string) map[string]string {
		return map[string]string{"issuerId": name, "signingKeyId": name + "-sign", "publicKey": base64.RawURLEncoding.EncodeToString(public)}
	}
	wire := map[string]any{"stationOrigin": vcp.OriginStationOrigin, "mediaOrigin": vcp.OriginMediaOrigin,
		"realm":        map[string]string{"authorityDomainId": label, "environment": "test", "centerId": "test-center", "regionEpoch": "1", "issuer": label + "-guest"},
		"sourceIssuer": issuer(label + "-source"), "keyIssuer": issuer(label + "-key")}
	raw, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "public-trust.json")
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A launcher with a stale environment must use the user's registered pins, while explicit process settings keep precedence.
func TestStationOriginNativeConfigWindowsUserEnvironment(t *testing.T) {
	const name = "FLASHMUSIC_ORIGIN_TRUST_FILE"
	registered, process := stationOriginTrustFixture(t, "registered"), stationOriginTrustFixture(t, "process")
	malformed := filepath.Join(t.TempDir(), "invalid-trust.json")
	if err := os.WriteFile(malformed, []byte(`{"stationOrigin":"https://other.invalid"}`), 0600); err != nil {
		t.Fatal(err)
	}
	previousPath, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		t.Fatal(err)
	}
	profile := t.TempDir()
	mygo.App.SetPath(mygo.PathUserData, profile)
	t.Cleanup(func() { mygo.App.SetPath(mygo.PathUserData, previousPath) })
	read := stationOriginReadUserTrustFile
	t.Cleanup(func() { stationOriginReadUserTrustFile = read })
	for _, test := range []struct {
		name, processValue, registeredValue, expectedPath string
		processPresent                                    bool
		kind                                              uint32
		readErr                                           error
	}{
		{name: "absent-registered", registeredValue: registered, kind: registry.SZ, expectedPath: registered},
		{name: "explicit-process", processPresent: true, processValue: process, registeredValue: registered, kind: registry.SZ, expectedPath: process},
		{name: "explicit-empty", processPresent: true, registeredValue: registered, kind: registry.SZ},
		{name: "explicit-invalid-no-fallback", processPresent: true, processValue: filepath.Join(t.TempDir(), "missing.json"), registeredValue: registered, kind: registry.SZ},
		{name: "missing-registration", readErr: registry.ErrNotExist},
		{name: "missing-registered-file", registeredValue: filepath.Join(t.TempDir(), "missing.json"), kind: registry.SZ},
		{name: "malformed-registration-type", registeredValue: registered, kind: registry.DWORD},
		{name: "malformed-registered-trust", registeredValue: malformed, kind: registry.SZ},
		{name: "empty-registration", kind: registry.SZ},
		{name: "expand-registration", registeredValue: "%FLASHMUSIC_TEST_TRUST_DIRECTORY%/public-trust.json", kind: registry.EXPAND_SZ, expectedPath: registered},
		{name: "malformed-expand-registration", registeredValue: "invalid\x00path", kind: registry.EXPAND_SZ},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv(name, test.processValue)
			if !test.processPresent {
				if err := os.Unsetenv(name); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("FLASHMUSIC_TEST_TRUST_DIRECTORY", filepath.Dir(registered))
			calls := 0
			stationOriginReadUserTrustFile = func() (string, uint32, error) {
				calls++
				return test.registeredValue, test.kind, test.readErr
			}
			config, err := stationOriginNativeConfig()
			if test.expectedPath == "" {
				if err == nil || !reflect.DeepEqual(config, stationOriginConfig{}) {
					t.Fatal("missing or invalid trust returned native configuration")
				}
			} else {
				expected, loadErr := vcp.LoadOriginPlaybackTrust(test.expectedPath)
				if loadErr != nil || err != nil || !reflect.DeepEqual(config.trust, expected) || config.deviceDir != filepath.Join(profile, "FlashMusic", "origin-devices") || config.mediaClient == nil || config.roots != nil {
					t.Fatal("factory did not load the selected strict deployment trust", err, loadErr)
				}
			}
			wantedCalls := 1
			if test.processPresent {
				wantedCalls = 0
			}
			if calls != wantedCalls {
				t.Fatalf("registered environment reads=%d want=%d", calls, wantedCalls)
			}
		})
	}
}
