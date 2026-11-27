package vcp

import (
	"context"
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
	res, err := ResolveLocalDramaStreamWithFallback(ctx, 7709114780467858456, 1, vid)
	if err != nil {
		t.Fatalf("ResolveLocalDramaStreamWithFallback failed: %v", err)
	}
	t.Logf("✅ Tier 0 Stream resolved! Source: %s, Streams: %d, DefaultQuality: %s, KeyHex: %s",
		res.Source, len(res.Streams), res.DefaultQuality, res.ContentKeyHex)
	if res.Source != "Tier0-LocalCompanion" {
		t.Errorf("expected Source == Tier0-LocalCompanion, got %s", res.Source)
	}
	if len(res.Streams) == 0 {
		t.Errorf("expected streams > 0")
	}
	if res.ContentKeyHex == "" {
		t.Errorf("expected ContentKeyHex not empty")
	}
}
