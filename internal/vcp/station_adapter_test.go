package vcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const stationEpisodesJSON = `{"code":0,"data":{"operatorId":"op-1","cloudDramaId":"drama-1","episodes":[{"episodeId":"ep-1","episodeNumber":1,"state":"metadata_only"}]}}`
const stationCatalogJSON = stationBackendCatalogJSON
const stationPreparingJSON = `{"code":0,"data":{"operatorId":"op-1","intentId":"intent-1","cloudDramaId":"drama-1","episodeId":"ep-1","episodeNumber":1,"state":"preparing","selectedCodec":"h264","isAuthorized":true}}`

// stationRoundTripper routes only the configured trusted origin to a local TLS mock.
type stationRoundTripper func(*http.Request) (*http.Response, error)

func (f stationRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func stationLegacyMock(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	stationMu.Lock()
	oldEndpoint, oldClient := currentEndpoint, httpClient
	currentEndpoint = "https://open.flashvcp.org"
	transport := server.Client().Transport
	httpClient = &http.Client{Transport: stationRoundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "open.flashvcp.org" {
			t.Errorf("unexpected origin (no external network allowed)")
			return nil, io.ErrUnexpectedEOF
		}
		local := r.Clone(r.Context())
		local.URL.Scheme = "https"
		local.URL.Host = strings.TrimPrefix(server.URL, "https://")
		return transport.RoundTrip(local)
	})}
	stationMu.Unlock()
	t.Cleanup(func() {
		stationMu.Lock()
		currentEndpoint, httpClient = oldEndpoint, oldClient
		stationMu.Unlock()
	})
}

func stationCall(kind string) error {
	switch kind {
	case "catalog":
		items, total, err := FetchStationCatalogDramas("op-1", 1, 20, "")
		if err != nil && (items != nil || total != 0) {
			return io.ErrShortBuffer
		}
		return err
	case "episodes":
		items, err := FetchStationDramaEpisodes("op-1", "drama-1")
		if err != nil && items != nil {
			return io.ErrShortBuffer
		}
		return err
	default:
		result, err := RequestStationPlayIntent("op-1", "secret-token", "drama-1", "ep-1", false, "action-1")
		if err != nil && result != nil {
			return io.ErrShortBuffer
		}
		return err
	}
}

// Full StationDramaItemDTO wire shape from backend/internal/services/
// station_drama_source.go:25-39, projected at :137-145 and handler :100.
// This fixture is independent of the client DTO, so omitted client fields fail.
const stationBackendCatalogJSON = `{"code":0,"message":"ok","data":{"list":[{"cloudDramaId":"drama-1","title":"Drama","description":"Metadata","coverUrl":"https://covers.invalid/drama.jpg","category":"drama","tags":["one"],"totalEpisodes":1,"freeEpisodes":1,"pricePerEpisode":0,"origin":"cloud_catalog","status":"metadata_only","availability":"metadata_only","playbackEnabled":false}],"total":1,"page":1,"pageSize":20}}`

func TestStationBackendCatalogDTOOrigin(t *testing.T) {
	// A real nonempty backend DTO must decode and retain its validated origin.
	stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, stationBackendCatalogJSON) })
	items, total, err := FetchStationCatalogDramas("op-1", 1, 20, "")
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("backend catalog DTO rejected: %v", err)
	}
	wire, err := json.Marshal(items[0])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(wire, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["origin"] != "cloud_catalog" {
		t.Fatal("backend origin was ignored instead of retained")
	}
}

func TestStationCatalogOriginRequired(t *testing.T) {
	// Missing, null, blank or non-cloud origins cannot become accepted catalog metadata.
	for name, body := range map[string]string{
		"missing": strings.Replace(stationBackendCatalogJSON, `"origin":"cloud_catalog",`, "", 1),
		"null":    strings.Replace(stationBackendCatalogJSON, `"origin":"cloud_catalog"`, `"origin":null`, 1),
		"blank":   strings.Replace(stationBackendCatalogJSON, `"origin":"cloud_catalog"`, `"origin":""`, 1),
		"other":   strings.Replace(stationBackendCatalogJSON, `"origin":"cloud_catalog"`, `"origin":"crawler"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
			if err := stationCall("catalog"); err == nil || err == io.ErrShortBuffer {
				t.Fatal("invalid origin accepted or partial result exposed")
			}
		})
	}
}

func TestStationCanonicalJSONKeys(t *testing.T) {
	// encoding/json case-insensitive aliases must not overwrite or replace canonical DTO names.
	for _, fixture := range []struct{ kind, body string }{{"intent", stationPreparingJSON}, {"catalog", stationCatalogJSON}, {"episodes", stationEpisodesJSON}} {
		cases := map[string]string{
			"code-folded-pair":             strings.Replace(fixture.body, `"code":0`, `"Code":42,"CODE":0`, 1),
			"escaped-code-folded-pair":     strings.Replace(fixture.body, `"code":0`, `"\u0043ode":42,"C\u004fDE":0`, 1),
			"code-single-alias":            strings.Replace(fixture.body, `"code":0`, `"Code":0`, 1),
			"data-folded-pair":             strings.Replace(fixture.body, `"data":`, `"Data":null,"DATA":`, 1),
			"identity-folded-pair":         strings.Replace(fixture.body, `"cloudDramaId":"drama-1"`, `"CloudDramaId":"other","CLOUDDRAMAID":"drama-1"`, 1),
			"identity-single-alias":        strings.Replace(fixture.body, `"cloudDramaId":`, `"CloudDramaId":`, 1),
			"escaped-identity-folded-pair": strings.Replace(fixture.body, `"cloudDramaId":"drama-1"`, `"\u0043loudDramaId":"other","CLOUDDRAMAID":"drama-1"`, 1),
		}
		switch fixture.kind {
		case "intent":
			cases["state-folded-pair"] = strings.Replace(fixture.body, `"state":"preparing"`, `"State":"ready","STATE":"preparing"`, 1)
			cases["escaped-state-folded-pair"] = strings.Replace(fixture.body, `"state":"preparing"`, `"\u0053tate":"ready","STATE":"preparing"`, 1)
			cases["state-single-alias"] = strings.Replace(fixture.body, `"state":`, `"State":`, 1)
			cases["operator-folded-pair"] = strings.Replace(fixture.body, `"operatorId":"op-1"`, `"OperatorId":"other","OPERATORID":"op-1"`, 1)
		case "catalog":
			cases["list-folded-pair"] = strings.Replace(fixture.body, `"list":`, `"List":[],"LIST":`, 1)
			cases["list-title-alias"] = strings.Replace(fixture.body, `"title":`, `"Title":`, 1)
			cases["list-status-folded-pair"] = strings.Replace(fixture.body, `"status":"metadata_only"`, `"Status":"ready","STATUS":"metadata_only"`, 1)
		case "episodes":
			cases["episodes-folded-pair"] = strings.Replace(fixture.body, `"episodes":`, `"Episodes":[],"EPISODES":`, 1)
			cases["episode-identity-folded-pair"] = strings.Replace(fixture.body, `"episodeId":"ep-1"`, `"EpisodeId":"other","EPISODEID":"ep-1"`, 1)
			cases["episode-state-folded-pair"] = strings.Replace(fixture.body, `"state":"metadata_only"`, `"State":"ready","STATE":"metadata_only"`, 1)
			cases["escaped-episode-state-folded-pair"] = strings.Replace(fixture.body, `"state":"metadata_only"`, `"\u0053tate":"ready","STATE":"metadata_only"`, 1)
			cases["unicode-folded-state"] = strings.Replace(fixture.body, `"state":`, `"\u017ftate":`, 1)
		}
		for name, body := range cases {
			t.Run(fixture.kind+"/"+name, func(t *testing.T) {
				stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
				if err := stationCall(fixture.kind); err == nil || err == io.ErrShortBuffer {
					t.Fatal("case alias accepted through typed JSON matching or partial result exposed")
				}
			})
		}
	}
}

func TestStationDuplicateJSONKeys(t *testing.T) {
	// Last-value-wins decoding must not hide duplicate envelope or nested DTO keys.
	fixtures := []struct{ kind, body string }{
		{"intent", stationPreparingJSON}, {"catalog", stationCatalogJSON}, {"episodes", stationEpisodesJSON},
	}
	for _, fixture := range fixtures {
		cases := map[string]string{
			"code":             strings.Replace(fixture.body, `"code":0`, `"code":42,"code":0`, 1),
			"escaped-code":     strings.Replace(fixture.body, `"code":0`, `"co\u0064e":42,"code":0`, 1),
			"data":             strings.Replace(fixture.body, `"data":`, `"data":null,"data":`, 1),
			"escaped-data":     strings.Replace(fixture.body, `"data":`, `"d\u0061ta":null,"data":`, 1),
			"identity":         strings.Replace(fixture.body, `"cloudDramaId":"drama-1"`, `"cloudDramaId":"other","cloudDramaId":"drama-1"`, 1),
			"escaped-identity": strings.Replace(fixture.body, `"cloudDramaId":"drama-1"`, `"cloudDrama\u0049d":"other","cloudDramaId":"drama-1"`, 1),
		}
		switch fixture.kind {
		case "intent":
			cases["state"] = strings.Replace(fixture.body, `"state":"preparing"`, `"state":"ready","state":"preparing"`, 1)
			cases["escaped-state"] = strings.Replace(fixture.body, `"state":"preparing"`, `"st\u0061te":"ready","state":"preparing"`, 1)
			cases["operator"] = strings.Replace(fixture.body, `"operatorId":"op-1"`, `"operatorId":"other","operatorId":"op-1"`, 1)
		case "catalog":
			cases["list"] = strings.Replace(fixture.body, `"list":`, `"list":[],"list":`, 1)
			cases["escaped-list"] = strings.Replace(fixture.body, `"list":`, `"l\u0069st":[],"list":`, 1)
			cases["list-item-title"] = strings.Replace(fixture.body, `"title":"Drama"`, `"title":"secret-value","title":"Drama"`, 1)
		case "episodes":
			cases["episodes"] = strings.Replace(fixture.body, `"episodes":`, `"episodes":[],"episodes":`, 1)
			cases["escaped-episodes"] = strings.Replace(fixture.body, `"episodes":`, `"epis\u006fdes":[],"episodes":`, 1)
			cases["episode-identity"] = strings.Replace(fixture.body, `"episodeId":"ep-1"`, `"episodeId":"other","episodeId":"ep-1"`, 1)
			cases["episode-state"] = strings.Replace(fixture.body, `"state":"metadata_only"`, `"state":"ready","state":"metadata_only"`, 1)
			cases["escaped-episode-state"] = strings.Replace(fixture.body, `"state":"metadata_only"`, `"st\u0061te":"ready","state":"metadata_only"`, 1)
		}
		for name, body := range cases {
			t.Run(fixture.kind+"/"+name, func(t *testing.T) {
				stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
				err := stationCall(fixture.kind)
				if err == nil {
					t.Fatal("duplicate JSON key accepted through last-value overwrite")
				}
				if err == io.ErrShortBuffer {
					t.Fatal("duplicate JSON exposed partial result")
				}
				if strings.Contains(err.Error(), "secret-value") {
					t.Fatal("duplicate JSON error leaked response value")
				}
			})
		}
	}
}

func TestStationUniqueJSONKeysRemainValid(t *testing.T) {
	// Escaped unique keys and identical field names in distinct array objects remain valid.
	for _, kind := range []string{"intent", "catalog", "episodes"} {
		t.Run(kind, func(t *testing.T) {
			body := stationPreparingJSON
			switch kind {
			case "catalog":
				body = strings.Replace(stationCatalogJSON, `"tags":["one"]`, `"tags":["one","two"]`, 1)
			case "episodes":
				body = strings.Replace(stationEpisodesJSON, `}]`, `},{"episodeId":"ep-2","episodeNumber":2,"state":"metadata_only"}]`, 1)
			}
			body = strings.Replace(body, `"code":`, `"co\u0064e":`, 1)
			stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
			if err := stationCall(kind); err != nil {
				t.Fatalf("nonduplicate response rejected: %v", err)
			}
		})
	}
}

func TestStationRejectsInvalidEnvelopes(t *testing.T) {
	// Missing envelopes, extra JSON and oversized responses must not turn into empty success.
	for _, kind := range []string{"catalog", "episodes", "intent"} {
		for name, body := range map[string]string{
			"missing-code": `{"data":{}}`, "null-code": `{"code":null,"data":{}}`,
			"business-error": `{"code":42,"message":"secret-token","data":null}`,
			"missing-data":   `{"code":0}`, "null-data": `{"code":0,"data":null}`,
			"malformed": `{"code":0,`, "trailing-json": stationEpisodesJSON + `{}`,
			"oversize": `{"code":0,"message":"` + strings.Repeat("x", 1024*1024) + `","data":{}}`,
		} {
			t.Run(kind+"/"+name, func(t *testing.T) {
				stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
				err := stationCall(kind)
				if err == nil {
					t.Fatal("invalid response accepted as success")
				}
				if err == io.ErrShortBuffer {
					t.Fatal("error exposed partial result")
				}
				if strings.Contains(err.Error(), "secret-token") {
					t.Fatal("error leaked secret")
				}
			})
		}
	}
}

func TestStationEpisodeMetadataBoundary(t *testing.T) {
	// Cross-tenant/drama data, invalid episode identities and playback material are rejected.
	cases := map[string]string{
		"missing-operator":  strings.Replace(stationEpisodesJSON, `"operatorId":"op-1",`, "", 1),
		"wrong-operator":    strings.Replace(stationEpisodesJSON, "op-1", "op-2", 1),
		"missing-drama":     strings.Replace(stationEpisodesJSON, `"cloudDramaId":"drama-1",`, "", 1),
		"wrong-drama":       strings.Replace(stationEpisodesJSON, "drama-1", "drama-2", 1),
		"missing-episodes":  `{"code":0,"data":{"operatorId":"op-1","cloudDramaId":"drama-1"}}`,
		"null-episodes":     `{"code":0,"data":{"operatorId":"op-1","cloudDramaId":"drama-1","episodes":null}}`,
		"blank-id":          strings.Replace(stationEpisodesJSON, "ep-1", " ", 1),
		"zero-number":       strings.Replace(stationEpisodesJSON, `"episodeNumber":1`, `"episodeNumber":0`, 1),
		"negative-duration": strings.Replace(stationEpisodesJSON, `"state":`, `"durationSeconds":-1,"state":`, 1),
		"negative-price":    strings.Replace(stationEpisodesJSON, `"state":`, `"priceCoins":-1,"state":`, 1),
		"ready":             strings.Replace(stationEpisodesJSON, "metadata_only", "ready", 1),
		"video-url":         strings.Replace(stationEpisodesJSON, `"state":`, `"videoUrl":"https://secret.invalid/file","state":`, 1),
		"ticket":            strings.Replace(stationEpisodesJSON, `"state":`, `"playbackTicket":"secret-ticket","state":`, 1),
		"gateway":           strings.Replace(stationEpisodesJSON, `"state":`, `"playbackGatewayUrl":"/gateway/secret","state":`, 1),
		"duplicate-id":      strings.Replace(stationEpisodesJSON, `}]`, `},{"episodeId":"ep-1","episodeNumber":2,"state":"metadata_only"}]`, 1),
		"duplicate-number":  strings.Replace(stationEpisodesJSON, `}]`, `},{"episodeId":"ep-2","episodeNumber":1,"state":"metadata_only"}]`, 1),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
			if err := stationCall("episodes"); err == nil {
				t.Fatal("unsafe episode metadata accepted")
			}
		})
	}
}

func TestStationCatalogMetadataBoundary(t *testing.T) {
	// Catalog metadata cannot enable playback or claim inconsistent pagination.
	for name, body := range map[string]string{
		"ready":             strings.Replace(stationCatalogJSON, `"availability":"metadata_only"`, `"availability":"ready"`, 1),
		"enabled":           strings.Replace(stationCatalogJSON, `"playbackEnabled":false`, `"playbackEnabled":true`, 1),
		"ticket":            strings.Replace(stationCatalogJSON, `"title":`, `"playbackTicket":"secret-ticket","title":`, 1),
		"gateway":           strings.Replace(stationCatalogJSON, `"title":`, `"playbackGatewayUrl":"/gateway/secret","title":`, 1),
		"blank-id":          strings.Replace(stationCatalogJSON, "drama-1", "", 1),
		"negative-total":    strings.Replace(stationCatalogJSON, `"total":1`, `"total":-1`, 1),
		"total-too-small":   strings.Replace(stationCatalogJSON, `"total":1`, `"total":0`, 1),
		"wrong-page":        strings.Replace(stationCatalogJSON, `"page":1`, `"page":2`, 1),
		"wrong-size":        strings.Replace(stationCatalogJSON, `"pageSize":20`, `"pageSize":0`, 1),
		"missing-list":      `{"code":0,"data":{"total":0,"page":1,"pageSize":20}}`,
		"null-list":         `{"code":0,"data":{"list":null,"total":0,"page":1,"pageSize":20}}`,
		"negative-episodes": strings.Replace(stationCatalogJSON, `"totalEpisodes":1`, `"totalEpisodes":-1`, 1),
		"free-over-total":   strings.Replace(stationCatalogJSON, `"freeEpisodes":1`, `"freeEpisodes":2`, 1),
		"duplicate-drama":   strings.Replace(stationCatalogJSON, `}],"total":1`, `},{"cloudDramaId":"drama-1","origin":"cloud_catalog","availability":"metadata_only"}],"total":2`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
			if err := stationCall("catalog"); err == nil {
				t.Fatal("unsafe catalog metadata accepted")
			}
		})
	}
}

func TestStationIntentFailClosedNoFallback(t *testing.T) {
	// Even a seemingly authorized ready ticket cannot unlock the unfrozen gateway contract.
	for name, body := range map[string]string{
		"ready":                strings.Replace(stationPreparingJSON, `"state":"preparing"`, `"state":"ready","playbackTicket":"secret-ticket","playbackGatewayUrl":"/gateway/secret"`, 1),
		"ready-no-ticket":      strings.Replace(stationPreparingJSON, "preparing", "ready", 1),
		"unsupported-state":    strings.Replace(stationPreparingJSON, "preparing", "playing", 1),
		"unsupported-codec":    strings.Replace(stationPreparingJSON, "h264", "av1", 1),
		"hevc-without-support": strings.Replace(stationPreparingJSON, "h264", "hevc", 1),
		"missing-operator":     strings.Replace(stationPreparingJSON, `"operatorId":"op-1",`, "", 1),
		"wrong-operator":       strings.Replace(stationPreparingJSON, "op-1", "op-2", 1),
		"wrong-drama":          strings.Replace(stationPreparingJSON, "drama-1", "drama-2", 1),
		"wrong-episode":        strings.Replace(stationPreparingJSON, "ep-1", "ep-2", 1),
		"zero-number":          strings.Replace(stationPreparingJSON, `"episodeNumber":1`, `"episodeNumber":0`, 1),
		"blank-intent":         strings.Replace(stationPreparingJSON, "intent-1", "", 1),
		"preparing-ticket":     strings.Replace(stationPreparingJSON, `"state":`, `"playbackTicket":"secret-ticket","state":`, 1),
		"preparing-gateway":    strings.Replace(stationPreparingJSON, `"state":`, `"playbackGatewayUrl":"/gateway/secret","state":`, 1),
		"unauthorized-ticket":  strings.Replace(strings.Replace(stationPreparingJSON, `"isAuthorized":true`, `"isAuthorized":false`, 1), `"state":`, `"playbackTicket":"secret-ticket","state":`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path != "/api/v1/station/dramas/drama-1/episodes/ep-1/play-intent" {
					t.Error("adapter called fallback, audience playback or ladder route")
				}
				io.WriteString(w, body)
			})
			result, err := RequestStationPlayIntent("op-1", "secret-token", "drama-1", "ep-1", false, "action-1")
			if err == nil || result != nil {
				t.Fatal("unsafe intent accepted or playback material exposed")
			}
			if calls.Load() != 1 {
				t.Fatalf("expected one intent call, no fallback; got %d", calls.Load())
			}
			for _, secret := range []string{"secret-token", "secret-ticket", "/gateway/secret"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatal("error leaked credentials or gateway")
				}
			}
		})
	}
}

func TestStationIntentInputValidation(t *testing.T) {
	// Invalid caller action identity must fail before sending any request, never mint a retry key.
	for _, field := range []int{0, 1, 2, 3, 4} {
		for _, value := range []string{"", "  ", "bad\nheader", strings.Repeat("x", 8193)} {
			t.Run(string(rune('a'+field))+"/"+string(rune('a'+len(value)%26)), func(t *testing.T) {
				var calls atomic.Int32
				stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); io.WriteString(w, stationPreparingJSON) })
				args := []string{"op-1", "secret-token", "drama-1", "ep-1", "action-1"}
				args[field] = value
				_, err := RequestStationPlayIntent(args[0], args[1], args[2], args[3], false, args[4])
				if err == nil || calls.Load() != 0 {
					t.Fatalf("invalid input sent or accepted: calls=%d", calls.Load())
				}
				if strings.Contains(err.Error(), "secret-token") {
					t.Fatal("error leaked token")
				}
			})
		}
	}
}

func TestStationIntentStableNormalizedCallerKey(t *testing.T) {
	// A repeated caller action sends the supplied normalized key, tenant, identity and auth unchanged.
	var calls atomic.Int32
	stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer secret-token" || r.Header.Get("Idempotency-Key") != "action-1" || r.Header.Get("X-VCP-Operator-ID") != "op-1" || r.URL.Query().Get("operatorId") != "op-1" || r.URL.Path != "/api/v1/station/dramas/drama-1/episodes/ep-1/play-intent" {
			t.Error("caller action was not normalized and preserved")
		}
		var payload struct {
			ClientDevice struct {
				SupportsHevc   bool   `json:"supportsHevc"`
				PreferredCodec string `json:"preferredCodec"`
			} `json:"clientDevice"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.ClientDevice.SupportsHevc || payload.ClientDevice.PreferredCodec != "h264" {
			t.Error("incorrect capability payload")
		}
		io.WriteString(w, stationPreparingJSON)
	})
	for i := 0; i < 2; i++ {
		result, err := RequestStationPlayIntent(" op-1 ", " secret-token ", " drama-1 ", " ep-1 ", false, " action-1 ")
		if err != nil || result == nil || result.State != "preparing" || result.PlaybackGatewayURL != "" || result.PlaybackTicket != "" {
			t.Fatalf("valid nonplayable result rejected: %v", err)
		}
	}
	if calls.Load() != 2 {
		t.Fatal("caller retries did not reach intent endpoint")
	}
}

func TestStationOriginRejectedBeforeBearer(t *testing.T) {
	// An invalid or untrusted configured endpoint must never receive a credential or trigger fallback.
	for _, endpoint := range []string{"", "://bad", "http://127.0.0.1:8901", "http://open.flashvcp.org", "https://untrusted.invalid", "https://open.flashvcp.org.evil.invalid", "https://user:secret@open.flashvcp.org", "https://open.flashvcp.org/path", "https://open.flashvcp.org?secret=query", "https://open.flashvcp.org#fragment"} {
		t.Run(endpoint, func(t *testing.T) {
			stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) {
				t.Error("invalid origin reached mock")
				io.WriteString(w, stationPreparingJSON)
			})
			stationMu.Lock()
			currentEndpoint = endpoint
			var calls atomic.Int32
			httpClient.Transport = stationRoundTripper(func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(stationPreparingJSON)), Request: r}, nil
			})
			stationMu.Unlock()
			if err := stationCall("intent"); err == nil || calls.Load() != 0 {
				t.Fatalf("untrusted origin sent credentials or was accepted: calls=%d", calls.Load())
			}
		})
	}
}

func TestStationRedirectNeverFollowed(t *testing.T) {
	// Redirects are rejected even on the same host; bearer credentials never reach the redirect target.
	for _, target := range []string{"https://open.flashvcp.org/redirect-target", "http://open.flashvcp.org/redirect-target", "https://untrusted.invalid/redirect-target"} {
		for _, status := range []int{301, 302, 303, 307, 308} {
			t.Run(fmt.Sprintf("%s/%d", target, status), func(t *testing.T) {
				var calls atomic.Int32
				stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, stationPreparingJSON) })
				httpClient.Transport = stationRoundTripper(func(r *http.Request) (*http.Response, error) {
					calls.Add(1)
					if r.URL.Path == "/redirect-target" {
						t.Error("adapter followed redirect")
						return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(stationPreparingJSON)), Request: r}, nil
					}
					return &http.Response{StatusCode: status, Header: http.Header{"Location": []string{target}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
				})
				if err := stationCall("intent"); err == nil || calls.Load() != 1 {
					t.Fatalf("redirect accepted or followed: calls=%d", calls.Load())
				}
			})
		}
	}
}

func TestStationRequestHasBoundedContext(t *testing.T) {
	// A zero-timeout shared client must not create unbounded credential-bearing requests.
	stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, stationPreparingJSON) })
	httpClient.Transport = stationRoundTripper(func(r *http.Request) (*http.Response, error) {
		if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) > 6*time.Second {
			t.Error("request has no bounded context")
		}
		return nil, errors.New("transport secret-token https://secret.invalid")
	})
	err := stationCall("intent")
	if err == nil || strings.Contains(err.Error(), "secret-token") || strings.Contains(err.Error(), "https://") {
		t.Fatal("transport error leaked secret or URL")
	}
}

func TestStationExplicitLocalHTTPInjection(t *testing.T) {
	// Plain HTTP is test-only and works only with an explicitly injected client/origin.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-token" || r.Header.Get("Idempotency-Key") != "action-1" {
			t.Error("explicit test client did not receive the caller credential/key")
		}
		io.WriteString(w, stationPreparingJSON)
	}))
	defer server.Close()
	adapter, err := NewStationAdapter(StationAdapterOptions{
		BaseURL:                        server.URL,
		TrustedOrigin:                  server.URL,
		HTTPClient:                     server.Client(),
		AllowInsecureLocalhostForTests: true,
	})
	if err != nil {
		t.Fatalf("explicit localhost adapter rejected: %v", err)
	}
	result, err := adapter.RequestStationPlayIntent(context.Background(), "op-1", "secret-token", "drama-1", "ep-1", false, "action-1")
	if err != nil || result == nil || result.State != "preparing" {
		t.Fatalf("explicit localhost request failed: %v", err)
	}
}

func TestStationContextCancellation(t *testing.T) {
	// Caller cancellation is returned without issuing a credential-bearing request.
	var calls atomic.Int32
	client := &http.Client{Transport: stationRoundTripper(func(r *http.Request) (*http.Response, error) { calls.Add(1); return nil, io.ErrUnexpectedEOF })}
	a, err := NewStationAdapter(StationAdapterOptions{BaseURL: "https://trusted.invalid", TrustedOrigin: "https://trusted.invalid", HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := a.RequestStationPlayIntent(ctx, "op-1", "secret-token", "drama-1", "ep-1", false, "action-1")
	if !errors.Is(err, context.Canceled) || result != nil || calls.Load() != 0 {
		t.Fatalf("canceled call sent or hidden: %v calls=%d", err, calls.Load())
	}
}

func TestStationBackendUnavailableNoFallback(t *testing.T) {
	// Actual unavailable dependencies remain 423/503 errors, not a successful empty/ready result.
	for _, status := range []int{http.StatusLocked, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var calls atomic.Int32
			stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path != "/api/v1/station/dramas/drama-1/episodes/ep-1/play-intent" {
					t.Error("fallback to audience/ladder on unavailable backend")
				}
				w.WriteHeader(status)
				io.WriteString(w, `{"message":"secret-token secret-ticket"}`)
			})
			result, err := RequestStationPlayIntent("op-1", "secret-token", "drama-1", "ep-1", false, "action-1")
			if err == nil || result != nil || calls.Load() != 1 || strings.Contains(err.Error(), "secret-") {
				t.Fatalf("unavailable backend was not safely rejected: %v calls=%d", err, calls.Load())
			}
		})
	}
}

func TestStationReadyReturnsContractUnavailable(t *testing.T) {
	// Even a complete-looking ready response produces the explicit unavailable sentinel.
	stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, strings.Replace(stationPreparingJSON, `"state":"preparing"`, `"state":"ready","playbackTicket":"secret-ticket","playbackGatewayUrl":"/gateway/secret"`, 1))
	})
	result, err := RequestStationPlayIntent("op-1", "secret-token", "drama-1", "ep-1", false, "action-1")
	if !errors.Is(err, ErrStationContractUnavailable) || result != nil {
		t.Fatalf("ready did not fail explicitly closed: %v", err)
	}
}

func TestStationMetadataSuccess(t *testing.T) {
	// Valid metadata remains usable without returning playback material.
	stationLegacyMock(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/episodes") {
			io.WriteString(w, stationEpisodesJSON)
		} else {
			io.WriteString(w, stationCatalogJSON)
		}
	})
	items, total, err := FetchStationCatalogDramas("op-1", 1, 20, "")
	if err != nil || total != 1 || len(items) != 1 || items[0].CloudDramaID != "drama-1" {
		t.Fatalf("valid catalog rejected: %v", err)
	}
	episodes, err := FetchStationDramaEpisodes("op-1", "drama-1")
	if err != nil || len(episodes) != 1 || episodes[0].EpisodeID != "ep-1" {
		t.Fatalf("valid episode metadata rejected: %v", err)
	}
}
