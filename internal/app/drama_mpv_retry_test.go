package app

import "testing"

func TestRedactURLForLog(t *testing.T) {
	cases := map[string]string{
		"https://cdn.example.com/a/b.m3u8?token=secret": "https://cdn.example.com",
		"http://127.0.0.1:18902/proxy/stream/abc":        "http://127.0.0.1:18902",
		`C:\videos\a.mp4`:                                "(local-or-unknown)",
	}
	for in, want := range cases {
		if got := redactURLForLog(in); got != want {
			t.Fatalf("redactURLForLog(%q)=%q want %q", in, got, want)
		}
	}
}
