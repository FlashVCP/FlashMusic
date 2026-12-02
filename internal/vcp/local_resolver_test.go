package vcp

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestLocalResolverWaterfallEngine(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 1. Test invalid drama ID
	res, err := ResolveLocalDramaStreamWithFallback(ctx, 0, 1, "")
	if err == nil {
		t.Fatalf("expected error for invalid drama ID 0, got %v", res)
	}

	// 2. Test parseVideoModelToStreamResult with synthetic payload containing encrypted spade_a
	syntheticModel := map[string]interface{}{
		"video_list": []interface{}{
			map[string]interface{}{
				"main_url":   "https://v3-default.fqnovel.com/video/stream1080.mp4",
				"codec_type": "h264",
				"vheight":    1080.0,
				"definition": "1080p",
				"encrypt_info": map[string]interface{}{
					"spade_a": "zuMtm1TjLZpX4i6bVOIumFXgLJlW4CyaV+MtmVbjLZhR4A==",
					"kid":     "k-mock-1",
				},
			},
			map[string]interface{}{
				"main_url":   "https://v3-default.fqnovel.com/video/stream720.mp4",
				"codec_type": "bytevc1",
				"vheight":    720.0,
				"definition": "720p",
			},
		},
	}

	streamRes := parseVideoModelToStreamResult(syntheticModel, "7701935931787316286", 1)
	if streamRes == nil {
		t.Fatalf("parseVideoModelToStreamResult returned nil")
	}
	if streamRes.DefaultQuality != "1080P" {
		t.Errorf("expected DefaultQuality 1080P, got %s", streamRes.DefaultQuality)
	}
	if streamRes.Streams["1080P"] != "https://v3-default.fqnovel.com/video/stream1080.mp4" {
		t.Errorf("unexpected 1080P stream: %s", streamRes.Streams["1080P"])
	}
	if streamRes.ContentKeyHex == "" {
		t.Errorf("expected non-empty ContentKeyHex derived from spade_a")
	}
	t.Logf("✅ parseVideoModelToStreamResult verified: defaultQuality=%s, keyHex=%s, streams=%d",
		streamRes.DefaultQuality, streamRes.ContentKeyHex, len(streamRes.Streams))

	// 3. Verify Memory Cache fast-path
	globalTTLCache.SetWithMetadata("test-cache-sid", 1, streamRes.Streams, streamRes.Codecs, streamRes.BackupURLs, streamRes.ContentKeyHex, 1*time.Hour)
	cachedRes, err := ResolveLocalDramaStreamWithFallback(ctx, 0, 1, "")
	// When cache sid matches via numeric conversion:
	globalTTLCache.SetWithMetadata("123456", 1, streamRes.Streams, streamRes.Codecs, streamRes.BackupURLs, streamRes.ContentKeyHex, 1*time.Hour)
	cachedRes, err = ResolveLocalDramaStreamWithFallback(ctx, 123456, 1, "")
	if err != nil || cachedRes == nil {
		t.Fatalf("expected cache hit for drama 123456 ep 1, got err: %v", err)
	}
	if !cachedRes.Cached {
		t.Errorf("expected cachedRes.Cached == true")
	}
	t.Logf("✅ Memory TTL cache fast-path verified (0ms hit)")
}

func TestTier0LocalCompanionResolution(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	const vid = "7709114791150767128"
	// Direct verification of L2 Native .SO companion
	res0, err0 := resolveTier0LocalCompanion(ctx, vid, "7709114780467858456", 1)
	if err0 == nil && res0 != nil {
		t.Logf("✅ L2 Native .SO Companion verified: Tier=%s Source=%s, Streams=%d",
			res0.ResolvedTier, res0.Source, len(res0.Streams))
		if res0.ResolvedTier != "L2_NATIVE_SO" {
			t.Errorf("expected ResolvedTier == L2_NATIVE_SO, got %s", res0.ResolvedTier)
		}
	} else {
		t.Logf("ℹ️ local companion direct test skipped: %v", err0)
	}

	// Waterfall resolution verification (should resolve via L1, L2, or L3)
	res, err := ResolveLocalDramaStreamWithFallback(ctx, 7709114780467858456, 1, vid)
	if err != nil {
		t.Fatalf("ResolveLocalDramaStreamWithFallback failed: %v", err)
	}
	t.Logf("✅ Ladder Stream resolved! Tier: %s, Source: %s, Streams: %d, DefaultQuality: %s, KeyHex: %s",
		res.ResolvedTier, res.Source, len(res.Streams), res.DefaultQuality, res.ContentKeyHex)
	if res.ResolvedTier == "" {
		t.Errorf("expected non-empty ResolvedTier")
	}
	if len(res.Streams) == 0 {
		t.Errorf("expected streams > 0")
	}
	if res.ContentKeyHex == "" {
		t.Errorf("expected ContentKeyHex not empty")
	}
}

func TestEpisode128Resolution(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	dramaID := int64(7711747072818416665)
	epNum := 128

	vids, vErr := FetchDramaEpisodeVIDs("7711747072818416665")
	t.Logf("FetchDramaEpisodeVIDs result: len=%d, err=%v", len(vids), vErr)
	if len(vids) >= epNum {
		t.Logf("VID for ep 128: %s", vids[epNum-1])
	}

	// Test resolution with empty vid (should dynamically fetch from Station Gateway and resolve)
	res, err := ResolveLocalDramaStreamWithFallback(ctx, dramaID, epNum, "")
	if err != nil {
		t.Fatalf("ResolveLocalDramaStreamWithFallback failed for drama %d ep %d: %v", dramaID, epNum, err)
	}
	t.Logf("✅ EP 128 Stream resolved successfully! Source: %s, Streams: %d, DefaultQuality: %s, KeyHex: %s",
		res.Source, len(res.Streams), res.DefaultQuality, res.ContentKeyHex)
	if len(res.Streams) == 0 {
		t.Fatalf("expected non-empty streams for EP 128")
	}
	if res.Episode != 128 {
		t.Errorf("expected Episode == 128, got %d", res.Episode)
	}

	// Also verify Tier 4 Station Gateway standalone fallback
	httpClient := &http.Client{Timeout: 10 * time.Second}
	sr4, err4 := resolveTier4StationGateway(ctx, httpClient, dramaID, epNum, "7711747145245674521")
	if err4 != nil {
		t.Fatalf("resolveTier4StationGateway failed: %v", err4)
	}
	t.Logf("✅ Tier 4 Gateway standalone fallback verified for EP 128: streams=%d, keyHex=%s", len(sr4.Streams), sr4.ContentKeyHex)
}

func TestParseVideoModelFiltersBytevc2InVideoMeta(t *testing.T) {
	model := map[string]interface{}{
		"video_list": []interface{}{
			map[string]interface{}{
				"main_url": "https://cdn.example.com/1080_vvc.mp4",
				"video_meta": map[string]interface{}{
					"definition": "1080p",
					"vwidth":     float64(1920),
					"vheight":    float64(1080),
					"codec_type": "bytevc2",
				},
			},
			map[string]interface{}{
				"main_url": "https://cdn.example.com/1080_hevc.mp4",
				"video_meta": map[string]interface{}{
					"definition": "1080p",
					"vwidth":     float64(1920),
					"vheight":    float64(1080),
					"codec_type": "bytevc1",
				},
			},
		},
	}
	sr := parseVideoModelToStreamResult(model, "123", 1)
	if sr == nil || sr.Streams["1080P"] != "https://cdn.example.com/1080_hevc.mp4" || sr.Codecs["1080P"] != "hevc" {
		t.Fatalf("expected bytevc2 to be filtered out in favor of hevc, got: %+v", sr)
	}
}

func TestBytevc2DowngradeTo58032Ep7(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	sr, err := ResolveLocalDramaStreamWithFallback(ctx, 7704627943187696665, 7, "7704627950880050200")
	if err != nil {
		t.Fatalf("resolve failed: %v", err)
	}
	if !hasCompatibleCodec(sr) || sr.Codecs[sr.DefaultQuality] == "bytevc2" {
		t.Fatalf("expected non-bytevc2 codec after 58032 downgrade, got codecs=%+v", sr.Codecs)
	}
	t.Logf("✅ Resolved ep 7: tier=%s defaultQ=%s codec=%s", sr.ResolvedTier, sr.DefaultQuality, sr.Codecs[sr.DefaultQuality])
}
