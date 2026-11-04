package vcp

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A guest can obtain, validate and release a session without a registered login or credential URL.
func TestStationGuestSessionLifecycle(t *testing.T) {
	token := strings.Repeat("A", 43)
	calls := 0
	stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Has("token") || r.URL.Query().Has("access_token") {
			t.Fatal("guest token in URL")
		}
		w.Header().Set("Cache-Control", "no-store")
		info := fmt.Sprintf(`{"sessionId":"session-1","audienceId":"guest-1","operatorId":"op-1","expiresAt":%q}`, time.Now().Add(14*time.Minute).UTC().Format(time.RFC3339Nano))
		switch calls {
		case 1:
			if r.Method != "POST" || r.URL.Path != "/api/v1/station/guest-sessions" || r.Header.Get("Authorization") != "" {
				t.Error("guest registration required or wrong create")
			}
			raw, _ := io.ReadAll(r.Body)
			if string(raw) != `{"operatorId":"op-1"}` {
				t.Error(string(raw))
			}
			w.WriteHeader(201)
			fmt.Fprintf(w, `{"code":0,"message":"Created","data":{"token":%q,"session":%s}}`, token, info)
		case 2:
			if r.Method != "GET" || r.URL.Path != "/api/v1/station/guest-session" || r.Header.Get("Authorization") != "Bearer "+token {
				t.Error("resolve lost guest binding")
			}
			fmt.Fprintf(w, `{"code":0,"message":"OK","data":%s}`, info)
		case 3:
			if r.Method != "DELETE" || r.Header.Get("Authorization") != "Bearer "+token {
				t.Error("release binding")
			}
			w.WriteHeader(204)
		default:
			t.Fatal("implicit retries")
		}
	})
	a, err := legacyStationAdapter()
	if err != nil {
		t.Fatal(err)
	}
	credential, err := a.CreateGuestSession(context.Background(), "op-1")
	if err != nil || credential.Token != token || credential.Session.OperatorID != "op-1" {
		t.Fatalf("create: %v", err)
	}
	info, err := a.ResolveGuestSession(context.Background(), "op-1", credential.Token)
	if err != nil || info.SessionID != "session-1" {
		t.Fatalf("resolve: %v", err)
	}
	if err := a.RevokeGuestSession(context.Background(), "op-1", token); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatal(calls)
	}
}

// Redirects, expired sessions, foreign operators, missing no-store and malformed tokens stay closed.
func TestStationGuestRejectsInvalidResponses(t *testing.T) {
	for _, mode := range []string{"redirect", "expiry", "operator", "cache", "token", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				if mode == "redirect" {
					w.Header().Set("Location", "https://untrusted.invalid")
					w.WriteHeader(302)
					return
				}
				w.Header().Set("Cache-Control", "no-store")
				if mode == "cache" {
					w.Header().Del("Cache-Control")
				}
				op, token := "op-1", strings.Repeat("A", 43)
				expiry := time.Now().Add(time.Minute)
				if mode == "expiry" {
					expiry = time.Now().Add(-time.Second)
				}
				if mode == "operator" {
					op = "other"
				}
				if mode == "token" {
					token = "forged"
				}
				extra := ""
				if mode == "unknown" {
					extra = `,"playbackTicket":"forged"`
				}
				w.WriteHeader(201)
				fmt.Fprintf(w, `{"code":0,"data":{"token":%q,"session":{"sessionId":"s","audienceId":"g","operatorId":%q,"expiresAt":%q}%s}}`, token, op, expiry.UTC().Format(time.RFC3339Nano), extra)
			})
			a, _ := legacyStationAdapter()
			if got, err := a.CreateGuestSession(context.Background(), "op-1"); err == nil || got.Token != "" {
				t.Fatal("invalid guest response accepted")
			}
			if calls != 1 {
				t.Fatal("redirect/retry leaked credential")
			}
		})
	}
}
