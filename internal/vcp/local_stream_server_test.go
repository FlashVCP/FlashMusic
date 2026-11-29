package vcp

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestLoopbackMediaRequestScope(t *testing.T) {
	s := &LocalStreamServer{port: 43020}
	base := s.GetBaseURL()
	handler := s.onlyLocalPlayerRequests(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, tc := range []struct {
		name, target, origin, site string
		want                       int
	}{
		{"native local request", base, "", "", http.StatusNoContent},
		{"embedded player", base, base, "same-origin", http.StatusNoContent},
		{"other web origin", base, "https://example.invalid", "cross-site", http.StatusForbidden},
		{"other local port", base, "http://127.0.0.1:43021", "same-site", http.StatusForbidden},
		{"unbound host", "http://example.invalid", "", "", http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("Sec-Fetch-Site", tc.site)
			out := httptest.NewRecorder()
			handler.ServeHTTP(out, req)
			if out.Code != tc.want {
				t.Fatalf("response = %d, want %d", out.Code, tc.want)
			}
		})
	}
}

func TestLocalStreamServerEndpoints(t *testing.T) {
	srv := GetLocalStreamServer()
	base := srv.GetBaseURL()
	t.Logf("Local stream server base URL: %s", base)

	// 1. Test /rules/engine-rules.js
	resp, err := http.Get(base + "/rules/engine-rules.js")
	if err != nil {
		t.Fatalf("GET /rules/engine-rules.js failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", resp.StatusCode)
	}
	ruleBytes, _ := io.ReadAll(resp.Body)
	if len(ruleBytes) < 10000 {
		t.Fatalf("Rule script too short: %d bytes", len(ruleBytes))
	}
	if !strings.Contains(string(ruleBytes), "HongguoRuleEngine") {
		t.Fatal("Rule script does not contain HongguoRuleEngine")
	}
	t.Logf("✅ /rules/engine-rules.js verified (%d bytes)", len(ruleBytes))

	// 2. Test /rules/version.json
	vResp, err := http.Get(base + "/rules/version.json")
	if err != nil {
		t.Fatalf("GET /rules/version.json failed: %v", err)
	}
	defer vResp.Body.Close()
	if vResp.StatusCode != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", vResp.StatusCode)
	}
	t.Log("✅ /rules/version.json verified")

	// 3. Test /player/theater
	pResp, err := http.Get(base + "/player/theater?drama_id=7701935931787316286&ep=1&title=test")
	if err != nil {
		t.Fatalf("GET /player/theater failed: %v", err)
	}
	defer pResp.Body.Close()
	if pResp.StatusCode != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", pResp.StatusCode)
	}
	htmlBytes, _ := io.ReadAll(pResp.Body)
	if !strings.Contains(string(htmlBytes), "HongguoRuleEngine") || !strings.Contains(string(htmlBytes), "video id=\"v0\"") {
		t.Fatal("Theater page missing player elements")
	}
	t.Logf("✅ /player/theater verified (%d bytes)", len(htmlBytes))

	// 4. Test embedded WASM/worker assets
	for _, tc := range []struct {
		path string
		ct   string
	}{
		{"/player/assets/hevc-worker.mjs", "application/javascript"},
		{"/player/assets/libde265.wasm", "application/wasm"},
		{"/player/assets/mp4box.all.mjs", "application/javascript"},
	} {
		aResp, err := http.Get(base + tc.path)
		if err != nil {
			t.Fatalf("GET %s failed: %v", tc.path, err)
		}
		_, _ = io.Copy(io.Discard, aResp.Body)
		aResp.Body.Close()
		if aResp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d", tc.path, aResp.StatusCode)
		}
		if !strings.Contains(aResp.Header.Get("Content-Type"), tc.ct) {
			t.Fatalf("GET %s unexpected content-type=%q", tc.path, aResp.Header.Get("Content-Type"))
		}
	}

	// 5. Test /stream/resolve?cache_only=1 cache miss + /stream/cache_set round-trip
	t.Cleanup(func() {
		globalTTLCache.mu.Lock()
		delete(globalTTLCache.items, "999999:1")
		globalTTLCache.mu.Unlock()
	})
	missResp, err := http.Get(base + "/stream/resolve?drama_id=999999&ep=1&cache_only=1")
	if err != nil {
		t.Fatalf("GET /stream/resolve cache_only failed: %v", err)
	}
	missBody, _ := io.ReadAll(missResp.Body)
	missResp.Body.Close()
	if missResp.StatusCode != http.StatusOK || !strings.Contains(string(missBody), "cache_miss") {
		t.Fatalf("expected cache_miss JSON, got %d %s", missResp.StatusCode, string(missBody))
	}

	setResp, err := http.Post(base+"/stream/cache_set", "application/json", strings.NewReader(`{"series_id":"999999","episode":1,"streams":{"540P":"https://example.invalid/a.mp4"},"codecs":{"540P":"bytevc1"},"content_key_hex":"a36a0532a2d6931d21604b28bb8999c2","ttl_seconds":60}`))
	if err != nil {
		t.Fatalf("POST /stream/cache_set failed: %v", err)
	}
	setResp.Body.Close()
	if setResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /stream/cache_set status=%d", setResp.StatusCode)
	}
	hitResp, err := http.Get(base + "/stream/resolve?drama_id=999999&ep=1&cache_only=1")
	if err != nil {
		t.Fatalf("GET /stream/resolve cache hit failed: %v", err)
	}
	hitBody, _ := io.ReadAll(hitResp.Body)
	hitResp.Body.Close()
	if !strings.Contains(string(hitBody), "https://example.invalid/a.mp4") || !strings.Contains(string(hitBody), `"bytevc1"`) {
		t.Fatalf("expected cached URL and codecs in response, got %s", string(hitBody))
	}

	// 6. Test series_map round-trip and non-numeric guard in FetchDramaEpisodeVIDs
	if _, err := FetchDramaEpisodeVIDs("cdm-v2-test-non-numeric"); err == nil || !strings.Contains(err.Error(), "non_numeric_series_id") {
		t.Fatalf("expected non_numeric_series_id error, got %v", err)
	}
	mapResp, err := http.Post(base+"/api/v1/client/series_map", "application/json", strings.NewReader(`{"drama_id":"cdm-v2-test","series_id":"7692382050841529369"}`))
	if err != nil {
		t.Fatalf("POST /api/v1/client/series_map failed: %v", err)
	}
	mapResp.Body.Close()
	if mapResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v1/client/series_map status=%d", mapResp.StatusCode)
	}
	getMapResp, err := http.Get(base + "/api/v1/client/series_map?drama_id=cdm-v2-test")
	if err != nil {
		t.Fatalf("GET /api/v1/client/series_map failed: %v", err)
	}
	mapBody, _ := io.ReadAll(getMapResp.Body)
	getMapResp.Body.Close()
	if !strings.Contains(string(mapBody), "7692382050841529369") {
		t.Fatalf("expected series_id in series_map response, got %s", string(mapBody))
	}

	// 7. Test theater page seriesTitle fallback stripping "- 第 1 集"
	tResp, err := http.Get(base + "/player/theater?drama_id=cdm-v2-test&ep=1&title=%E5%8C%97%E8%BE%B0%E6%8F%BD%E6%98%9F%E6%B2%B31%20-%20%E7%AC%AC%201%20%E9%9B%86")
	if err != nil {
		t.Fatalf("GET /player/theater series_title fallback failed: %v", err)
	}
	tBody, _ := io.ReadAll(tResp.Body)
	tResp.Body.Close()
	if !strings.Contains(string(tBody), `const seriesTitle = "北辰揽星河1"`) {
		t.Fatalf("expected stripped seriesTitle in theater HTML")
	}

	// 8. Test non-numeric drama_id (cdm-v2-...) cache_set + resolve round-trip with backup_urls
	cdmSetResp, err := http.Post(base+"/stream/cache_set", "application/json", strings.NewReader(`{"series_id":"cdm-v2-test","episode":1,"streams":{"540P":"https://example.invalid/main.mp4"},"codecs":{"540P":"bytevc1"},"backup_urls":{"540P":["https://example.invalid/bak1.mp4"]},"content_key_hex":"a36a0532a2d6931d21604b28bb8999c2","ttl_seconds":60}`))
	if err != nil {
		t.Fatalf("POST /stream/cache_set cdm-v2 failed: %v", err)
	}
	cdmSetResp.Body.Close()
	if cdmSetResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /stream/cache_set cdm-v2 status=%d", cdmSetResp.StatusCode)
	}
	cdmHitResp, err := http.Get(base + "/stream/resolve?drama_id=cdm-v2-test&ep=1&cache_only=1")
	if err != nil {
		t.Fatalf("GET /stream/resolve cdm-v2 cache_only failed: %v", err)
	}
	cdmHitBody, _ := io.ReadAll(cdmHitResp.Body)
	cdmHitResp.Body.Close()
	if !strings.Contains(string(cdmHitBody), `"code":0`) || !strings.Contains(string(cdmHitBody), "https://example.invalid/bak1.mp4") {
		t.Fatalf("expected cdm-v2 cache hit with backup_urls, got %s", string(cdmHitBody))
	}

	// 9. Test /stream/cenc automatic backup CDN fallback when primary CDN returns HTTP 502
	sampleBytes, err := os.ReadFile("D:/vcp/scripts/sample_encrypted.mp4")
	if err != nil {
		t.Logf("sample_encrypted.mp4 not found, skipping backup CDN integration check: %v", err)
		return
	}

	mockCDN := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/primary.mp4" {
			http.Error(w, "upstream 502", http.StatusBadGateway)
			return
		}
		if r.URL.Path == "/backup.mp4" {
			start := 0
			end := len(sampleBytes) - 1
			if rh := r.Header.Get("Range"); strings.HasPrefix(rh, "bytes=") {
				parts := strings.Split(strings.TrimPrefix(rh, "bytes="), "-")
				if len(parts) == 2 {
					if sv, err := strconv.Atoi(parts[0]); err == nil && sv >= 0 {
						start = sv
					}
					if parts[1] != "" {
						if ev, err := strconv.Atoi(parts[1]); err == nil && ev >= start && ev < len(sampleBytes) {
							end = ev
						}
					}
				}
			}
			chunk := sampleBytes[start : end+1]
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(sampleBytes)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(chunk)
			return
		}
		http.NotFound(w, r)
	}))
	defer mockCDN.Close()

	cencURL := base + "/stream/cenc?url=" + url.QueryEscape(mockCDN.URL+"/primary.mp4") +
		"&key=00112233445566778899aabbccddeeff&bu=" + url.QueryEscape(mockCDN.URL+"/backup.mp4")
	cencReq, _ := http.NewRequest("GET", cencURL, nil)
	cencReq.Header.Set("Range", "bytes=0-63")
	cencResp, err := http.DefaultClient.Do(cencReq)
	if err != nil {
		t.Fatalf("GET /stream/cenc fallback request failed: %v", err)
	}
	cencBody, _ := io.ReadAll(cencResp.Body)
	cencResp.Body.Close()
	if cencResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content from /stream/cenc backup fallback, got %d: %s", cencResp.StatusCode, string(cencBody))
	}
	if len(cencBody) != 64 || !bytes.Equal(cencBody[4:8], []byte("ftyp")) {
		t.Fatalf("unexpected fallback bytes len=%d", len(cencBody))
	}
	t.Log("✅ Non-numeric cache_set + /stream/cenc primary-502-to-backup fallback verified")
}

func TestVerifyEd25519Signature(t *testing.T) {
	script := bytes.ReplaceAll(defaultFactoryRules, []byte("\r\n"), []byte("\n"))
	sigHex := "e391161510b94c4c720afbccfd7d299d95200140f251536792d729e4572a803a2268ca44b8afeda648373e8f4cb1cd108f20a2a450cc93dff261c4ff73c1470d"
	pubHex := RuleEnginePublicKeyHex

	pubBytes, _ := hex.DecodeString(pubHex)
	sigBytes, _ := hex.DecodeString(sigHex)

	if len(pubBytes) != 32 || len(sigBytes) != 64 {
		t.Fatalf("Invalid pub/sig lengths: pub=%d, sig=%d", len(pubBytes), len(sigBytes))
	}

	if !VerifyRuleSignature(script, sigHex) {
		t.Fatal("Ed25519 signature verification failed for embedded_rules.js")
	}
	t.Log("✅ Ed25519 Signature Verified for embedded rules")
}

func TestFirstOpenLatencyOptimizations(t *testing.T) {
	srv := GetLocalStreamServer()
	base := srv.GetBaseURL()

	// 1. Prewarm endpoint returns HTTP 200 and loads engine-rules.js
	pwResp, err := http.Get(base + "/client/prewarm")
	if err != nil {
		t.Fatalf("GET /client/prewarm failed: %v", err)
	}
	pwBody, _ := io.ReadAll(pwResp.Body)
	pwResp.Body.Close()
	if pwResp.StatusCode != http.StatusOK || !strings.Contains(string(pwBody), "/rules/engine-rules.js") {
		t.Fatalf("unexpected /client/prewarm response status=%d", pwResp.StatusCode)
	}

	// 2. episode_vids cache_only=1 with drama- prefix does not fail or hit network when uncached
	evResp, err := http.Get(base + "/api/v1/client/episode_vids?cache_only=1&drama_id=drama-9999999999999999999")
	if err != nil {
		t.Fatalf("GET /api/v1/client/episode_vids?cache_only=1 failed: %v", err)
	}
	evBody, _ := io.ReadAll(evResp.Body)
	evResp.Body.Close()
	if evResp.StatusCode != http.StatusOK || !strings.Contains(string(evBody), `"code":0`) {
		t.Fatalf("unexpected cache_only response: %d %s", evResp.StatusCode, string(evBody))
	}

	// 3. Open-ended Range: bytes=0- must hit headCache populated by getOrFetchPreparedMeta (single CDN fetch total)
	_, _, openEnded := parseCencRangeHeader("bytes=0-", 10*1024*1024)
	if !openEnded {
		t.Fatal("expected bytes=0- to parse as openEnded=true")
	}
	_, _, bounded := parseCencRangeHeader("bytes=0-1023", 10*1024*1024)
	if bounded {
		t.Fatal("expected bytes=0-1023 to parse as openEnded=false")
	}

	sampleSize := 2048
	sampleBytes := make([]byte, sampleSize)
	copy(sampleBytes[4:8], []byte("ftyp"))
	copy(sampleBytes[8:12], []byte("isom"))
	copy(sampleBytes[16:20], []byte("moov"))
	sampleBytes[2] = 0x08

	var cdnHits int
	mockCDN := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cdnHits++
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", sampleSize-1, sampleSize))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(sampleBytes)
	}))
	defer mockCDN.Close()

	// Seed a preparedMeta + smaller 512-byte headCache (simulating 512KB meta fetch < 1MB open-ended range)
	candURL := mockCDN.URL + "/open-ended.mp4"
	keyHex := "00112233445566778899aabbccddeeff"
	srv.metaMu.Lock()
	srv.preparedMeta[candURL] = &preparedMetaEntry{prep: &PreparedCenc{}, totalSize: int64(10 * 1024 * 1024)}
	srv.metaMu.Unlock()
	srv.storeHeadCache(candURL+"|"+keyHex, sampleBytes[:512], int64(10*1024*1024))

	cencURL := base + "/stream/cenc?url=" + url.QueryEscape(candURL) + "&key=" + keyHex
	req, _ := http.NewRequest("GET", cencURL, nil)
	req.Header.Set("Range", "bytes=0-")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /stream/cenc open-ended failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || len(body) != 512 || cdnHits != 0 {
		t.Fatalf("expected 0 CDN re-fetches and 512-byte headCache hit, got status=%d len=%d cdnHits=%d", resp.StatusCode, len(body), cdnHits)
	}
	t.Log("✅ First-open latency optimizations (prewarm, cache_only, open-ended headCache hit) verified")
}

func TestFourMBPreloadAndSessionCancellation(t *testing.T) {
	srv := GetLocalStreamServer()
	base := srv.GetBaseURL()

	// Construct a 5 MiB deterministic payload with a valid minimal MP4/CENC header signature
	const totalSize = 5 * 1024 * 1024
	media := make([]byte, totalSize)
	copy(media[0:8], []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p'})
	copy(media[8:12], []byte("isom"))
	// Minimal moov box (24 bytes) + free box up to 512KB
	copy(media[24:32], []byte{0x00, 0x00, 0x00, 0x18, 'm', 'o', 'o', 'v'})
	copy(media[48:56], []byte{0x00, 0x07, 0xFF, 0xD0, 'm', 'd', 'a', 't'})

	var cdnRangeCalls int32
	mockCDN := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&cdnRangeCalls, 1)
		rng := r.Header.Get("Range")
		start, end, _ := parseCencRangeHeader(rng, totalSize)
		if end >= totalSize {
			end = totalSize - 1
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, totalSize))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(media[start : end+1])
	}))
	defer mockCDN.Close()

	candURL := mockCDN.URL + "/preload-4mb.mp4"
	keyHex := "00112233445566778899aabbccddeeff"
	// Seed parsed meta so DecryptCencChunk handles 0-4MiB cleanly in memory without real fMP4 tracks
	srv.metaMu.Lock()
	srv.preparedMeta[candURL] = &preparedMetaEntry{prep: &PreparedCenc{}, totalSize: totalSize}
	srv.metaMu.Unlock()

	cencStreamURL := "/stream/cenc?url=" + url.QueryEscape(candURL) + "&key=" + keyHex
	reqBody, _ := json.Marshal(map[string]interface{}{
		"url":   cencStreamURL,
		"bytes": 4 << 20,
	})
	preResp, err := http.Post(base+"/stream/preload", "application/json", bytes.NewReader(reqBody))
	if err != nil {
		t.Fatalf("POST /stream/preload failed: %v", err)
	}
	var preOut struct {
		OK    bool   `json:"ok"`
		Bytes int    `json:"bytes"`
		Error string `json:"error"`
	}
	_ = json.NewDecoder(preResp.Body).Decode(&preOut)
	preResp.Body.Close()
	if !preOut.OK || preOut.Bytes != (4<<20) {
		t.Fatalf("expected 4 MiB preload success, got %+v", preOut)
	}

	callsBeforeStream := atomic.LoadInt32(&cdnRangeCalls)

	// Open-ended Range: bytes=0- should serve entire 4 MiB straight from headCache with 0 CDN calls
	req0, _ := http.NewRequest("GET", base+cencStreamURL, nil)
	req0.Header.Set("Range", "bytes=0-")
	resp0, err := http.DefaultClient.Do(req0)
	if err != nil {
		t.Fatalf("GET /stream/cenc bytes=0- failed: %v", err)
	}
	body0, _ := io.ReadAll(resp0.Body)
	resp0.Body.Close()
	if resp0.StatusCode != http.StatusPartialContent || len(body0) != (4<<20) {
		t.Fatalf("expected 4 MiB headCache hit, got status=%d len=%d", resp0.StatusCode, len(body0))
	}

	// Mid-head range inside 4 MiB buffer (e.g. 2 MiB - 3 MiB) must also hit RAM with 0 CDN calls
	reqMid, _ := http.NewRequest("GET", base+cencStreamURL, nil)
	reqMid.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", 2<<20, (3<<20)-1))
	respMid, err := http.DefaultClient.Do(reqMid)
	if err != nil {
		t.Fatalf("GET /stream/cenc mid-head range failed: %v", err)
	}
	bodyMid, _ := io.ReadAll(respMid.Body)
	respMid.Body.Close()
	if len(bodyMid) != (1<<20) || atomic.LoadInt32(&cdnRangeCalls) != callsBeforeStream {
		t.Fatalf("expected 0 CDN requests for range inside 4 MiB preloaded headCache, got len=%d deltaCalls=%d",
			len(bodyMid), atomic.LoadInt32(&cdnRangeCalls)-callsBeforeStream)
	}

	// Verify BeginPlaybackSession cancels in-flight requests bound to prior PlaybackContext
	seq1 := srv.BeginPlaybackSession()
	_, ctx1 := srv.PlaybackContext()

	stallStarted := make(chan struct{})
	stallServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(stallStarted)
		<-r.Context().Done()
	}))
	defer stallServer.Close()

	stallURL := stallServer.URL + "/slow.mp4"
	srv.metaMu.Lock()
	srv.preparedMeta[stallURL] = &preparedMetaEntry{prep: &PreparedCenc{}, totalSize: totalSize}
	srv.metaMu.Unlock()

	errCh := make(chan error, 1)
	go func() {
		_, pErr := srv.PreloadCencHead(ctx1, []string{stallURL}, keyHex, 4<<20)
		errCh <- pErr
	}()

	select {
	case <-stallStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for stalled CDN request")
	}

	seq2 := srv.BeginPlaybackSession()
	if seq2 <= seq1 {
		t.Fatalf("expected monotonic playbackSeq > %d, got %d", seq1, seq2)
	}

	select {
	case gotErr := <-errCh:
		if gotErr == nil {
			t.Fatal("expected stalled PreloadCencHead to abort with context error on BeginPlaybackSession")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("BeginPlaybackSession did not cancel in-flight PreloadCencHead in time")
	}
	srv.CancelPlaybackSession()
	if ctx1.Err() != context.Canceled {
		t.Fatalf("expected prior playback context canceled, got %v", ctx1.Err())
	}
	t.Log("✅ 4 MiB loopback RAM preload & Go playback session cascading cancellation verified")
}

func TestFirstEpisodeInstantPlaybackSSRAndCleanUI(t *testing.T) {
	srv := GetLocalStreamServer()
	base := srv.GetBaseURL()

	// 1. Rules script must advertise long Cache-Control
	ruleResp, err := http.Get(base + "/rules/engine-rules.js")
	if err != nil {
		t.Fatalf("GET /rules/engine-rules.js failed: %v", err)
	}
	_, _ = io.Copy(io.Discard, ruleResp.Body)
	ruleResp.Body.Close()
	if cc := ruleResp.Header.Get("Cache-Control"); !strings.Contains(cc, "max-age=") {
		t.Fatalf("expected cacheable /rules/engine-rules.js, got Cache-Control=%q", cc)
	}

	// 2. Seed vidListCache + globalTTLCache + headCache to simulate warmed Episode 1
	testSid := "7799112233445566778"
	testDramaID := "drama-" + testSid
	vidListCacheMu.Lock()
	vidListCache[testSid] = []string{"v-ep1-001", "v-ep2-002"}
	vidListCacheMu.Unlock()
	defer func() {
		vidListCacheMu.Lock()
		delete(vidListCache, testSid)
		vidListCacheMu.Unlock()
	}()

	candURL := "http://127.0.0.1:1/ssr-prewarm-ep1.mp4"
	keyHex := "00112233445566778899aabbccddeeff"
	srv.metaMu.Lock()
	srv.preparedMeta[candURL] = &preparedMetaEntry{prep: &PreparedCenc{}, totalSize: 4 << 20}
	srv.metaMu.Unlock()
	srv.storeHeadCache(candURL+"|"+keyHex, make([]byte, 1024), 4<<20)
	globalTTLCache.SetWithMetadata(
		testDramaID,
		1,
		map[string]string{"1080P": candURL},
		map[string]string{"1080P": "h264"},
		nil,
		keyHex,
		time.Hour,
	)

	// 3. Request /player/theater and verify SSR injection + absence of noisy geek loading copy
	pResp, err := http.Get(base + "/player/theater?drama_id=" + url.QueryEscape(testDramaID) + "&ep=1&title=test")
	if err != nil {
		t.Fatalf("GET /player/theater failed: %v", err)
	}
	htmlBytes, _ := io.ReadAll(pResp.Body)
	pResp.Body.Close()
	htmlStr := string(htmlBytes)

	for _, forbidden := range []string{
		"方案 A 客户端直拉",
		"正在启动去中心化直拉引擎",
		"正在激活独立匿名直拉通道",
		"正在获取剧集加密播放索引",
		"正在启动 HEVC 软解视觉管线",
		"status-badge",
	} {
		if strings.Contains(htmlStr, forbidden) {
			t.Fatalf("player HTML still contains noisy UI string %q", forbidden)
		}
	}
	for _, required := range []string{
		"scheduleDelayedLoader",
		"loadeddata",
		"v-ep1-001",
		"ssr-prewarm-ep1.mp4",
	} {
		if !strings.Contains(htmlStr, required) {
			t.Fatalf("player HTML missing fast-start / SSR string %q", required)
		}
	}

	// 4. Verify RequestDramaPrewarm isolates prewarm context from active playback context & /client/prewarm exposes __fmPreloadDrama
	srv.BeginPlaybackSession()
	_, activePbCtx := srv.PlaybackContext()

	if !srv.RequestDramaPrewarm("hover-drama-1", "测试剧一", 1) {
		t.Fatal("expected first RequestDramaPrewarm to be accepted")
	}
	if srv.RequestDramaPrewarm("hover-drama-1", "测试剧一", 1) {
		t.Fatal("expected duplicate RequestDramaPrewarm within 2m to be deduplicated")
	}
	pwCtx1 := srv.PrewarmContext()
	if !srv.RequestDramaPrewarm("hover-drama-2", "测试剧二", 1) {
		t.Fatal("expected second RequestDramaPrewarm for different drama to succeed")
	}
	if pwCtx1.Err() != context.Canceled {
		t.Fatalf("expected superseded prewarmCtx to be canceled, got %v", pwCtx1.Err())
	}
	if activePbCtx.Err() != nil {
		t.Fatalf("hover prewarm must NEVER cancel active playback session, got %v", activePbCtx.Err())
	}

	taskResp, err := http.Get(base + "/api/v1/client/prewarm_task")
	if err != nil {
		t.Fatalf("GET /api/v1/client/prewarm_task failed: %v", err)
	}
	var taskOut struct {
		HasTask bool   `json:"has_task"`
		DramaID string `json:"drama_id"`
		Episode int    `json:"episode"`
	}
	_ = json.NewDecoder(taskResp.Body).Decode(&taskOut)
	taskResp.Body.Close()
	if !taskOut.HasTask || taskOut.DramaID != "hover-drama-2" || taskOut.Episode != 1 {
		t.Fatalf("unexpected prewarm task payload: %+v", taskOut)
	}

	pwPageResp, err := http.Get(base + "/client/prewarm")
	if err != nil {
		t.Fatalf("GET /client/prewarm failed: %v", err)
	}
	pwHTML, _ := io.ReadAll(pwPageResp.Body)
	pwPageResp.Body.Close()
	if !strings.Contains(string(pwHTML), "__fmPreloadDrama") || !strings.Contains(string(pwHTML), "/api/v1/client/prewarm_task") {
		t.Fatal("/client/prewarm missing __fmPreloadDrama worker logic")
	}
	t.Log("✅ Instant first-episode SSR boot, clean UI & isolated hover prewarm pipeline verified")
}

func TestUpcomingEpisodesSlidingWindowPrewarm(t *testing.T) {
	srv := GetLocalStreamServer()
	if srv == nil {
		t.Fatal("local stream server is nil")
	}

	// 1. Setup mock stream in TTL cache for upcoming ep 2
	mockURL := "http://127.0.0.1:1/upcoming-ep2.mp4"
	globalTTLCache.SetWithMetadata("99887766", 2, map[string]string{
		"720P": mockURL,
	}, map[string]string{
		"720P": "h264",
	}, nil, "c67ed4e1da91372f293f3cb9c7243be8", 2*time.Hour)

	// 2. Call PrewarmUpcomingEpisodes with a short context
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	// Should not panic, gracefully handles mock URLs
	srv.PrewarmUpcomingEpisodes(ctx, "drama-99887766", "99887766", 1, 1)

	// Verify TTL cache still retains ep 2
	cached, ok := globalTTLCache.Get("99887766", 2)
	if !ok || cached == nil {
		t.Fatal("expected upcoming ep 2 to exist in TTL cache")
	}
	if cached.Streams["720P"] != mockURL {
		t.Fatalf("unexpected stream URL in TTL cache: %s", cached.Streams["720P"])
	}

	// 3. Test PrefetchDramaEpisodes wrapper doesn't panic on invalid inputs
	PrefetchDramaEpisodes(0, 0, 0)
	PrefetchDramaEpisodes(-1, -1, -1)
	PrefetchDramaEpisodes(99887766, 1, 2)

	t.Log("✅ Upcoming episodes sliding window lookahead prewarm verified")
}
