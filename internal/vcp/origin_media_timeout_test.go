package vcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"vcp/pkg/edgemedia"
	"vcp/pkg/edgemediacrypto"
)

type originMediaBudgetTransport func(*http.Request) (*http.Response, error)

// Missing caller context is rejected before reading any playback dependencies.
func TestNativeOriginMediaNilContext(t *testing.T) {
	for _, playback := range []*NativeOriginPlayback{nil, {}} {
		if _, _, _, err := playback.requestContext(nil); err == nil {
			t.Fatal("nil context accepted")
		}
	}
}

func (f originMediaBudgetTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newOriginMediaBudgetPlayback(t *testing.T, controlTimeout, mediaTimeout, lifetime time.Duration, media func(http.ResponseWriter, *http.Request, []byte), current func(http.ResponseWriter, *http.Request, int32) bool) (*NativeOriginPlayback, *atomic.Int64) {
	t.Helper()
	f := newRuntimeFixture(t)
	born := f.descriptor
	born.SessionID = "born-media-budget"
	if lifetime > 0 {
		born.Window.ExpiresAt = time.Now().Add(lifetime)
	}
	var currentCalls atomic.Int32
	control := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/origin/intent":
			runtimeJSON(w, f.descriptor)
		case "/v1/origin/challenge":
			var in struct {
				Nonce string `json:"nonce"`
			}
			if json.NewDecoder(r.Body).Decode(&in) != nil {
				t.Error("challenge input")
			}
			c := f.challenge
			c.RequestNonce, c.Intent = in.Nonce, edgemedia.OriginSessionIntent(f.expected.Intent)
			c.IssuedAt, c.ExpiresAt = f.now.Format(originTimeLayout), f.now.Add(time.Minute).Format(originTimeLayout)
			c.PrincipalExpiresAt = f.expected.Principal.ExpiresAt.Format(time.RFC3339Nano)
			aad, err := edgemedia.CanonicalOriginSessionChallenge(c)
			if err != nil {
				t.Error("challenge canonicalization")
				return
			}
			enc, ct, err := edgemediacrypto.SealMeshHPKE(f.encryption, []byte("vcp.origin.session.hpke.v1"), []byte(aad), f.secret)
			if err != nil {
				t.Error("challenge encryption")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			json.NewEncoder(w).Encode(edgemedia.OriginChallengeResponse{Challenge: c, Enc: deviceTestB64(enc), Ciphertext: deviceTestB64(ct)})
		case "/v1/origin/session":
			runtimeJSON(w, OriginSession{SessionID: born.SessionID, AssetVersion: born.AssetVersion, Profile: born.Profile, Route: born.Route, Window: born.Window})
		case "/v1/origin/sessions/born-media-budget":
			if current != nil && current(w, r, currentCalls.Add(1)) {
				return
			}
			runtimeJSON(w, born)
		case "/v1/origin/sessions/born-media-budget/release":
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Error("unexpected control route")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(control.Close)
	mediaServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer runtime-token" || r.URL.Path != "/v1/origin/playback/born-media-budget/asset-1/full/playlist" {
			t.Error("media scope changed")
		}
		media(w, r, f.playlist)
	}))
	t.Cleanup(mediaServer.Close)
	f.trust.StationOrigin, f.trust.MediaOrigin, f.trust.Realm.Origin = control.URL, mediaServer.URL, control.URL
	f.expected.Realm = f.trust.Realm
	if err := f.device.saveReceipt(context.Background(), f.trust.Realm, f.expected.Receipt); err != nil {
		t.Fatal(err)
	}
	adapter, err := NewStationAdapter(StationAdapterOptions{BaseURL: control.URL, TrustedOrigin: control.URL, HTTPClient: control.Client(), Timeout: controlTimeout})
	if err != nil {
		t.Fatal(err)
	}
	client := *mediaServer.Client()
	client.Timeout = mediaTimeout
	base := client.Transport
	budget := &atomic.Int64{}
	client.Transport = originMediaBudgetTransport(func(r *http.Request) (*http.Response, error) {
		deadline, ok := r.Context().Deadline()
		if !ok {
			t.Error("media request is unbounded")
		} else {
			budget.Store(int64(time.Until(deadline)))
		}
		return base.RoundTrip(r)
	})
	playback, err := adapter.AuthorizeOriginPlayback(context.Background(), "runtime-token", f.expected.Selector, f.device, f.trust, f.expected.Principal, f.expected.Receipt, mediaServer.URL, &client)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(playback.Invalidate)
	return playback, budget
}

func originMediaBudgetHeaders(w http.ResponseWriter, data []byte) {
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-SHA256", deviceHash(data))
}

func originMediaBudgetDelay(r *http.Request, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-r.Context().Done():
		return false
	}
}

// Media headers and bodies can exceed the short control timeout without weakening validation.
func TestNativeOriginMediaIndependentBudget(t *testing.T) {
	for _, phase := range []string{"headers", "body"} {
		t.Run(phase, func(t *testing.T) {
			p, budget := newOriginMediaBudgetPlayback(t, 200*time.Millisecond, 0, 0, func(w http.ResponseWriter, r *http.Request, data []byte) {
				originMediaBudgetHeaders(w, data)
				if phase == "body" {
					w.WriteHeader(200)
					w.(http.Flusher).Flush()
				}
				if originMediaBudgetDelay(r, 600*time.Millisecond) {
					w.Write(data)
				}
			}, nil)
			data, err := p.LoadResource(context.Background(), "playlist", "playlist")
			if err != nil || len(data.Bytes) == 0 || deviceHash(data.Bytes) != p.descriptor.PlaylistDigest {
				t.Fatalf("verified slow media rejected: %v", err)
			}
			clear(data.Bytes)
			if got := time.Duration(budget.Load()); got < 29*time.Second || got > 30*time.Second {
				t.Fatalf("media budget outside default bound: %s", got)
			}
		})
	}
}

// Caller-provided shorter media deadlines remain effective while excessive ones are capped.
func TestNativeOriginMediaExplicitBudgetBounds(t *testing.T) {
	t.Run("shorter", func(t *testing.T) {
		p, budget := newOriginMediaBudgetPlayback(t, time.Second, 100*time.Millisecond, 0, func(w http.ResponseWriter, r *http.Request, data []byte) {
			originMediaBudgetHeaders(w, data)
			if originMediaBudgetDelay(r, 400*time.Millisecond) {
				w.Write(data)
			}
		}, nil)
		data, err := p.LoadResource(context.Background(), "playlist", "playlist")
		if err == nil || len(data.Bytes) != 0 {
			t.Fatal("shorter media timeout was ignored")
		}
		if got := time.Duration(budget.Load()); got <= 0 || got > 100*time.Millisecond {
			t.Fatalf("shorter context budget changed: %s", got)
		}
	})
	t.Run("capped", func(t *testing.T) {
		p, budget := newOriginMediaBudgetPlayback(t, time.Second, time.Minute, 0, func(w http.ResponseWriter, r *http.Request, data []byte) {
			originMediaBudgetHeaders(w, data)
			w.Write(data)
		}, nil)
		data, err := p.LoadResource(context.Background(), "playlist", "playlist")
		if err != nil || len(data.Bytes) == 0 {
			t.Fatal("media fetch failed", err)
		}
		clear(data.Bytes)
		if p.mediaClient.Timeout != 30*time.Second || time.Duration(budget.Load()) > 30*time.Second || time.Duration(budget.Load()) < 29*time.Second {
			t.Fatal("media was not capped at 30 seconds")
		}
	})
}

// The wider media budget never survives parent cancellation, local invalidation or expiry.
func TestNativeOriginMediaLifetimeCancellation(t *testing.T) {
	for _, mode := range []string{"parent", "invalidate", "expiry"} {
		t.Run(mode, func(t *testing.T) {
			entered := make(chan struct{})
			lifetime := time.Duration(0)
			if mode == "expiry" {
				lifetime = 800 * time.Millisecond
			}
			p, _ := newOriginMediaBudgetPlayback(t, time.Second, 0, lifetime, func(w http.ResponseWriter, r *http.Request, data []byte) {
				originMediaBudgetHeaders(w, data)
				w.WriteHeader(200)
				w.(http.Flusher).Flush()
				close(entered)
				<-r.Context().Done()
			}, nil)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type outcome struct {
				err       error
				delivered bool
			}
			result := make(chan outcome, 1)
			go func() {
				data, err := p.LoadResource(ctx, "playlist", "playlist")
				delivered := len(data.Bytes) != 0
				clear(data.Bytes)
				result <- outcome{err, delivered}
			}()
			select {
			case <-entered:
			case <-time.After(2 * time.Second):
				t.Fatal("media did not start")
			}
			switch mode {
			case "parent":
				cancel()
			case "invalidate":
				p.Invalidate()
			}
			select {
			case result := <-result:
				if result.err == nil || result.delivered {
					t.Fatal("retired media admitted")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("media cancellation did not propagate")
			}
			if mode == "expiry" && p.lifetime.Err() == nil {
				t.Fatal("fetch ended before session expiry")
			}
		})
	}
}

// A completed download still requires the unchanged short post-download currentness check.
func TestNativeOriginMediaPostCurrentnessFence(t *testing.T) {
	for _, mode := range []string{"revoked", "slow-control"} {
		t.Run(mode, func(t *testing.T) {
			p, _ := newOriginMediaBudgetPlayback(t, 200*time.Millisecond, 0, 0, func(w http.ResponseWriter, r *http.Request, data []byte) {
				originMediaBudgetHeaders(w, data)
				w.Write(data)
			}, func(w http.ResponseWriter, r *http.Request, count int32) bool {
				if count < 3 {
					return false
				}
				if mode == "slow-control" {
					<-r.Context().Done()
					return true
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusForbidden)
				return true
			})
			data, err := p.LoadResource(context.Background(), "playlist", "playlist")
			if err == nil || !bytes.Equal(data.Bytes, nil) {
				t.Fatal("failed currentness delivered media")
			}
			if p.lifetime.Err() == nil {
				t.Fatal("failed currentness did not retire playback")
			}
		})
	}
}
