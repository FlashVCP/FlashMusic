package player

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"netease-music-mygo/internal/netease"
)

func TestStartDownloadWithHeadRangeResume(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 64*1024) // 1 MB
	var rangeSeen atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng := r.Header.Get("Range")
		if rng == "bytes=524288-" {
			rangeSeen.Store(true)
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 524288-%d/%d", len(payload)-1, len(payload)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(payload[524288:])
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dl := startDownloadWithHead(srv.URL, int64(len(payload)), nil, nil, nil, payload[:524288], false)
	defer dl.Close()

	if got := dl.waitFor(int64(len(payload))); got != int64(len(payload)) {
		t.Fatalf("expected %d bytes, got %d", len(payload), got)
	}
	if !rangeSeen.Load() {
		t.Fatalf("expected Range resume request bytes=524288-")
	}
	got := dl.peek(0, len(payload))
	if !bytes.Equal(got, payload) {
		t.Fatalf("downloaded payload mismatch after Range resume")
	}
}

func TestStartDownloadWithHead200FallbackSkipsHead(t *testing.T) {
	payload := bytes.Repeat([]byte("abcdefghij"), 60*1024) // 600 KB
	headLen := 512 << 10

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dl := startDownloadWithHead(srv.URL, int64(len(payload)), nil, nil, nil, payload[:headLen], false)
	defer dl.Close()

	if got := dl.waitFor(int64(len(payload))); got != int64(len(payload)) {
		t.Fatalf("expected %d bytes, got %d", len(payload), got)
	}
	got := dl.peek(0, len(payload))
	if !bytes.Equal(got, payload) {
		t.Fatalf("downloaded payload mismatch when server ignored Range")
	}
}

func TestPrefetchStoreIntentAndHeadLifecycle(t *testing.T) {
	store := newPrefetchStore()
	tr := netease.Track{ID: 123456, Name: "Test Song"}
	st := &netease.Stream{URL: "https://example.com/1.flac", Level: "lossless", Type: "flac"}

	store.putIntent(tr, "lossless", st)
	gotSt, ok := store.getIntent(tr, "lossless")
	if !ok || gotSt.URL != st.URL {
		t.Fatalf("expected prefetched intent hit, got ok=%v st=%+v", ok, gotSt)
	}

	head := []byte("fLaC-test-head")
	store.putHead(tr, "lossless", head, 1024000, false)
	if !store.hasHead(tr, "lossless") {
		t.Fatalf("expected hasHead true")
	}
	gotHead, total, complete, ok := store.takeHead(tr, "lossless")
	if !ok || !bytes.Equal(gotHead, head) || total != 1024000 || complete {
		t.Fatalf("unexpected takeHead result: ok=%v len=%d total=%d complete=%v", ok, len(gotHead), total, complete)
	}
	// takeHead consumes the head slice
	if store.hasHead(tr, "lossless") {
		t.Fatalf("expected head to be consumed after takeHead")
	}

	store.invalidate(tr, "lossless")
	if _, ok := store.getIntent(tr, "lossless"); ok {
		t.Fatalf("expected intent to be invalidated")
	}
	_ = time.Millisecond
}
