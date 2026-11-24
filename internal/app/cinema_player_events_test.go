package app

import (
	"math"
	"testing"
)

// A stale page cannot change the active attempt even if its sequence is newer.
func TestCinemaBindingRejectsSupersededAndOutOfOrderReports(t *testing.T) {
	binding := cinemaPlaybackBinding{token: "current", episode: 7, line: 1}
	progress := cinemaReport{Sequence: 5, Event: "progress", Seconds: 16.75, Ready: true, Playing: true}
	if !binding.acceptReport("current", 7, 1, progress) {
		t.Fatal("current report should be accepted")
	}
	if binding.acceptReport("current", 7, 1, progress) {
		t.Fatal("duplicate sequence was accepted")
	}
	progress.Sequence = 4
	if binding.acceptReport("current", 7, 1, progress) {
		t.Fatal("earlier sequence was accepted")
	}
	progress.Sequence = 20
	if binding.acceptReport("old", 7, 1, progress) ||
		binding.acceptReport("current", 6, 1, progress) ||
		binding.acceptReport("current", 7, 0, progress) {
		t.Fatal("report from a different attempt was accepted")
	}
	progress.Sequence = 6
	if !binding.acceptReport("current", 7, 1, progress) {
		t.Fatal("rejecting stale reports advanced the current sequence")
	}
}

// A user pause holds the selected line and leaves a later valid retry possible.
func TestCinemaBindingKeepsPauseAndAcceptsOneActiveFailure(t *testing.T) {
	binding := cinemaPlaybackBinding{token: "current", episode: 7, line: 1}
	pause := cinemaReport{Sequence: 1, Event: "pause", Seconds: 27, Ready: true}
	if !binding.acceptReport("current", 7, 1, pause) || !binding.paused {
		t.Fatal("user pause was not stored")
	}
	failure := cinemaReport{Sequence: 2, Event: "failed", Seconds: 27, Ready: true}
	if binding.acceptReport("current", 7, 1, failure) {
		t.Fatal("an inactive failure would trigger a line change")
	}
	failure.Sequence++
	failure.Playing = true
	if !binding.acceptReport("current", 7, 1, failure) || binding.paused {
		t.Fatal("active failure after a resumed play should trigger fallback")
	}
	failure.Sequence++
	if binding.acceptReport("current", 7, 1, failure) {
		t.Fatal("the failed attempt emitted a second fallback decision")
	}
}

// Invalid observations must not advance the accepted sequence or confirm progress.
func TestCinemaBindingRejectsUnknownAndInvalidReports(t *testing.T) {
	binding := cinemaPlaybackBinding{token: "current", episode: 7, line: 1}
	for _, report := range []cinemaReport{
		{Sequence: 35, Event: "unexpected"},
		{Sequence: 35, Event: "progress", Seconds: math.NaN(), Ready: true},
		{Sequence: 35, Event: "progress", Seconds: 300, Ready: false},
		{Sequence: 35, Event: "ready", Seconds: -1, Ready: true},
	} {
		if binding.acceptReport("current", 7, 1, report) {
			t.Fatalf("invalid report accepted: %+v", report)
		}
	}
	ready := cinemaReport{Sequence: 1, Event: "ready", Ready: true, Playing: true}
	if !binding.acceptReport("current", 7, 1, ready) {
		t.Fatal("invalid reports advanced the accepted sequence")
	}
}

// A delayed mount timeout cannot end a newer attempt or an acknowledged paused one.
func TestCinemaBindingMountDeadlineStaysWithItsUnreportedAttempt(t *testing.T) {
	binding := cinemaPlaybackBinding{token: "new", episode: 7, line: 1, paused: true}
	if binding.expireSilentAttempt("old", 7, 1) || binding.expireSilentAttempt("new", 7, 0) {
		t.Fatal("previous mount deadline affected the current attempt")
	}
	mounted := cinemaReport{Sequence: 1, Event: "mounted", Seconds: 21.5}
	if !binding.acceptReport("new", 7, 1, mounted) || !binding.paused {
		t.Fatal("paused page did not acknowledge its mount")
	}
	if binding.expireSilentAttempt("new", 7, 1) {
		t.Fatal("live paused page was treated as silent")
	}
	binding = cinemaPlaybackBinding{token: "silent", episode: 7, line: 1, paused: true}
	if !binding.expireSilentAttempt("silent", 7, 1) ||
		binding.expireSilentAttempt("silent", 7, 1) ||
		binding.acceptReport("silent", 7, 1, mounted) || !binding.paused {
		t.Fatal("mount deadline failed to close just the silent paused attempt")
	}
}

// A paused source failure remains retryable on the same media binding.
func TestCinemaBindingAcceptsUnavailableOnlyWhilePaused(t *testing.T) {
	binding := cinemaPlaybackBinding{token: "current", episode: 7, line: 1, paused: true}
	report := cinemaReport{Sequence: 2, Event: "unavailable", Seconds: 21.5, Playing: true}
	if binding.acceptReport("current", 7, 1, report) {
		t.Fatal("an active stream cannot send a paused unavailable notification")
	}
	report.Playing = false
	if !binding.acceptReport("current", 7, 1, report) || !binding.paused || binding.failed {
		t.Fatal("paused source failure changed the playback intent or ended the attempt")
	}
}
