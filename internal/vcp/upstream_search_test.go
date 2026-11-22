package vcp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNormalizeSearchCoverURL(t *testing.T) {
	heic := "https://p3-reading-sign.fqnovelpic.com/novel-pic/719d6d6b2ff2965780dcf100d8673602~tplv-81nmtwyey9-superreso-aifit:600:0.heic?lk3s=ae45642e&x-expires=1799553321&x-signature=abc"
	got := normalizeSearchCoverURL(heic)
	want := "https://p3-novel.byteimg.com/novel-pic/719d6d6b2ff2965780dcf100d8673602~tplv-shrink:640:0.image"
	if got != want {
		t.Fatalf("normalizeSearchCoverURL(heic) = %q, want %q", got, want)
	}

	jpg := "https://p3-novel.byteimg.com/novel-pic/1c7d15179eb825dfa5abf74668a7c7d6~tplv-shrink:640:0.image"
	if got2 := normalizeSearchCoverURL(jpg); got2 != jpg {
		t.Fatalf("normalizeSearchCoverURL(jpg) = %q, want %q", got2, jpg)
	}
}

func TestUpstreamSearchCommitAndWorkerPage(t *testing.T) {
	srv := GetLocalStreamServer()
	reqID := "test-srch-1"
	ch := srv.RegisterPendingSearch(reqID)
	defer srv.CancelPendingSearch(reqID)

	body, _ := json.Marshal(map[string]any{
		"req_id": reqID,
		"items": []UpstreamSearchItem{
			{
				SeriesID:     "7677895802567543870",
				Title:        "子孙灭族之夜：我一人镇压世间敌",
				CoverURL:     "https://p3-reading-sign.fqnovelpic.com/novel-pic/719d6d6b2ff2965780dcf100d8673602~tplv-81nmtwyey9-superreso-aifit:600:0.heic?lk3s=1",
				Category:     "玄幻",
				Tags:         []string{"玄幻", "异界"},
				EpisodeCount: 104,
				PlayCount:    5532363,
				Description:  "4319万热度",
			},
			{
				SeriesID: "bad-id",
				Title:    "invalid",
			},
		},
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/client/search_commit", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.handleSearchCommit(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("handleSearchCommit status = %d, want 200", rec.Code)
	}

	select {
	case res := <-ch:
		if res.Err != "" {
			t.Fatalf("unexpected err: %s", res.Err)
		}
		if len(res.Items) != 1 {
			t.Fatalf("got %d items, want 1", len(res.Items))
		}
		got := res.Items[0]
		if got.ID != 7677895802567543870 || got.CloudDramaID != "7677895802567543870" {
			t.Fatalf("unexpected IDs: %+v", got)
		}
		if got.EpisodeCount != 104 || !strings.HasSuffix(got.CoverURL, "~tplv-shrink:640:0.image") {
			t.Fatalf("unexpected drama metadata: %+v", got)
		}
		if saved := GetDrama(got.ID); saved == nil || saved.Title != got.Title {
			t.Fatalf("expected drama to be saved in cache")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for search commit")
	}

	wReq := httptest.NewRequest(http.MethodGet, "/client/search-worker?req_id=r1&q=%E5%AD%90%E5%AD%99%E7%81%AD%E6%97%8F", nil)
	wRec := httptest.NewRecorder()
	srv.handleSearchWorkerPage(wRec, wReq)
	if wRec.Code != http.StatusOK {
		t.Fatalf("handleSearchWorkerPage status = %d, want 200", wRec.Code)
	}
	htmlBody := wRec.Body.String()
	if !strings.Contains(htmlBody, "buildSearchRequest") || !strings.Contains(htmlBody, "子孙灭族") {
		t.Fatalf("search worker template missing expected markers")
	}
}
