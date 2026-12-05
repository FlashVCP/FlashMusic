package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Node-center actions write only the matching live trial's input, before and after a network switch.
func TestNodeRTCTrialActions(t *testing.T) {
	dir := t.TempDir()
	a := newTestApp()
	writeState := func(phase string) {
		t.Helper()
		state := `{"version":1,"runId":"flashrtc-task1-current","phase":"` + phase + `"}`
		if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(state), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeState("standby")
	view := ui.NewTester(func(c *ui.Context) { a.drawNodeRTCTrial(c, dir) }, 740, 330)
	if err := view.Click("确认热点能上网"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "network-confirmed.flashrtc-task1-current")); err != nil {
		t.Fatal(err)
	}
	writeState("waiting_mac")
	view.Frame()
	if err := view.Click("取消测试"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "cancel.flashrtc-task1-current")); err != nil {
		t.Fatal(err)
	}
}

// A malformed run ID cannot generate a control file outside the prepared trial directory.
func TestNodeRTCTrialRejectsUnsafeRunID(t *testing.T) {
	dir := t.TempDir()
	if err := writeRTCTrialCommand(dir, "../other-run", "cancel"); err == nil {
		t.Fatal("accepted an unsafe run ID")
	}
}

// Both entry points require opening diagnostics before they can confirm a prepared trial.
func TestNodeRTCTrialDiagnosticNavigation(t *testing.T) {
	for _, standalone := range []bool{false, true} {
		dir := t.TempDir()
		t.Setenv("FLASHMUSIC_RTC_TRIAL_DIR", dir)
		if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(
			`{"version":1,"runId":"flashrtc-task1-navigation","phase":"standby"}`), 0600); err != nil {
			t.Fatal(err)
		}
		a := newTestApp()
		a.route = route{page: pageNodeBoard}
		destination := a.view
		width := 1280
		if standalone {
			destination = a.nodeCenterWindowView
			width = 760
		}
		view := ui.NewTester(destination, width, 1400)
		if err := view.Click("确认热点能上网"); err == nil {
			t.Fatal("overview exposed the trial control")
		}
		if err := view.Click("高级诊断 ▾"); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		if err := view.Click("确认热点能上网"); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, "network-confirmed.flashrtc-task1-navigation")); err != nil {
			t.Fatal(err)
		}
		a.closeNodeService()
	}
}
