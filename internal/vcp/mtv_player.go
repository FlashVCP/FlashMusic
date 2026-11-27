package vcp

import (
	"html"
	"net/http"
	"strings"
)

// handleMtvPlayerPage serves the sleek Cinema-grade MTV HTML5 video player.
func (s *LocalStreamServer) handleMtvPlayerPage(w http.ResponseWriter, r *http.Request) {
	src := strings.TrimSpace(r.URL.Query().Get("src"))
	title := strings.TrimSpace(r.URL.Query().Get("title"))
	artist := strings.TrimSpace(r.URL.Query().Get("artist"))
	cover := strings.TrimSpace(r.URL.Query().Get("cover"))

	if title == "" {
		title = "超清音乐 MTV"
	}
	if artist == "" {
		artist = "原声大碟"
	}

	replacer := strings.NewReplacer(
		"__VIDEO_SRC__", html.EscapeString(src),
		"__TITLE__", html.EscapeString(title),
		"__ARTIST__", html.EscapeString(artist),
		"__COVER__", html.EscapeString(cover),
	)
	page := replacer.Replace(mtvPlayerHTMLTemplate)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(page))
}

const mtvPlayerHTMLTemplate = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width,initial-scale=1" />
  <title>__TITLE__ - __ARTIST__ - 音乐 MTV</title>
  <style>
    * { margin: 0; padding: 0; box-sizing: border-box; }
    html, body { width: 100%; height: 100%; background: #000; overflow: hidden; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif; user-select: none; }
    .player-container { position: relative; width: 100%; height: 100%; display: flex; align-items: center; justify-content: center; background: #000; overflow: hidden; }
    .ambient-canvas { position: absolute; inset: -15%; width: 130%; height: 130%; object-fit: cover; filter: blur(60px) saturate(2) brightness(0.65); transform: translateZ(0); opacity: 0.85; pointer-events: none; z-index: 0; }
    video { position: relative; width: 100%; height: 100%; object-fit: contain; outline: none; z-index: 1; transition: object-fit 0.2s ease, transform 0.2s ease; }
    video.fit-cover { object-fit: cover; transform: scale(1.18); }
    video.fit-fill { object-fit: fill; transform: none; }

    /* 顶部悬浮栏 (自适应安全区) */
    .top-bar { position: absolute; top: 0; left: 0; right: 0; height: 68px; padding: 14px 24px; display: flex; align-items: center; justify-content: space-between; background: linear-gradient(180deg, rgba(0,0,0,0.85) 0%, rgba(0,0,0,0) 100%); z-index: 20; opacity: 1; transform: translateY(0); transition: opacity 0.3s ease, transform 0.3s ease; }
    .player-container.controls-hidden .top-bar { opacity: 0; transform: translateY(-10px); pointer-events: none; }
    .title-group { display: flex; align-items: center; gap: 14px; }
    .back-btn { background: rgba(255,255,255,0.14); border: 1px solid rgba(255,255,255,0.2); color: #fff; width: 36px; height: 36px; border-radius: 50%; display: flex; align-items: center; justify-content: center; cursor: pointer; transition: 0.18s; font-size: 16px; }
    .back-btn:hover { background: rgba(255,255,255,0.28); transform: scale(1.06); }
    .title-text { display: flex; flex-direction: column; gap: 2px; }
    .title-text h1 { font-size: 15px; font-weight: 700; color: #fff; max-width: 520px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; display: flex; align-items: center; gap: 8px; }
    .title-text span { font-size: 12px; color: rgba(255,255,255,0.72); }
    .tag-badge { background: rgba(34,197,94,0.18); border: 1px solid rgba(34,197,94,0.5); color: #4ade80; font-size: 10.5px; font-weight: 700; padding: 2px 7px; border-radius: 4px; }

    .top-actions { display: flex; align-items: center; gap: 10px; }
    .action-btn { background: rgba(255,255,255,0.12); border: 1px solid rgba(255,255,255,0.18); color: #fff; padding: 6px 14px; border-radius: 8px; font-size: 12.5px; font-weight: 500; cursor: pointer; transition: 0.18s; display: flex; align-items: center; gap: 6px; }
    .action-btn:hover { background: rgba(255,255,255,0.24); }
    .action-btn.active { background: rgba(34,197,94,0.25); border-color: rgba(34,197,94,0.6); color: #4ade80; }
    .action-btn.close { background: rgba(239,68,68,0.25); border-color: rgba(239,68,68,0.5); color: #fca5a5; }
    .action-btn.close:hover { background: rgba(239,68,68,0.45); color: #fff; }

    /* 顶部 2.0x 极速快进指示胶囊 */
    .fast-forward-capsule { position: absolute; top: 22px; left: 50%; transform: translateX(-50%) translateY(-20px); opacity: 0; pointer-events: none; z-index: 35; display: flex; align-items: center; gap: 8px; padding: 7px 18px; border-radius: 20px; background: rgba(15, 23, 42, 0.88); border: 1px solid rgba(34, 197, 94, 0.55); box-shadow: 0 0 20px rgba(34, 197, 94, 0.35); transition: opacity 0.2s ease, transform 0.2s cubic-bezier(0.16, 1, 0.3, 1); }
    .fast-forward-capsule.active { opacity: 1; transform: translateX(-50%) translateY(0); animation: pulseGreen 1.4s infinite alternate; }
    .fast-forward-capsule span { font-size: 13px; font-weight: 700; color: #4ade80; letter-spacing: 0.5px; }
    @keyframes pulseGreen {
      0% { box-shadow: 0 0 12px rgba(34, 197, 94, 0.25); }
      100% { box-shadow: 0 0 26px rgba(34, 197, 94, 0.65); }
    }

    /* 居中弹性反馈徽标 Feedback Badge */
    .feedback-badge { position: absolute; top: 50%; left: 50%; transform: translate(-50%, -50%) scale(0.85); opacity: 0; pointer-events: none; z-index: 40; padding: 14px 28px; background: rgba(15, 18, 25, 0.85); backdrop-filter: blur(24px) saturate(1.4); -webkit-backdrop-filter: blur(24px) saturate(1.4); border: 1px solid rgba(255, 255, 255, 0.2); border-radius: 16px; box-shadow: 0 16px 40px rgba(0, 0, 0, 0.7); display: flex; flex-direction: column; align-items: center; gap: 8px; transition: opacity 0.18s ease, transform 0.25s cubic-bezier(0.175, 0.885, 0.32, 1.275); }
    .feedback-badge.show { opacity: 1; transform: translate(-50%, -50%) scale(1); }
    .feedback-icon { font-size: 24px; color: #4ade80; }
    .feedback-text { font-size: 14px; font-weight: 700; color: #fff; letter-spacing: 0.3px; }

    /* 底部悬浮控制栏 */
    .player-controls { position: absolute; left: 24px; right: 24px; bottom: 20px; padding: 10px 18px 12px; background: rgba(15,18,25,0.88); backdrop-filter: blur(24px) saturate(1.4); -webkit-backdrop-filter: blur(24px) saturate(1.4); border: 1px solid rgba(255,255,255,0.16); border-radius: 14px; box-shadow: 0 12px 36px rgba(0,0,0,0.6); display: flex; flex-direction: column; gap: 8px; z-index: 20; opacity: 1; transform: translateY(0); transition: opacity 0.3s ease, transform 0.3s ease; }
    .player-container.controls-hidden .player-controls { opacity: 0; transform: translateY(12px); pointer-events: none; }
    .progress-bar-wrapper { position: relative; width: 100%; height: 5px; border-radius: 999px; background: rgba(255,255,255,0.2); cursor: pointer; transition: height 0.15s; }
    .progress-bar-wrapper:hover { height: 7px; }
    .progress-buffer { position: absolute; left: 0; top: 0; bottom: 0; width: 0%; background: rgba(255,255,255,0.35); border-radius: 999px; }
    .progress-played { position: absolute; left: 0; top: 0; bottom: 0; width: 0%; background: linear-gradient(90deg, #22c55e, #4ade80); border-radius: 999px; }
    .seek-slider { position: absolute; inset: 0; width: 100%; height: 100%; opacity: 0; cursor: pointer; margin: 0; z-index: 2; }
    
    .ctrl-row { display: flex; align-items: center; justify-content: space-between; }
    .ctrl-left { display: flex; align-items: center; gap: 12px; }
    .play-btn { width: 34px; height: 34px; border-radius: 50%; background: linear-gradient(135deg, #22c55e, #16a34a); border: none; color: #fff; display: flex; align-items: center; justify-content: center; cursor: pointer; transition: transform 0.1s, box-shadow 0.2s; box-shadow: 0 3px 12px rgba(34,197,94,0.4); font-size: 14px; }
    .play-btn:hover { transform: scale(1.08); box-shadow: 0 4px 16px rgba(34,197,94,0.6); }
    .time-label { font-size: 12px; color: #cbd5e1; font-variant-numeric: tabular-nums; }
    
    .ctrl-right { display: flex; align-items: center; gap: 10px; }
    .icon-btn { background: transparent; border: none; color: #cbd5e1; width: 30px; height: 30px; border-radius: 6px; display: flex; align-items: center; justify-content: center; cursor: pointer; transition: 0.15s; font-size: 15px; }
    .icon-btn:hover { background: rgba(255,255,255,0.12); color: #fff; }
    .vol-slider { width: 75px; height: 4px; border-radius: 2px; accent-color: #22c55e; cursor: pointer; }

    .loading-overlay { position: absolute; inset: 0; display: none; align-items: center; justify-content: center; background: rgba(0,0,0,0.45); z-index: 10; }
    .loading-spinner { width: 36px; height: 36px; border: 3px solid rgba(255,255,255,0.2); border-top-color: #22c55e; border-radius: 50%; animation: spin 0.75s linear infinite; }
    @keyframes spin { to { transform: rotate(360deg); } }
  </style>
</head>
<body>
  <div id="container" class="player-container">
    <canvas id="ambient" class="ambient-canvas"></canvas>
    <video id="player" src="__VIDEO_SRC__" autoplay playsinline></video>

    <!-- 顶部 2.0x 呼吸快进胶囊 -->
    <div id="fast-forward-capsule" class="fast-forward-capsule">
      <span>⚡ 2.0x 极速快进中</span>
    </div>

    <!-- 居中 Feedback Badge -->
    <div id="feedback-badge" class="feedback-badge">
      <div id="feedback-icon" class="feedback-icon">⛶</div>
      <div id="feedback-text" class="feedback-text">智能铺满</div>
    </div>

    <!-- 顶部操作栏 -->
    <div class="top-bar">
      <div class="title-group">
        <button class="back-btn" id="btn-back" title="退出播放">✕</button>
        <div class="title-text">
          <h1>__TITLE__ <span class="tag-badge">超清 MV 1080P</span></h1>
          <span>__ARTIST__</span>
        </div>
      </div>
      <div class="top-actions">
        <button class="action-btn" id="btn-fit" title="画面比例与去黑边 (快捷键 V / 双击画面)">⛶ 铺满去黑边</button>
        <button class="action-btn" id="btn-fullscreen">⛶ 全屏</button>
        <button class="action-btn close" id="btn-close">退出</button>
      </div>
    </div>

    <!-- 底部悬浮控制栏 -->
    <div class="player-controls">
      <div class="progress-bar-wrapper" id="progress-wrapper">
        <div class="progress-buffer" id="progress-buffer"></div>
        <div class="progress-played" id="progress-played"></div>
        <input type="range" class="seek-slider" id="seek-slider" min="0" max="100" value="0" step="0.1" />
      </div>
      <div class="ctrl-row">
        <div class="ctrl-left">
          <button class="play-btn" id="btn-play">❚❚</button>
          <span class="time-label"><span id="cur-time">00:00</span> / <span id="dur-time">00:00</span></span>
        </div>
        <div class="ctrl-right">
          <button class="icon-btn" id="btn-mute">🔊</button>
          <input type="range" class="vol-slider" id="vol-slider" min="0" max="1" step="0.05" value="1" />
          <button class="icon-btn" id="btn-fs-icon" title="切换全屏">⛶</button>
        </div>
      </div>
    </div>

    <div class="loading-overlay" id="loading-overlay">
      <div class="loading-spinner"></div>
    </div>
  </div>

  <script>
    const container = document.getElementById('container');
    const video = document.getElementById('player');
    const ambient = document.getElementById('ambient');
    const actx = ambient.getContext('2d', { willReadFrequently: true });
    const btnPlay = document.getElementById('btn-play');
    const btnBack = document.getElementById('btn-back');
    const btnClose = document.getElementById('btn-close');
    const btnFit = document.getElementById('btn-fit');
    const btnFs = document.getElementById('btn-fullscreen');
    const btnFsIcon = document.getElementById('btn-fs-icon');
    const btnMute = document.getElementById('btn-mute');
    const curTime = document.getElementById('cur-time');
    const durTime = document.getElementById('dur-time');
    const progPlayed = document.getElementById('progress-played');
    const progBuffer = document.getElementById('progress-buffer');
    const seekSlider = document.getElementById('seek-slider');
    const volSlider = document.getElementById('vol-slider');
    const loading = document.getElementById('loading-overlay');
    const ffCapsule = document.getElementById('fast-forward-capsule');
    const fbBadge = document.getElementById('feedback-badge');
    const fbIcon = document.getElementById('feedback-icon');
    const fbText = document.getElementById('feedback-text');

    let hideTimer = null;
    function resetHideTimer() {
      container.classList.remove('controls-hidden');
      clearTimeout(hideTimer);
      hideTimer = setTimeout(() => {
        if (!video.paused && !isLongPressing) {
          container.classList.add('controls-hidden');
        }
      }, 2500);
    }
    document.addEventListener('mousemove', resetHideTimer);
    document.addEventListener('click', resetHideTimer);
    resetHideTimer();

    // 居中反馈微动效徽标
    let fbTimer = null;
    function showBadge(text, icon = '⛶') {
      fbText.textContent = text;
      fbIcon.textContent = icon;
      fbBadge.classList.add('show');
      clearTimeout(fbTimer);
      fbTimer = setTimeout(() => fbBadge.classList.remove('show'), 900);
    }

    // 格式化秒数
    function fmtTime(sec) {
      if (isNaN(sec) || sec < 0) sec = 0;
      const m = Math.floor(sec / 60);
      const s = Math.floor(sec % 60);
      return (m < 10 ? '0' : '') + m + ':' + (s < 10 ? '0' : '') + s;
    }

    // 播放 / 暂停
    function togglePlay() {
      if (video.paused) {
        video.play().catch(() => {});
        showBadge('继续播放', '▶');
      } else {
        video.pause();
        showBadge('暂停播放', '❚❚');
      }
    }
    btnPlay.onclick = togglePlay;

    // 画面模式切换 (适应 / 智能去黑边 1.18x / 满屏拉伸)
    let fitIndex = 1; // 默认智能铺满去黑边
    const fitModes = [
      { mode: 'contain', label: '原始比例 (自适应)', icon: '⛶', btnText: '⛶ 原始比例' },
      { mode: 'cover', label: '智能去黑边 (铺满)', icon: '✂', btnText: '⛶ 智能去黑边' },
      { mode: 'fill', label: '满屏填充 (16:9)', icon: '⛶', btnText: '⛶ 满屏拉伸' }
    ];

    function applyFitMode(idx, notify = true) {
      fitIndex = (idx % fitModes.length + fitModes.length) % fitModes.length;
      const f = fitModes[fitIndex];
      video.className = '';
      if (f.mode === 'cover') {
        video.classList.add('fit-cover');
        btnFit.classList.add('active');
      } else if (f.mode === 'fill') {
        video.classList.add('fit-fill');
        btnFit.classList.remove('active');
      } else {
        btnFit.classList.remove('active');
      }
      btnFit.textContent = f.btnText;
      if (notify) {
        showBadge(f.label, f.icon);
      }
    }

    // 初始应用智能铺满去黑边
    applyFitMode(1, false);
    btnFit.onclick = () => applyFitMode(fitIndex + 1, true);

    // 双击画面切换铺满与自适应
    let clickTimeout = null;
    video.onclick = (e) => {
      if (e.target !== video) return;
      if (clickTimeout) {
        clearTimeout(clickTimeout);
        clickTimeout = null;
        applyFitMode(fitIndex === 1 ? 0 : 1, true);
      } else {
        clickTimeout = setTimeout(() => {
          clickTimeout = null;
          togglePlay();
        }, 250);
      }
    };

    // 长按 2.0x 极速快进
    let pressTimer = null;
    let isLongPressing = false;
    let preSpeed = 1.0;

    function startLongPress() {
      if (video.paused) return;
      pressTimer = setTimeout(() => {
        isLongPressing = true;
        preSpeed = video.playbackRate || 1.0;
        video.playbackRate = 2.0;
        ffCapsule.classList.add('active');
        showBadge('2.0x 极速快进', '⚡');
      }, 240);
    }

    function endLongPress() {
      clearTimeout(pressTimer);
      if (isLongPressing) {
        isLongPressing = false;
        video.playbackRate = preSpeed;
        ffCapsule.classList.remove('active');
      }
    }

    video.addEventListener('pointerdown', (e) => {
      if (e.button === 0) startLongPress();
    });
    window.addEventListener('pointerup', endLongPress);
    window.addEventListener('pointercancel', endLongPress);

    video.onplay = () => { btnPlay.innerHTML = '❚❚'; resetHideTimer(); };
    video.onpause = () => { btnPlay.innerHTML = '▶'; container.classList.remove('controls-hidden'); };
    video.onwaiting = () => { loading.style.display = 'flex'; };
    video.onplaying = () => { loading.style.display = 'none'; };

    // 进度更新
    video.ontimeupdate = () => {
      if (!video.duration) return;
      const pct = (video.currentTime / video.duration) * 100;
      progPlayed.style.width = pct + '%';
      seekSlider.value = pct;
      curTime.textContent = fmtTime(video.currentTime);
      durTime.textContent = fmtTime(video.duration);
      if (video.buffered.length > 0) {
        const bufEnd = video.buffered.end(video.buffered.length - 1);
        progBuffer.style.width = (bufEnd / video.duration) * 100 + '%';
      }
    };

    // 拖动进度条
    seekSlider.oninput = () => {
      if (!video.duration) return;
      video.currentTime = (seekSlider.value / 100) * video.duration;
    };

    // 音量与静音
    volSlider.oninput = () => {
      video.volume = volSlider.value;
      video.muted = (video.volume === 0);
      btnMute.textContent = video.muted ? '🔇' : '🔊';
    };
    btnMute.onclick = () => {
      video.muted = !video.muted;
      btnMute.textContent = video.muted ? '🔇' : '🔊';
      if (!video.muted && video.volume === 0) {
        video.volume = 0.5;
        volSlider.value = 0.5;
      }
    };

    video.onended = () => {
      showBadge('自动播放下一个 MTV ⏭', '⏭');
      document.title = 'mygo:mtv-ended:' + Date.now();
    };

    // 原生宿主全屏控制 (带时间戳确保 WebView2 每次 Title 变更都触发 OnPageTitleUpdated)
    function toggleFullscreen() {
      document.title = 'mygo:toggle-fullscreen:' + Date.now();
      showBadge('切换全屏模式', '⛶');
    }

    btnFs.onclick = toggleFullscreen;
    btnFsIcon.onclick = toggleFullscreen;

    // 退出播放
    function exitMtv() {
      document.title = 'mygo:exit-mtv:' + Date.now();
    }
    btnBack.onclick = exitMtv;
    btnClose.onclick = exitMtv;

    // 键盘快捷键
    window.addEventListener('keydown', (e) => {
      if (e.code === 'Space') {
        e.preventDefault();
        togglePlay();
      } else if (e.code === 'KeyV') {
        applyFitMode(fitIndex + 1, true);
      } else if (e.code === 'ArrowLeft') {
        video.currentTime = Math.max(0, video.currentTime - 5);
        showBadge('快退 -5s', '◀◀');
      } else if (e.code === 'ArrowRight') {
        video.currentTime = Math.min(video.duration, video.currentTime + 5);
        showBadge('快进 +5s', '▶▶');
      } else if (e.code === 'ArrowUp') {
        video.volume = Math.min(1, video.volume + 0.1);
        volSlider.value = video.volume;
        showBadge('音量 ' + Math.round(video.volume * 100) + '%', '🔊');
      } else if (e.code === 'ArrowDown') {
        video.volume = Math.max(0, video.volume - 0.1);
        volSlider.value = video.volume;
        showBadge('音量 ' + Math.round(video.volume * 100) + '%', video.volume === 0 ? '🔇' : '🔉');
      } else if (e.code === 'KeyF') {
        toggleFullscreen();
      } else if (e.code === 'Escape') {
        document.title = 'mygo:exit-fullscreen:' + Date.now();
      }
    });

    // 氛围流光 (Cinema Glow)
    ambient.width = 64;
    ambient.height = 36;
    function drawGlow() {
      if (!video.paused && !video.ended && video.readyState >= 2) {
        try {
          actx.drawImage(video, 0, 0, ambient.width, ambient.height);
        } catch (_) {}
      }
      requestAnimationFrame(drawGlow);
    }
    requestAnimationFrame(drawGlow);
  </script>
</body>
</html>`
