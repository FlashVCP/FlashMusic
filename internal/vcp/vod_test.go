package vcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The desktop's catalog keeps the selected site's filters and never shows a substituted title.
func TestVodStationCatalogAndDetail(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.UserAgent() != "FlashVCP-Desktop/1.0" {
			t.Errorf("wrong desktop GET: method=%s user-agent=%q", r.Method, r.UserAgent())
		}
		q := r.URL.Query()
		switch r.URL.Path {
		case "/api/v1/vod/home":
			if q.Get("lite") != "1" || q.Get("category") != "电视剧" || q.Get("search") != "片 名&夜" || q.Get("page") != "2" || q.Get("limit") != "60" || q.Has("all") {
				t.Errorf("incorrect catalog query: %v", q)
			}
			w.Write([]byte(`{"code":0,"data":{"list":[{"vodId":"wanted","title":"片 名","coverUrl":"/cover.jpg","year":"2026","episodes":[{"episodeNumber":1,"title":"第一集"}]}],"total":98}}`))
		case "/api/v1/vod/detail":
			if q.Get("vodId") != "wanted" {
				t.Errorf("incorrect detail id: %v", q)
			}
			w.Write([]byte(`{"code":0,"data":{"vodId":"different","title":"别的片"}}`))
		default:
			t.Errorf("incorrect API: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ctx := context.Background()
	page, err := FetchVodPage(ctx, server.URL, "电视剧", " 片 名&夜 ", 2, 60)
	if err != nil || page.Total != 98 || len(page.List) != 1 || page.List[0].ID != "wanted" || page.List[0].Cover != "/cover.jpg" || page.List[0].Year != "2026" || len(page.List[0].Episodes) != 1 || page.List[0].Episodes[0].Number != 1 {
		t.Fatalf("page=%+v error=%v", page, err)
	}
	if item, err := FetchVodDetail(ctx, server.URL, "wanted"); err == nil || item != nil {
		t.Fatal("accepted a response for a different title")
	}
}

// The client preserves server episode identities and accepts sites with a single feature stream.
func TestVodStationDetailLines(t *testing.T) {
	for _, tc := range []struct {
		name, media, site string
		episode           int
	}{
		{"explicit lines", `"sources":[{"site":"relay-a","siteName":"主线","episodes":[{"episodeNumber":8,"title":"第八集","streamUrl":"https://media.example/episode.mp4"}]}]`, "relay-a", 8},
		{"top-level episodes", `"episodes":[{"episodeNumber":8,"title":"第八集","streamUrl":"https://media.example/episode.mp4"}]`, "default", 8},
		{"single feature", `"streamUrl":"https://media.example/episode.mp4"`, "default", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/vod/detail" || r.URL.Query().Get("vodId") != "hgv:455110" {
					t.Errorf("incorrect detail request: %s", r.URL)
				}
				fmt.Fprintf(w, `{"code":0,"data":{"vodId":"hgv:455110","title":"影片",%s}}`, tc.media)
			}))
			defer server.Close()
			item, err := FetchVodDetail(context.Background(), server.URL, "hgv:455110")
			if err != nil || item == nil || len(item.Sources) != 1 || item.Sources[0].Site != tc.site {
				t.Fatalf("detail=%+v error=%v", item, err)
			}
			line := item.Sources[0]
			if len(line.Episodes) != 1 || line.Episodes[0].Number != tc.episode || line.Episodes[0].URL != "https://media.example/episode.mp4" {
				t.Fatalf("unexpected episodes: %+v", line.Episodes)
			}
		})
	}
}

// Leaving the page cancels the selected Station's in-flight catalog request.
func TestVodStationRequestCancellation(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := FetchVodPage(ctx, server.URL, "全部", "", 1, 60)
		done <- err
	}()
	select {
	case <-started:
		cancel()
	case err := <-done:
		t.Fatalf("request ended before reaching the Station: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("request did not reach the Station")
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("want context cancellation, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation did not stop the request")
	}
}

// A catalog redirect may neither switch stations nor silently deliver data from another route.
func TestVodStationDoesNotFollowRedirect(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("redirect reached a different station")
	}))
	defer other.Close()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("search") {
		case "other":
			http.Redirect(w, r, other.URL+"/api/v1/vod/home", http.StatusFound)
		case "same":
			http.Redirect(w, r, "/alternate", http.StatusFound)
		default:
			t.Error("redirect reached an alternate route")
			w.Write([]byte(`{"code":0,"data":{"list":[],"total":0}}`))
		}
	}))
	defer server.Close()
	for _, search := range []string{"other", "same"} {
		if _, err := FetchVodPage(context.Background(), server.URL, "全部", search, 1, 60); err == nil {
			t.Errorf("accepted %s redirect", search)
		}
	}
}
