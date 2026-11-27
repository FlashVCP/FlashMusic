package vcp

import (
	"html"
	"net/http"
	"strings"
)

// handleAudiobookPlayerPage serves the invisible, resilient HTML5 audio playback bridge
// for ISO-BMFF / AAC CENC audio streams (e.g. Hongguo / Fanqie audiobooks & novel TTS).
func (s *LocalStreamServer) handleAudiobookPlayerPage(w http.ResponseWriter, r *http.Request) {
	src := strings.TrimSpace(r.URL.Query().Get("src"))
	resume := strings.TrimSpace(r.URL.Query().Get("resume"))
	title := strings.TrimSpace(r.URL.Query().Get("title"))
	if resume == "" {
		resume = "0"
	}
	if title == "" {
		title = "Audiobook"
	}

	replacer := strings.NewReplacer(
		"__AUDIO_SRC__", html.EscapeString(src),
		"__RESUME_SEC__", html.EscapeString(resume),
		"__TITLE__", html.EscapeString(title),
	)
	page := replacer.Replace(audiobookPlayerHTMLTemplate)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(page))
}

const audiobookPlayerHTMLTemplate = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <title>__TITLE__ - Audiobook Bridge</title>
  <style>
    body { background: #0b0b0e; color: #fff; font-family: sans-serif; margin: 0; padding: 0; overflow: hidden; }
  </style>
</head>
<body>
  <video id="media-bridge" src="__AUDIO_SRC__" preload="auto" autoplay playsinline style="position:fixed;width:1px;height:1px;opacity:0.01;pointer-events:none;"></video>
  <script>
    const audio = document.getElementById('media-bridge');
    const initialResume = parseFloat('__RESUME_SEC__') || 0;
    let hasResumed = false;
    let lastReportAt = 0;

    function reportState(force = false) {
      const now = Date.now();
      if (!force && now - lastReportAt < 400) return;
      lastReportAt = now;
      const cur = audio.currentTime || 0;
      const dur = audio.duration || 0;
      const paused = audio.paused ? 1 : 0;
      document.title = 'mygo:ab-state:' + cur.toFixed(2) + ':' + dur.toFixed(2) + ':' + paused;
    }

    audio.addEventListener('loadedmetadata', () => {
      if (initialResume > 0 && !hasResumed) {
        hasResumed = true;
        try { audio.currentTime = initialResume; } catch (_) {}
      }
      reportState(true);
    });

    audio.addEventListener('canplay', () => {
      if (initialResume > 0 && !hasResumed) {
        hasResumed = true;
        try { audio.currentTime = initialResume; } catch (_) {}
      }
      audio.play().catch(() => {});
      reportState(true);
    });

    audio.addEventListener('timeupdate', () => reportState(false));
    audio.addEventListener('play', () => reportState(true));
    audio.addEventListener('pause', () => reportState(true));
    audio.addEventListener('ended', () => {
      document.title = 'mygo:ab-ended:1';
    });
    audio.addEventListener('error', () => {
      document.title = 'mygo:ab-error:' + (audio.error ? audio.error.code : 0);
    });

    // Control APIs reachable via JS evaluation
    window.setTrack = (src, resumeSec) => {
      hasResumed = false;
      audio.src = src;
      if (resumeSec > 0) {
        audio.currentTime = resumeSec;
      }
      audio.play().catch(() => {});
      reportState(true);
    };

    window.togglePlay = () => {
      if (audio.paused) {
        audio.play().catch(() => {});
      } else {
        audio.pause();
      }
      reportState(true);
    };

    window.seekAudio = (sec) => {
      if (typeof sec === 'number' && !isNaN(sec)) {
        audio.currentTime = Math.max(0, sec);
        reportState(true);
      }
    };

    window.setVolume = (vol) => {
      audio.volume = Math.max(0, Math.min(1, vol));
    };
  </script>
</body>
</html>`
