package vcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// Preparation binds one guest action and cannot turn a queued task into playback.
func TestStationPreparationUsesGuestAndStableAction(t *testing.T) {
	token := strings.Repeat("A", 43)
	calls := 0
	stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "POST" || r.URL.Path != "/api/v1/station/dramas/drama/episodes/one/preparation-intent" || r.URL.Query().Get("operatorId") != "op" || len(r.URL.Query()) != 1 || r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("Idempotency-Key") != "action" || r.Header.Get("X-VCP-Operator-ID") != "op" {
			t.Error("request lost guest/action/target binding")
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]json.RawMessage
		if json.Unmarshal(raw, &body) != nil || len(body) != 1 || body["clientDevice"] == nil || strings.Contains(string(raw), token) {
			t.Error("credential or unexpected body field")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		io.WriteString(w, `{"code":0,"message":"ok","data":{"operatorId":"op","intentId":"intent","cloudDramaId":"drama","episodeId":"one","episodeNumber":1,"state":"preparing","selectedCodec":"h264","preparationAuthorized":true,"playbackEnabled":false}}`)
	})
	a, e := legacyStationAdapter()
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 2; i++ {
		got, e := a.RequestGuestPreparation(context.Background(), "op", token, "drama", "one", "action", "h264", false)
		if e != nil || got == nil || got.State != "preparing" || got.PlaybackEnabled || !got.PreparationAuthorized {
			t.Fatalf("preparation: %+v %v", got, e)
		}
	}
	if calls != 2 {
		t.Fatal("unexpected retries", calls)
	}
}

// Unknown playback material, identity drift, caching and partial responses fail closed.
func TestStationPreparationRejectsUnsafeResponse(t *testing.T) {
	for _, mode := range []string{"ready", "playback", "unauthorized", "codec", "operator", "episode", "ticket", "cache", "range", "partial", "duplicate", "missing-playback", "null-playback"} {
		t.Run(mode, func(t *testing.T) {
			stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) {
				state, op, ep, codec, authorized, enabled := "preparing", "op", "one", "h264", true, false
				extra := ""
				switch mode {
				case "ready":
					state = "ready"
				case "playback":
					enabled = true
				case "unauthorized":
					authorized = false
				case "codec":
					codec = "hevc"
				case "operator":
					op = "other"
				case "episode":
					ep = "other"
				case "ticket":
					extra = `,"playbackTicket":"forged"`
				case "duplicate":
					extra = `,"state":"preparing"`
				case "missing-playback":
					extra = ""
				case "null-playback":
					extra = ""
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				if mode == "cache" {
					w.Header().Del("Cache-Control")
				}
				if mode == "range" {
					w.Header().Set("Content-Range", "bytes 0-4/5")
				}
				if mode == "partial" {
					w.WriteHeader(206)
				}
				fields := map[string]any{"operatorId": op, "intentId": "intent", "cloudDramaId": "drama", "episodeId": ep, "episodeNumber": 1, "state": state, "selectedCodec": codec, "preparationAuthorized": authorized, "playbackEnabled": enabled}
				if mode == "missing-playback" {
					delete(fields, "playbackEnabled")
				}
				if mode == "null-playback" {
					fields["playbackEnabled"] = nil
				}
				raw, _ := json.Marshal(fields)
				io.WriteString(w, `{"code":0,"data":`+strings.TrimSuffix(string(raw), "}")+extra+`}}`)
			})
			a, _ := legacyStationAdapter()
			if got, e := a.RequestGuestPreparation(context.Background(), "op", strings.Repeat("A", 43), "drama", "one", "action", "h264", false); e == nil || got != nil {
				t.Fatal("unsafe preparation accepted", got)
			}
		})
	}
}

// Invalid credentials and overlong actions are rejected before contacting Station.
func TestStationPreparationInvalidInputDoesNotFetch(t *testing.T) {
	calls := 0
	stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(500) })
	a, _ := legacyStationAdapter()
	for _, input := range []struct {
		token, action, codec string
		hevc                 bool
	}{{"bad", "action", "h264", false}, {strings.Repeat("A", 43), strings.Repeat("x", 129), "h264", false}, {strings.Repeat("A", 43), "action", "hevc", false}} {
		if _, e := a.RequestGuestPreparation(context.Background(), "op", input.token, "drama", "one", input.action, input.codec, input.hevc); e == nil {
			t.Fatal("invalid input accepted")
		}
	}
	if calls != 0 {
		t.Fatal("invalid request fetched", calls)
	}
}
