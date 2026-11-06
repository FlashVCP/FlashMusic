package vcp

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Birth envelopes require all exact fields and reject JSON strings that Go would
// otherwise repair to U+FFFD; valid surrogate pairs remain accepted.
func TestStationOriginBirthEnvelopeStrictMessageAndUnicode(t *testing.T) {
	now := time.Now().UTC()
	var challenge OriginChallengeResponse
	if err := json.Unmarshal([]byte(originTestChallenge(now)), &challenge); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		body []byte
		want bool
	}{
		{name: "missing-message", body: []byte(strings.Replace(originTestSession(now), `,"message":"OK"`, "", 1))},
		{name: "null-message", body: []byte(strings.Replace(originTestSession(now), `"message":"OK"`, `"message":null`, 1))},
		{name: "null-code", body: []byte(strings.Replace(originTestSession(now), `"code":0`, `"code":null`, 1))},
		{name: "null-data", body: []byte(`{"code":0,"message":"OK","data":null}`)},
		{name: "missing-data", body: []byte(`{"code":0,"message":"OK"}`)},
		{name: "unknown-field", body: []byte(strings.Replace(originTestSession(now), `"message":"OK"`, `"message":"OK","extra":1`, 1))},
		{name: "duplicate-message", body: []byte(strings.Replace(originTestSession(now), `"message":"OK"`, `"message":"OK","message":"OK"`, 1))},
		{name: "unpaired-high", body: []byte(strings.Replace(originTestSession(now), `"message":"OK"`, `"message":"\ud800"`, 1))},
		{name: "unpaired-low", body: []byte(strings.Replace(originTestSession(now), `"message":"OK"`, `"message":"\udc00"`, 1))},
		{name: "paired-surrogate", body: []byte(strings.Replace(originTestSession(now), `"message":"OK"`, `"message":"\ud83d\ude00"`, 1)), want: true},
		{name: "literal-escaped-text", body: []byte(strings.Replace(originTestSession(now), `"message":"OK"`, `"message":"\\ud800"`, 1)), want: true},
		{name: "invalid-utf8-message", body: []byte(strings.Replace(originTestSession(now), `"message":"OK"`, "\"message\":\""+string([]byte{0xff})+"\"", 1))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := originTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				w.Write(tc.body)
			})
			got, err := a.CreateOriginSession(context.Background(), "auth-token", originTestSelector(), challenge, originTestProvider())
			if tc.want {
				if err != nil || got == nil || got.SessionID != "born-session-2" {
					t.Fatalf("valid message rejected: session=%#v err=%v", got, err)
				}
				return
			}
			if err == nil || got != nil {
				t.Fatalf("unsafe envelope accepted: %#v", got)
			}
		})
	}
}
