package app

import (
	"context"
	"testing"
	"time"

	"netease-music-mygo/internal/vcp"
)

func TestLiveAndRadioHelpers(t *testing.T) {
	if got := formatOnlineCount(134685); got != "13.5万" {
		t.Fatalf("formatOnlineCount(134685) = %q, want 13.5万", got)
	}
	if got := formatOnlineCount(842); got != "842" {
		t.Fatalf("formatOnlineCount(842) = %q, want 842", got)
	}

	r := biliLiveRoom{
		UserCover: "http://i0.hdslb.com/bfs/live/a.jpg",
		Cover:     "https://i0.hdslb.com/bfs/live/b.jpg",
	}
	if got := r.bestCover(); got != "https://i0.hdslb.com/bfs/live/a.jpg" {
		t.Fatalf("bestCover() = %q, want https upgraded user_cover", got)
	}

	st := radioStation{
		URL:         "http://example.com/raw",
		URLResolved: "http://example.com/resolved",
	}
	if got := st.streamURL(); got != "http://example.com/resolved" {
		t.Fatalf("streamURL() = %q, want resolved", got)
	}
}

func TestLiveBilibiliAndRadioBrowserAPIs(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	rooms, err := fetchBiliLiveRooms(ctx, 5, 0, 1)
	if err != nil {
		t.Fatalf("fetchBiliLiveRooms failed: %v", err)
	}
	if len(rooms) == 0 {
		t.Fatal("expected at least 1 Bilibili live room")
	}
	if rooms[0].RoomID == 0 || rooms[0].Title == "" || rooms[0].bestCover() == "" {
		t.Fatalf("unexpected room payload: %+v", rooms[0])
	}

	streamURL, err := fetchBiliLivePlayURL(ctx, rooms[0].RoomID)
	if err != nil {
		t.Fatalf("fetchBiliLivePlayURL(%d) failed: %v", rooms[0].RoomID, err)
	}
	if streamURL == "" {
		t.Fatal("expected non-empty Bilibili live stream URL")
	}

	stations, err := fetchRadioStations(ctx, "tag=talk", 0)
	if err != nil {
		t.Fatalf("fetchRadioStations(tag=talk) failed: %v", err)
	}
	if len(stations) == 0 {
		t.Fatal("expected at least 1 Radio Browser talk station")
	}
	if stations[0].Name == "" || stations[0].streamURL() == "" {
		t.Fatalf("unexpected station payload: %+v", stations[0])
	}

	tvChannels, err := vcp.FetchVodLive(ctx, "https://open.flashvcp.org")
	if err != nil {
		t.Fatalf("vcp.FetchVodLive failed: %v", err)
	}
	if len(tvChannels) == 0 {
		t.Fatal("expected at least 1 TV live channel from gateway")
	}
	if tvChannels[0].ChannelID == "" || tvChannels[0].Title == "" || tvChannels[0].StreamURL == "" {
		t.Fatalf("gateway TV channel fields failed to unmarshal: %+v", tvChannels[0])
	}
}
