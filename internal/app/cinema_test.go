package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/vcp"
)

// Failed lines with different episode order or missing episodes must never change the selected episode.
func TestCinemaFallbackKeepsEpisodeAndPosition(t *testing.T) {
	state := cinemaState{
		episode: 3, line: 0, position: 42.5,
		detail: &vcp.VodItem{Sources: []vcp.VodLine{
			{Episodes: []vcp.VodEpisode{{Number: 1, URL: "https://primary.example/1"}, {Number: 3, URL: "https://primary.example/3"}}},
			{Episodes: []vcp.VodEpisode{{Number: 2, URL: "https://missing.example/2"}}},
			{Episodes: []vcp.VodEpisode{{Number: 3, URL: "https://backup.example/3"}, {Number: 1, URL: "https://backup.example/1"}}},
		}},
	}
	next := state.nextLine()
	if next != 2 || state.stream(next, state.episode) != "https://backup.example/3" || state.position != 42.5 {
		t.Fatalf("next=%d ep=%d resume=%v", next, state.episode, state.position)
	}
	state.failed = map[int]bool{state.line: true}
	state.line = next
	if state.nextLine() != -1 {
		t.Fatal("retry looped back to a failed line")
	}
}

// Resume records survive reopen and are isolated even when two sites share the same VOD ID.
func TestCinemaResumeIsStationScoped(t *testing.T) {
	path := t.TempDir() + "/progress.json"
	keyA := cinemaScope("https://a.example") + "/same"
	keyB := cinemaScope("https://b.example") + "/same"
	records := map[string]cinemaResume{keyA: {Episode: 3, Seconds: 42.5}}
	if err := saveCinemaJSON(path, records); err != nil {
		t.Fatal(err)
	}
	var restored map[string]cinemaResume
	if err := loadCinemaJSON(path, &restored); err != nil {
		t.Fatal(err)
	}
	if restored[keyA].Episode != 3 || restored[keyA].Seconds != 42.5 || restored[keyB].Episode != 0 {
		t.Fatalf("unexpected records: %+v", restored)
	}
}

// Clicking a Station film opens that title, and returning leaves the same catalog in place.
func TestCinemaCardOpensSelectedVod(t *testing.T) {
	a := newTestApp()
	a.route = route{page: pageCinema}
	a.cinema.endpoint = vcp.GetStationEndpoint()
	a.cinema.list = []vcp.VodItem{
		{ID: "first", Title: "First film"},
		{ID: "target", Title: "Target film"},
	}
	tester := ui.NewTester(a.cinemaPage, 1000, 700)
	if err := tester.Click("Target film"); err != nil {
		t.Fatal(err)
	}
	if a.cinema.selected == nil || a.cinema.selected.ID != "target" {
		t.Fatalf("selected = %+v", a.cinema.selected)
	}
	if err := tester.Click("返回片单"); err != nil {
		t.Fatal(err)
	}
	if a.cinema.selected != nil || len(a.cinema.list) != 2 {
		t.Fatalf("returned with selected = %+v, %d items", a.cinema.selected, len(a.cinema.list))
	}
}
