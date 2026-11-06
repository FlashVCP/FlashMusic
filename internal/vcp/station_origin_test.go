package vcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func originTestSelector() OriginSelector {
	return OriginSelector{OperatorID: "operator-1", CloudDramaID: "drama-1", EpisodeID: "episode-1", ActionID: "action-1", DeviceID: "device-1"}
}

// This complete wire fixture follows VCP pkg/edgemedia/origin_session_proof.go,
// independently of the client DTO. contentKeyId is an identifier, never raw CK.
func originTestChallenge(now time.Time) string {
	date := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
	return fmt.Sprintf(`{"challenge":{"protocol":"vcp-origin-session-proof-v1","authorityDomainId":"authority-1","environment":"production","centerId":"center-1","regionEpoch":"1","challengeId":"challenge-1","requestNonce":%q,"issuer":"issuer-1","loginSessionId":"login-1","accountId":"account-1","principalExpiresAt":%q,"deviceId":"device-1","registrationVersion":"1","deviceRevocationVersion":"0","deviceKeyHash":%q,"deviceEncryptionKeyHash":%q,"intent":{"route":"origin","actionId":"action-1","sessionId":"session-1","operatorId":"operator-1","cloudEpisodeId":"episode-1","mediaId":"media-1","assetVersion":"asset-1","renditionId":"asset-1/full","profile":"full","codec":"h264","deviceId":"device-1","sourceVersion":"source-1","policyVersion":"policy-1","contentKeyId":"key-id-1","keyVersion":"1","entitlementRef":"entitlement-1","entitlementVersion":"0","revocationVersion":"0","entitlementDigest":%q,"publicationDigest":%q,"transportBindingDigest":%q,"startsAt":%q,"expiresAt":%q},"issuedAt":%q,"expiresAt":%q},"enc":%q,"ciphertext":%q}`,
		strings.Repeat("A", 43), now.Add(time.Hour).UTC().Format(time.RFC3339Nano), strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64), strings.Repeat("e", 64), date(now.Add(-time.Minute)), date(now.Add(10*time.Minute)), date(now.Add(-time.Second)), date(now.Add(time.Minute)), strings.Repeat("A", 43), base64.RawURLEncoding.EncodeToString(make([]byte, 48)))
}

func originTestSession(now time.Time) string {
	return fmt.Sprintf(`{"code":0,"message":"OK","data":{"sessionId":"born-session-2","window":{"startsAt":%q,"expiresAt":%q},"assetVersion":"asset-1","profile":"full","route":"origin"}}`, now.Add(-time.Second).UTC().Format(time.RFC3339Nano), now.Add(30*time.Second).UTC().Format(time.RFC3339Nano))
}

func originTestAdapter(t *testing.T, handler http.HandlerFunc) *StationAdapter {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	a, err := NewStationAdapter(StationAdapterOptions{BaseURL: server.URL, TrustedOrigin: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func originTestReply(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, body)
}

type originTestProofProvider func(context.Context, OriginSelector, OriginChallengeResponse) (OriginSessionProof, error)

func (f originTestProofProvider) CreateOriginSessionProof(ctx context.Context, selector OriginSelector, challenge OriginChallengeResponse) (OriginSessionProof, error) {
	return f(ctx, selector, challenge)
}
func originTestProof() OriginSessionProof {
	return OriginSessionProof{ChallengeID: "challenge-1", Secret: strings.Repeat("A", 43), Signature: base64.RawURLEncoding.EncodeToString(make([]byte, 64))}
}
func originTestProvider() OriginDeviceProofProvider {
	return originTestProofProvider(func(context.Context, OriginSelector, OriginChallengeResponse) (OriginSessionProof, error) {
		return originTestProof(), nil
	})
}

// Sending intent/material fields instead of selectors or enveloping the raw challenge breaks this flow.
func TestStationOriginSelectorChallengeAndBirth(t *testing.T) {
	now := time.Now().UTC()
	selector := originTestSelector()
	token := "memory-only-auth-token"
	calls := 0
	a := originTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodPost || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("X-VCP-Operator-ID") != "operator-1" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("request lost trusted target/authentication or put credentials in URL")
		}
		raw, _ := io.ReadAll(r.Body)
		var got map[string]any
		if json.Unmarshal(raw, &got) != nil {
			t.Error("invalid JSON body")
		}
		var want map[string]any
		switch r.URL.Path {
		case "/v1/origin/challenge":
			json.Unmarshal([]byte(`{"selector":{"operatorId":"operator-1","cloudDramaId":"drama-1","episodeId":"episode-1","actionId":"action-1","deviceId":"device-1"},"nonce":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}`), &want)
			originTestReply(w, originTestChallenge(now))
		case "/v1/origin/session":
			json.Unmarshal([]byte(`{"selector":{"operatorId":"operator-1","cloudDramaId":"drama-1","episodeId":"episode-1","actionId":"action-1","deviceId":"device-1"},"challengeId":"challenge-1","proof":{"challengeId":"challenge-1","secret":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","signature":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}}`), &want)
			originTestReply(w, originTestSession(now))
		default:
			t.Error("unexpected route")
		}
		if !reflect.DeepEqual(got, want) {
			t.Error("wire body was not selector-only plus nonce/proof")
		}
	})
	challenge, err := a.BeginOrigin(context.Background(), token, selector, strings.Repeat("A", 43))
	if err != nil || challenge == nil || challenge.Challenge.Intent.ContentKeyID != "key-id-1" {
		t.Fatalf("valid contentKeyId challenge rejected: %v", err)
	}
	provider := originTestProofProvider(func(ctx context.Context, got OriginSelector, response OriginChallengeResponse) (OriginSessionProof, error) {
		if ctx.Err() != nil || got != selector || response.Challenge.ChallengeID != "challenge-1" {
			t.Error("proof provider lost initiated operation")
		}
		return originTestProof(), nil
	})
	session, err := a.CreateOriginSession(context.Background(), token, selector, *challenge, provider)
	if err != nil || session == nil || session.SessionID != "born-session-2" || session.Route != "origin" {
		t.Fatalf("session birth: %v", err)
	}
	if calls != 2 {
		t.Fatal("unexpected retry or request", calls)
	}
}

// Missing key IDs, invalid bindings, wire ambiguity and remote secrets must never be returned as a challenge.
func TestStationOriginChallengeRejectsUnsafeResponses(t *testing.T) {
	now := time.Now().UTC()
	valid := originTestChallenge(now)
	for name, body := range map[string]string{
		"missing-key":      strings.Replace(valid, `"contentKeyId":"key-id-1",`, "", 1),
		"null-key":         strings.Replace(valid, `"contentKeyId":"key-id-1"`, `"contentKeyId":null`, 1),
		"missing-codec":    strings.Replace(valid, `"codec":"h264",`, "", 1),
		"null-codec":       strings.Replace(valid, `"codec":"h264"`, `"codec":null`, 1),
		"missing-profile":  strings.Replace(valid, `"profile":"full",`, "", 1),
		"null-profile":     strings.Replace(valid, `"profile":"full"`, `"profile":null`, 1),
		"raw-key":          strings.Replace(valid, `"contentKeyId":"key-id-1"`, `"contentKeyId":"key-id-1","ck":"REMOTE_SECRET"`, 1),
		"duplicate":        strings.Replace(valid, `"contentKeyId":"key-id-1"`, `"contentKeyId":"wrong","contentKeyId":"key-id-1"`, 1),
		"alias":            strings.Replace(valid, `"contentKeyId"`, `"ContentKeyId"`, 1),
		"trailing":         valid + `{}`,
		"envelope":         `{"code":0,"data":` + valid + `}`,
		"operator":         strings.Replace(valid, `"operatorId":"operator-1"`, `"operatorId":"other"`, 1),
		"episode":          strings.Replace(valid, `"cloudEpisodeId":"episode-1"`, `"cloudEpisodeId":"other"`, 1),
		"action":           strings.Replace(valid, `"actionId":"action-1"`, `"actionId":"other"`, 1),
		"device":           strings.Replace(valid, `"deviceId":"device-1"`, `"deviceId":"other"`, 1),
		"nonce":            strings.Replace(valid, `"requestNonce":"`+strings.Repeat("A", 43)+`"`, `"requestNonce":"`+strings.Repeat("B", 42)+`A"`, 1),
		"expired":          originTestChallenge(now.Add(-time.Hour)),
		"future":           originTestChallenge(now.Add(time.Hour)),
		"protocol":         strings.Replace(valid, "vcp-origin-session-proof-v1", "mesh-session-proof-v1", 1),
		"rendition":        strings.Replace(valid, "asset-1/full", "asset-2/full", 1),
		"digest":           strings.Replace(valid, strings.Repeat("c", 64), "bad", 1),
		"key-version":      strings.Replace(valid, `"keyVersion":"1"`, `"keyVersion":"0"`, 1),
		"counter-overflow": strings.Replace(valid, `"regionEpoch":"1"`, `"regionEpoch":"9223372036854775808"`, 1),
		"ciphertext":       strings.Replace(valid, `"ciphertext":"`+base64.RawURLEncoding.EncodeToString(make([]byte, 48))+`"`, `"ciphertext":"bad"`, 1),
		"null":             `null`,
		"oversized":        valid + strings.Repeat(" ", 16*1024),
	} {
		t.Run(name, func(t *testing.T) {
			a := originTestAdapter(t, func(w http.ResponseWriter, r *http.Request) { originTestReply(w, body) })
			got, err := a.BeginOrigin(context.Background(), "auth-token", originTestSelector(), strings.Repeat("A", 43))
			if err == nil || got != nil {
				t.Fatal("unsafe challenge accepted")
			}
			if strings.Contains(err.Error(), "REMOTE_SECRET") {
				t.Fatal("remote secret leaked in error")
			}
		})
	}
}

// HTTP errors/redirects and unsafe response headers fail on both routes with no followup or credential forwarding.
func TestStationOriginTransportFailClosed(t *testing.T) {
	for _, birth := range []bool{false, true} {
		for _, mode := range []string{"redirect", "unauthorized", "unavailable", "partial", "cache", "cache-duplicate", "media", "media-duplicate", "range"} {
			t.Run(fmt.Sprint(birth)+"/"+mode, func(t *testing.T) {
				var calls atomic.Int32
				now := time.Now().UTC()
				a := originTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					w.Header().Set("Content-Type", "application/json")
					w.Header().Set("Cache-Control", "no-store")
					status := 200
					switch mode {
					case "redirect":
						w.Header().Set("Location", "/credential-leak")
						status = 307
					case "unauthorized":
						status = 401
					case "unavailable":
						status = 503
					case "partial":
						status = 206
					case "cache":
						w.Header().Del("Cache-Control")
					case "cache-duplicate":
						w.Header().Add("Cache-Control", "public")
					case "media":
						w.Header().Set("Content-Type", "text/plain")
					case "media-duplicate":
						w.Header().Add("Content-Type", "text/plain")
					case "range":
						w.Header().Set("Content-Range", "")
					}
					w.WriteHeader(status)
					if birth {
						io.WriteString(w, originTestSession(now))
					} else {
						io.WriteString(w, originTestChallenge(now))
					}
				})
				var err error
				if birth {
					var challenge OriginChallengeResponse
					json.Unmarshal([]byte(originTestChallenge(now)), &challenge)
					got, e := a.CreateOriginSession(context.Background(), "auth-token", originTestSelector(), challenge, originTestProvider())
					err = e
					if got != nil {
						t.Fatal("partial session escaped")
					}
				} else {
					got, e := a.BeginOrigin(context.Background(), "auth-token", originTestSelector(), strings.Repeat("A", 43))
					err = e
					if got != nil {
						t.Fatal("partial challenge escaped")
					}
				}
				if err == nil || calls.Load() != 1 {
					t.Fatal("request did not fail closed without redirects/retries", err, calls.Load())
				}
			})
		}
	}
}

// Absent/typed-nil device providers, rejected proofs and canceled/invalid input must cause zero HTTP requests.
func TestStationOriginProofAndInputFailClosed(t *testing.T) {
	var calls atomic.Int32
	a := originTestAdapter(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(500) })
	var challenge OriginChallengeResponse
	json.Unmarshal([]byte(originTestChallenge(time.Now().UTC())), &challenge)
	var typedNil originTestProofProvider
	for _, provider := range []OriginDeviceProofProvider{nil, typedNil} {
		got, err := a.CreateOriginSession(context.Background(), "auth-token", originTestSelector(), challenge, provider)
		if !errors.Is(err, ErrOriginDeviceProofUnavailable) || got != nil {
			t.Fatal("missing provider did not fail closed", err)
		}
	}
	for _, mode := range []string{"error", "wrong-id", "no-secret", "no-signature", "cancel"} {
		ctx, cancel := context.WithCancel(context.Background())
		provider := originTestProofProvider(func(context.Context, OriginSelector, OriginChallengeResponse) (OriginSessionProof, error) {
			p := originTestProof()
			switch mode {
			case "error":
				return p, errors.New("PROVIDER_PRIVATE_SECRET")
			case "wrong-id":
				p.ChallengeID = "wrong"
			case "no-secret":
				p.Secret = ""
			case "no-signature":
				p.Signature = ""
			case "cancel":
				cancel()
			}
			return p, nil
		})
		got, err := a.CreateOriginSession(ctx, "auth-token", originTestSelector(), challenge, provider)
		cancel()
		if err == nil || got != nil || strings.Contains(err.Error(), "PROVIDER_PRIVATE_SECRET") {
			t.Fatal("unsafe proof or provider error exposed")
		}
	}
	for _, mode := range []string{"context", "token", "nonce", "selector", "insecure", "nil-adapter"} {
		ctx, cancel := context.WithCancel(context.Background())
		client, token, selector, nonce := a, "auth-token", originTestSelector(), strings.Repeat("A", 43)
		switch mode {
		case "context":
			cancel()
		case "token":
			token = "bad\nheader"
		case "nonce":
			nonce = "bad"
		case "selector":
			selector.DeviceID = ""
		case "nil-adapter":
			client = nil
		case "insecure":
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
			defer server.Close()
			client, _ = NewStationAdapter(StationAdapterOptions{BaseURL: server.URL, TrustedOrigin: server.URL, HTTPClient: server.Client(), AllowInsecureLocalhostForTests: true})
		}
		got, err := client.BeginOrigin(ctx, token, selector, nonce)
		cancel()
		if err == nil || got != nil {
			t.Fatal("invalid input accepted", mode)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("invalid input fetched", calls.Load())
	}
}

// Born sessions use a fresh opaque ID and retain asset/profile and a current authority-bounded window.
func TestStationOriginSessionRejectsUnsafeResponses(t *testing.T) {
	now := time.Now().UTC()
	valid := originTestSession(now)
	for name, body := range map[string]string{
		"session":           strings.Replace(valid, `"sessionId":"born-session-2"`, `"sessionId":"../unsafe"`, 1),
		"outside-challenge": strings.Replace(valid, now.Add(30*time.Second).UTC().Format(time.RFC3339Nano), now.Add(2*time.Minute).UTC().Format(time.RFC3339Nano), 1),
		"outside-principal": valid,
		"asset":             strings.Replace(valid, `"assetVersion":"asset-1"`, `"assetVersion":"other"`, 1),
		"profile":           strings.Replace(valid, `"profile":"full"`, `"profile":"preview"`, 1),
		"route":             strings.Replace(valid, `"route":"origin"`, `"route":"mesh"`, 1),
		"url":               strings.Replace(valid, `"route":"origin"`, `"route":"origin","playbackUrl":"REMOTE_SECRET"`, 1),
		"key":               strings.Replace(valid, `"route":"origin"`, `"route":"origin","ck":"REMOTE_SECRET"`, 1),
		"duplicate":         strings.Replace(valid, `"sessionId":"born-session-2"`, `"sessionId":"other","sessionId":"born-session-2"`, 1),
		"null-start":        strings.Replace(valid, `"startsAt":"`+now.Add(-time.Second).UTC().Format(time.RFC3339Nano)+`"`, `"startsAt":null`, 1),
		"expired":           originTestSession(now.Add(-time.Hour)),
		"future":            originTestSession(now.Add(time.Minute)),
		"outside-intent":    originTestSession(now.Add(-30 * time.Second)),
		"code":              strings.Replace(valid, `"code":0`, `"code":1`, 1),
		"no-code":           strings.Replace(valid, `"code":0,`, "", 1),
		"no-data":           `{"code":0,"data":null}`,
		"trailing":          valid + `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			a := originTestAdapter(t, func(w http.ResponseWriter, r *http.Request) { originTestReply(w, body) })
			var challenge OriginChallengeResponse
			json.Unmarshal([]byte(originTestChallenge(now)), &challenge)
			if name == "outside-intent" {
				challenge.Challenge.Intent.StartsAt = now.Add(-10 * time.Second).Format("2006-01-02T15:04:05.000Z")
			}
			if name == "outside-principal" {
				challenge.Challenge.PrincipalExpiresAt = now.Add(10 * time.Second).UTC().Format(time.RFC3339Nano)
				challenge.Challenge.ExpiresAt = now.Add(5 * time.Second).UTC().Format("2006-01-02T15:04:05.000Z")
			}
			got, err := a.CreateOriginSession(context.Background(), "auth-token", originTestSelector(), challenge, originTestProvider())
			if err == nil || got != nil {
				t.Fatal("unsafe session accepted")
			}
			if strings.Contains(err.Error(), "REMOTE_SECRET") {
				t.Fatal("remote response leaked")
			}
		})
	}
}

// Cancellation interrupts a live body read rather than returning partially decoded material.
func TestStationOriginCancellationDuringResponse(t *testing.T) {
	for _, birth := range []bool{false, true} {
		t.Run(fmt.Sprint(birth), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			a := originTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				io.WriteString(w, `{"`)
				w.(http.Flusher).Flush()
				cancel()
				<-r.Context().Done()
			})
			var err error
			if birth {
				var challenge OriginChallengeResponse
				json.Unmarshal([]byte(originTestChallenge(time.Now().UTC())), &challenge)
				got, e := a.CreateOriginSession(ctx, "auth-token", originTestSelector(), challenge, originTestProvider())
				err = e
				if got != nil {
					t.Fatal("canceled session escaped")
				}
			} else {
				got, e := a.BeginOrigin(ctx, "auth-token", originTestSelector(), strings.Repeat("A", 43))
				err = e
				if got != nil {
					t.Fatal("canceled challenge escaped")
				}
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatal("cancellation lost", err)
			}
		})
	}
}
