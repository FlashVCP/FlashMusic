const fs = require('fs');
const path = 'D:/FlashMusic/internal/app/ui_dramas.go';
let content = fs.readFileSync(path, 'utf-8');

// 1. 替换画幅切换按钮为清晰分段 Segmented 控制
const target1 = `\t\t\t\t// 画幅切换按钮 (PC 宽屏影院 16:9 vs 9:16 沉浸竖屏)
\t\t\t\tmodeLabel := "🖥️ PC 宽屏影院 (默认)"
\t\t\t\tmodeBadge := "16:9"
\t\t\t\tif !a.dramaWidescreenMode {
\t\t\t\t\tmodeLabel = "📱 9:16 沉浸竖屏"
\t\t\t\t\tmodeBadge = "手机微窗"
\t\t\t\t}
\t\t\t\tratioBtn := ui.ButtonBase(c.Key("toggle-aspect")).Height(30).PaddingX(10).Radius(15).
\t\t\t\t\tBackground(p.card).Border(1, p.hairline).AlignItems(ui.Center).Gap(6).FocusRing(false)
\t\t\t\tratioBtn.Children(func() {
\t\t\t\t\tui.Icon(c, iconAspectRatio).Size(14, 14).TextColor(p.accent)
\t\t\t\t\tui.Text(c, modeLabel).FontSize(12).FontWeight(600).TextColor(p.text)
\t\t\t\t\tui.Box(c).Padding(1, 4, 1, 4).Radius(3).Background(p.press).Children(func() {
\t\t\t\t\t\tui.Text(c, modeBadge).FontSize(10).TextColor(p.accent)
\t\t\t\t\t})
\t\t\t\t})
\t\t\t\tif ratioBtn.Clicked() {
\t\t\t\t\ta.dramaWidescreenMode = !a.dramaWidescreenMode
\t\t\t\t}`;

const replacement1 = `\t\t\t\t// 画幅分段切换按钮 (16:9 PC宽屏 vs 9:16 手机微窗)
\t\t\t\tui.Row(c.Key("ratio-segmented-tabs")).Height(32).Radius(16).Background(p.press).
\t\t\t\t\tPadding(2, 2, 2, 2).Gap(2).Children(func() {
\t\t\t\t\t// 16:9 宽屏 Tab
\t\t\t\t\twsTab := ui.ButtonBase(c.Key("tab-ratio-16-9")).Height(28).PaddingX(10).Radius(14).
\t\t\t\t\t\tAlignItems(ui.Center).Gap(4).FocusRing(false)
\t\t\t\t\tif a.dramaWidescreenMode {
\t\t\t\t\t\twsTab.Background(p.card).TextColor(p.text).Shadow(0, 1, 4, 0, p.cardShade)
\t\t\t\t\t} else {
\t\t\t\t\t\twsTab.Background(transparent).TextColor(p.muted)
\t\t\t\t\t}
\t\t\t\t\twsTab.Children(func() {
\t\t\t\t\t\tui.Text(c, "🖥️ 16:9 宽屏影院").FontSize(11.5).FontWeight(map[bool]int{true: 700, false: 500}[a.dramaWidescreenMode])
\t\t\t\t\t})
\t\t\t\t\tif wsTab.Clicked() {
\t\t\t\t\t\ta.dramaWidescreenMode = true
\t\t\t\t\t}

\t\t\t\t\t// 9:16 竖屏 Tab
\t\t\t\t\tptTab := ui.ButtonBase(c.Key("tab-ratio-9-16")).Height(28).PaddingX(10).Radius(14).
\t\t\t\t\t\tAlignItems(ui.Center).Gap(4).FocusRing(false)
\t\t\t\t\tif !a.dramaWidescreenMode {
\t\t\t\t\t\tptTab.Background(p.card).TextColor(p.text).Shadow(0, 1, 4, 0, p.cardShade)
\t\t\t\t\t} else {
\t\t\t\t\t\tptTab.Background(transparent).TextColor(p.muted)
\t\t\t\t\t}
\t\t\t\t\tptTab.Children(func() {
\t\t\t\t\t\tui.Text(c, "📱 9:16 手机微窗").FontSize(11.5).FontWeight(map[bool]int{true: 700, false: 500}[!a.dramaWidescreenMode])
\t\t\t\t\t})
\t\t\t\t\tif ptTab.Clicked() {
\t\t\t\t\t\ta.dramaWidescreenMode = false
\t\t\t\t\t}
\t\t\t\t})`;

// 归一化换行符替换
const normalize = s => s.replace(/\r\n/g, '\n');
content = normalize(content);

if (!content.includes(normalize(target1))) {
  console.error('Target 1 not found!');
  process.exit(1);
}
content = content.replace(normalize(target1), normalize(replacement1));

// 2. 替换 dramaPortraitTheater 为完整左侧充满+正中标准 315x560 手机画框
const target2 = `// dramaPortraitTheater implements the 9:16 mobile portrait preview mode.
func (a *app) dramaPortraitTheater(c *ui.Context, drama *vcp.DramaItem, currentEpNum, totalEp int) {
\tp := a.pal

\tui.Row(c.Key("portrait-body")).Fill().AlignItems(ui.Start).Gap(24).Justify(ui.Center).Children(func() {
\t\t// Centered 9:16 Phone Canvas
\t\tphone := ui.Box(c.Key("phone-frame")).AspectRatio(9.0 / 16.0).Height(560).Radius(18).Clip().
\t\t\tBackground(ui.Hex("#000")).Border(1.5, p.accent.Alpha(0.4))

\t\tphone.Children(func() {
\t\t\tif a.dramaPlaying && a.videoWeb != nil {
\t\t\t\tui.WebView(c, a.videoWeb).Fill()
\t\t\t\t} else {
\t\t\t\t\tcoverURL := resolveDramaCoverURL(drama)
\t\t\t\t\ta.coverBackdrop(c, coverURL)

\t\t\t\t\t// Translucent overlay with centered floating play button
\t\t\t\t\toverlay := ui.ButtonBase(c.Key("p-stage-overlay-btn")).Absolute().Fill().
\t\t\t\t\t\tBackground(ui.RGBA(0, 0, 0, 0.42)).Center().FocusRing(false)
\t\t\t\t\toverlay.Children(func() {
\t\t\t\t\t\tui.Column(c).Center().Gap(12).Children(func() {
\t\t\t\t\t\t\tplayCircle := ui.Box(c).Size(64, 64).Radius(32).
\t\t\t\t\t\t\t\tBackground(p.accent).Center().Shadow(0, 6, 20, 0, p.accent.Alpha(0.65))
\t\t\t\t\t\t\tplayCircle.Children(func() {
\t\t\t\t\t\t\t\tui.Icon(c, iconPlay).Size(26, 26).TextColor(p.onAccent)
\t\t\t\t\t\t\t})
\t\t\t\t\t\t\tui.Text(c, fmt.Sprintf("第 %d 集", currentEpNum)).FontSize(15).FontWeight(600).TextColor(white)
\t\t\t\t\t\t\tui.Text(c, "9:16 沉浸竖屏 · 点击立即开播").FontSize(11.5).TextColor(ui.RGBA(255, 255, 255, 0.85))
\t\t\t\t\t\t})
\t\t\t\t\t})
\t\t\t\t\tif overlay.Clicked() {
\t\t\t\t\t\ta.startDramaEpisode(drama, a.activeEpisodeIndex)
\t\t\t\t\t}
\t\t\t\t}
\t\t})

\t\t// Right: Episode Selection Drawer (width 350)
\t\tif !a.dramaTheaterExpanded {
\t\t\ta.dramaEpisodeDrawer(c, drama, currentEpNum, totalEp, 350)
\t\t}
\t})
}`;

const replacement2 = `// dramaPortraitTheater implements the 9:16 mobile portrait preview mode.
func (a *app) dramaPortraitTheater(c *ui.Context, drama *vcp.DramaItem, currentEpNum, totalEp int) {
\tp := a.pal

\tui.Row(c.Key("portrait-body")).Fill().AlignItems(ui.Start).Gap(24).Children(func() {
\t\t// Left: Centered Phone Stage (Grow(1) 占满剩余舞台，正中呈现精美 9:16 手机画框)
\t\tui.Column(c.Key("p-left-stage")).Grow(1).AlignItems(ui.Center).Gap(14).Children(func() {
\t\t\tphone := ui.Box(c.Key("phone-frame")).Width(315).Height(560).Radius(18).Clip().
\t\t\t\tBackground(ui.Hex("#000")).Border(2, p.accent.Alpha(0.6)).Shadow(0, 10, 36, 0, p.cardShade)

\t\t\tphone.Children(func() {
\t\t\t\tif a.dramaPlaying && a.videoWeb != nil {
\t\t\t\t\tui.WebView(c, a.videoWeb).Fill()
\t\t\t\t} else {
\t\t\t\t\tcoverURL := resolveDramaCoverURL(drama)
\t\t\t\t\ta.coverBackdrop(c, coverURL)

\t\t\t\t\t// Translucent overlay with centered floating play button
\t\t\t\t\toverlay := ui.ButtonBase(c.Key("p-stage-overlay-btn")).Absolute().Fill().
\t\t\t\t\t\tBackground(ui.RGBA(0, 0, 0, 0.42)).Center().FocusRing(false)
\t\t\t\t\toverlay.Children(func() {
\t\t\t\t\t\tui.Column(c).Center().Gap(12).Children(func() {
\t\t\t\t\t\t\tplayCircle := ui.Box(c).Size(64, 64).Radius(32).
\t\t\t\t\t\t\t\tBackground(p.accent).Center().Shadow(0, 6, 20, 0, p.accent.Alpha(0.65))
\t\t\t\t\t\t\tplayCircle.Children(func() {
\t\t\t\t\t\t\t\tui.Icon(c, iconPlay).Size(26, 26).TextColor(p.onAccent)
\t\t\t\t\t\t\t})
\t\t\t\t\t\t\tui.Text(c, fmt.Sprintf("第 %d 集", currentEpNum)).FontSize(15).FontWeight(600).TextColor(white)
\t\t\t\t\t\t\tui.Text(c, "9:16 沉浸竖屏 · 点击立即开播").FontSize(11.5).TextColor(ui.RGBA(255, 255, 255, 0.85))
\t\t\t\t\t\t})
\t\t\t\t\t})
\t\t\t\t\tif overlay.Clicked() {
\t\t\t\t\t\ta.startDramaEpisode(drama, a.activeEpisodeIndex)
\t\t\t\t\t}
\t\t\t\t}
\t\t\t})

\t\t\t// Controls Toolbar below phone frame
\t\t\tui.Box(c.Key("p-control-bar")).Width(315).Height(40).Radius(8).Background(p.card).
\t\t\t\tBorder(1, p.hairline).PaddingX(12).AlignItems(ui.Center).Children(func() {
\t\t\t\tui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
\t\t\t\t\tprevBtn := pillButton(c.Key("p-bar-prev"), iconPrev, "上集", p.hover, p.text).Border(1, p.hairline)
\t\t\t\t\tif prevBtn.Clicked() && a.activeEpisodeIndex > 0 {
\t\t\t\t\t\ta.startDramaEpisode(drama, a.activeEpisodeIndex-1)
\t\t\t\t\t}

\t\t\t\t\tplayLabel := "▶ 播放"
\t\t\t\t\tif a.dramaPlaying {
\t\t\t\t\t\tplayLabel = "⏸ 暂停"
\t\t\t\t\t}
\t\t\t\t\tplayBtn := pillButton(c.Key("p-bar-play"), nil, playLabel, p.accent, p.onAccent)
\t\t\t\t\tif playBtn.Clicked() {
\t\t\t\t\t\ta.toggleDramaPlay()
\t\t\t\t\t}

\t\t\t\t\tnextBtn := pillButton(c.Key("p-bar-next"), iconNext, "下集", p.hover, p.text).Border(1, p.hairline)
\t\t\t\t\tif nextBtn.Clicked() && a.activeEpisodeIndex < totalEp-1 {
\t\t\t\t\t\ta.startDramaEpisode(drama, a.activeEpisodeIndex+1)
\t\t\t\t\t}

\t\t\t\t\tui.Spacer(c)
\t\t\t\t\tui.Text(c, fmt.Sprintf("%d/%d 集", currentEpNum, totalEp)).FontSize(11.5).TextColor(p.muted)
\t\t\t\t})
\t\t\t})
\t\t})

\t\t// Right: Episode Selection Drawer (width 350)
\t\tif !a.dramaTheaterExpanded {
\t\t\ta.dramaEpisodeDrawer(c, drama, currentEpNum, totalEp, 350)
\t\t}
\t})
}`;

if (!content.includes(normalize(target2))) {
  console.error('Target 2 not found!');
  process.exit(1);
}
content = content.replace(normalize(target2), normalize(replacement2));

fs.writeFileSync(path, content, 'utf-8');
console.log('Successfully updated ui_dramas.go!');
