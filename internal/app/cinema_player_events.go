package app

import "math"

type cinemaReport struct {
	Sequence int     `json:"seq"`
	Event    string  `json:"event"`
	Seconds  float64 `json:"seconds"`
	Ready    bool    `json:"ready"`
	Playing  bool    `json:"playing"`
}

type cinemaProgressSnapshot struct {
	Token   string  `json:"token"`
	Seconds float64 `json:"seconds"`
	Ready   bool    `json:"ready"`
	Seeking bool    `json:"seeking"`
	Playing bool    `json:"playing"`
}

type cinemaPlaybackBinding struct {
	token        string
	episode      int
	line         int
	lastSequence int
	paused       bool
	failed       bool
	ended        bool
}

func validCinemaPosition(seconds float64) bool {
	return seconds >= 0 && !math.IsInf(seconds, 0)
}

func (b *cinemaPlaybackBinding) matches(token string, episode, line int) bool {
	return token != "" && token == b.token && episode == b.episode && line == b.line
}

func (b *cinemaPlaybackBinding) expireSilentAttempt(token string, episode, line int) bool {
	if b.failed || b.lastSequence != 0 || !b.matches(token, episode, line) {
		return false
	}
	b.failed = true
	return true
}

func (b *cinemaPlaybackBinding) acceptReport(token string, episode, line int, report cinemaReport) bool {
	if (b.failed && report.Event != "exit-fullscreen") || !b.matches(token, episode, line) ||
		report.Sequence <= b.lastSequence || !validCinemaPosition(report.Seconds) {
		return false
	}
	switch report.Event {
	case "toggle-fullscreen", "exit-fullscreen", "next-episode", "prev-episode":
		b.lastSequence = report.Sequence
		return true
	case "mounted":
		if report.Ready {
			return false
		}
	case "ready":
		if !report.Ready || !report.Playing {
			return false
		}
	case "progress", "seek":
		if !report.Ready {
			return false
		}
		if report.Event == "seek" {
			b.ended = false
		}
	case "play":
		if !report.Playing {
			return false
		}
		b.ended = false
	case "pause", "manual", "unavailable":
		if report.Playing {
			return false
		}
	case "ended":
		if !report.Ready || report.Playing {
			return false
		}
		b.ended = true
	case "failed":
		if !report.Playing {
			return false
		}
		b.failed = true
	default:
		return false
	}

	b.lastSequence = report.Sequence
	b.paused = !report.Playing
	return true
}
