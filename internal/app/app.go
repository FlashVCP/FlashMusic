package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/player"
	"netease-music-mygo/internal/source"
	"netease-music-mygo/internal/vcp"
	"netease-music-mygo/internal/vcp/identity"
	"rsc.io/qr"
)

type pageKind int

const (
	pageHome pageKind = iota
	pageDaily
	pageCharts
	pagePlaylist
	pageSearch
	pageFM
	pageArtist
	pageAlbum
	pageUser
	pagePodcast
	pagePodcasts
	pageLocal
	// 音乐视界 5 大频道 (对齐手机端)
	pageMusicSwipe // 沉浸刷歌 (类 AlgerMusicPlayer 全屏沉浸歌词流 · 大屏挂机神器)
	pageMusicMtv   // 音乐 MTV (超清 MV · 原声大碟舞台 · 演唱会现场)
	pageAudiobook  // 智能听书 (有声小说 · 相声评书 · 经典广播剧 · 智能书架)
	pageNovel      // 随心小说 (网文电子书 · 追更书架 · 最近阅读)
	pageHistory    // 最近播放 / 最近阅读 (与手机端云端资产完全同步)
	pageFavorites  // 我喜欢的音乐 (独立资产专辑页 · 100% 同步手机端资产)
	pageSleepRelax // 助眠解压 (音乐二级栏目)
	pageKnowledge  // 知识百科 (音乐二级栏目)
	pageMusicLive  // 音乐现场 (音乐二级栏目)
	// 视界中心 (Video & Live)
	pageDramas      // 微短剧场
	pageShortVideos // 潮流短视频
	pageLive        // 高清直播
	pageVoiceRoom   // 全球电台
	pageCinema      // 影视大厅
	// 边缘节点 (Cloud Node)
	pageNodeBoard    // 节点看板
	pageNodeStorage  // 缓存空间
	pageNodeEarnings // 收益中心
)

// MTVItem represents an MTV / Music Video item.
type MTVItem struct {
	MvID       string `json:"mvId"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	Area       string `json:"area"`
	CoverURL   string `json:"coverUrl"`
	DurationMs int64  `json:"durationMs"`
	PlayCount  int64  `json:"playCount"`
}

// AudiobookItem represents an audiobook or audio novel.
type AudiobookItem struct {
	BookID      string   `json:"bookId"`
	Title       string   `json:"title"`
	Author      string   `json:"author"`
	Category    string   `json:"category"`
	Score       string   `json:"score"`
	Abstract    string   `json:"abstract"`
	CoverURL    string   `json:"coverUrl"`
	ReadCount   int64    `json:"readCount"`
	ListenCount int64    `json:"listenCount"`
	WordCount   int64    `json:"wordCount"`
	IsFinished  bool     `json:"isFinished"`
	Tags        []string `json:"tags"`
	Kind        string   `json:"kind"`
}

// AudiobookChapter represents a chapter in audiobook/novel.
type AudiobookChapter struct {
	ItemID    string `json:"itemId"`
	Title     string `json:"title"`
	Index     int    `json:"index"`
	Duration  int    `json:"duration"`
	PlayURL   string `json:"playUrl,omitempty"`
	KeyHex    string `json:"keyHex,omitempty"`
	BackupURL string `json:"backupUrl,omitempty"`
}

// NovelItem represents an ebook / web novel item.
type NovelItem struct {
	BookID     string   `json:"bookId"`
	Title      string   `json:"title"`
	Author     string   `json:"author"`
	Category   string   `json:"category"`
	Score      string   `json:"score"`
	Abstract   string   `json:"abstract"`
	CoverURL   string   `json:"coverUrl"`
	WordCount  int64    `json:"wordCount"`
	IsFinished bool     `json:"isFinished"`
	Tags       []string `json:"tags"`
}

type route struct {
	page pageKind
	// id is the playlist, artist, album, user or podcast the page shows.
	id int64
	// query and kind are what a search page searched for.
	query string
	kind  netease.SearchType
}

// app is the state both windows show. Everything in it is read and changed
// on the main thread: by the views, and by goroutines through post.
type app struct {
	nodeService    *nodeServicePanel
	stationCatalog *stationCatalogViewModel
	postUI         func(func()) // optional UI dispatcher; nil uses the desktop window
	win   *mygo.Window
	notch *notch
	tray  *mygo.Tray // the icon in the menu bar or notification area, while it shows
	art   *artCache
	pl    *player.Player
	pal   palette

	route   route
	history []route
	forward []route // the pages gone back from, the last first to go to

	profile      *netease.Profile
	mine, saved  []netease.Playlist // the listener's playlists: made, and saved
	recPlaylists []netease.Playlist // the day's playlists picked for the listener
	recCategory  string             // category pill for 今日为你推荐
	featCategory string             // category pill for 推荐歌单
	login        loginState
	accountOpen  bool           // the dropdown of the account row shows
		naming       nameDialog     // the name of a playlist asked for
		deleting     deleteDialog   // whether to delete a playlist, asked
		closeConfirm closeConfirmDialog // confirm modal when closing the main window
		liked        map[int64]bool // the songs the listener likes
	toast        string         // a message to show once
	picked       pickedUp       // the song a login picked up, waiting to play

	// The episodes the listener likes, and doesn't, as far as NetEase has
	// answered, and those asked about: see ui_like.go.
	likedPrograms, askedPrograms map[int64]bool

	daily       []netease.Track
	dailySpin   spinState // the record on the daily card
	npSpin      spinState // the record on Now Playing cover
	dailyBars   barState  // the bars on its play button
	featured    []netease.Playlist
	charts      []netease.Playlist
	homeErr     string
	homeLoading bool
	homeAt      time.Time // when what the home page shows was asked for

	// 服务端统一曲库体系 (100% 对齐手机端)
	serverCharts          []vcp.MusicChart
	activeServerChartID   string
	serverChartTracks     []netease.Track
	serverChartLoading    bool
	serverChartErr        string
	recommendTracks       []netease.Track
	recommendTimeSlot     string
	recommendLoading      bool
	listeningModes        []vcp.ListeningMode
	activeListeningModeID string
	listeningModeCategory string
	listeningModeLoading  bool

	playlists  map[int64]*netease.Playlist
	loadingPl  map[int64]bool
	plErr      map[int64]string
	artists    map[int64]*artistData
	artistTab  int // what an artist's page lists: artistHot, artistLatest, artistAlbums or artistEvents
	albums     map[int64]*albumData
		users      map[int64]*userData
		podcasts   map[int64]*podcastData
		podcastTab *podcastTab // the podcasts tab's lists

		localTracks        []netease.Track
		localRecentTracks  []netease.Track
		localAlbums        []*source.LocalAlbum
		localArtists       []*source.LocalArtist
		localFolders       []*source.LocalFolder
		localDirs          []string
		localScanning      bool
		localErr           string
		localDupesCount    int
		localTab           int // 0: 单曲, 1: 专辑, 2: 歌手, 3: 文件夹, 4: 最新添加
		localQuery         string
		localSearchBox     ui.Handle
		localCollapsed     bool
		musicSubCollapsed  bool
		musicSub           musicSubState
		localFilterType    string
		localFilterName    string
		localFilterSongs   []netease.Track
		propTrack          *source.LocalTrack
		propOpen           bool
		songMenuTrack      *netease.Track
		songMenuOpen       bool

		// 视界中心 (Video & Live) 状态 - 对齐站长端默认栏目标签与分类
		activeDramaTab      int       // 0: 剧库, 1: 剧场播放, 2: 追剧历史, 3: 排行榜
		dramaType           string    // 漫剧 / 真人剧 / AI剧 / 演员
		dramaBoard          string    // Station 榜单 ID
		dramaRankingCategory string
		dramaRankingInfo     *vcp.TheaterRankingInfo
		dramaCategory       string    // 题材分类：都市 / 爽剧逆袭 / 战神 / 古装 / 甜宠 / 悬疑...
			dramaQuery          string    // 剧目搜索关键词
			dramaExtendedSearch bool
			dramaSearchBox      ui.Handle // 剧目搜索输入框句柄
				activeDramaID       int64     // 当前选中的播放剧目 ID
				activeEpisodeIndex  int       // 当前播放的分集索引 (0-based)
					dramaEpRangeStart   int       // 选集分页分段起始集 (0: 1-80, 80: 81-160...)
					dramaWidescreenMode bool      // 默认 true: PC 宽屏影院模式 (16:9 舞台 + 右侧抽屉); false: 9:16 竖屏模式
					dramaTheaterExpanded bool     // 影院沉浸放大模式 (全宽大舞台，收起右侧选集抽屉)
					dramaAutoNext       bool      // 自动连播开关 (默认 true)
					dramaSeasons        []vcp.DramaSeasonItem
					dramaRelated        []vcp.DramaSeasonItem
					dramaSeasonsDramaID string
					dramaSeasonsLoading bool
					dramaDrawerTab      int       // 0: 正片选集, 1: 系列/推荐
					dramaLastAdvance    time.Time // 上次自动/手动切集时间戳防抖
					dramaMiniPiP        bool      // 右下角迷你悬浮画中画 (PiP) 模式 (离开影院时无缝浮窗播放)
				dramaDrawerScroll   ui.ScrollState
				dramaLibrary       dramaLibrary
				dramaPlayback      dramaPlaybackSession
				dramaFollowingView bool
			dramaLastEpisodeMap map[string]int // 记忆每部剧上次播放/选中的集数
			dramaWatchedEps     map[string]map[int]bool // 已看过的短剧集数记录
			dramaPlaying        bool      // 是否正在播放短剧视频

			// 短剧全量流控与分页检索状态 (工业级 Client-Server 云端架构)
			dramaMu               sync.Mutex
			dramaTotalCount       int              // 云端全网短剧真实总数
			dramaPage             int              // 当前分页码 (从 1 开始)
			dramaLoading          bool             // 是否正在异步加载中
			dramaLoadedItems      []*vcp.DramaItem // 当前大厅流中已加载并呈现的剧目列表
			dramaHallRequest      dramaHallQuery
			dramaSearchCancel     context.CancelFunc
			dramaLoadFailed       bool
			dramaQuerySeq         uint64           // 单调递增检索序号，丢弃过期响应
			dramaSearchTimer      *time.Timer      // 搜索输入防抖定时器

			// 影视大厅 (Cinema) 状态
			cinema cinemaState

			// 高清直播 (Bilibili Live) & 全球电台 (Radio Browser) 状态
			live  liveState
			radio radioState

			// 潮流短视频 (Short Video) 状态 - 对齐母带中心与选品池
			svCategory   string // 归档分类：全部 / 潮流舞蹈 / 魅惑性感 / 颜值变装 / 秘境探险...
			svTag        string // 标签：全部 / 热门 / 高能 / 治愈 / 神同步 / 变装...
			svDuration   string // 时长筛选：全部 / 竖屏短视频 (<60s) / 精选片段 (1~5分钟) / 深度中视频 (5~30分钟)...
			svHeat       string // 热度门槛：全部 / 100万+ 爆款 / 10万+ 热门 / 1万+ 视频
			svSort       string // 排序：综合 / heat (最热播放) / likes (最高点赞)
			svQuery      string // 短视频搜索关键词
			activeSVID   string // 当前选中的短视频 ID
			svPlaying    bool   // 是否正在全屏/弹窗播放短视频
			svPresetOpen bool   // 是否展开预设组面板

			// 全局视频播放 WebView 组件与原生 libmpv 双播放器
			videoWeb             *mygo.WebView // 内嵌 WebView2 播放器视口
			videoWebURL          string        // 当前 WebView 加载的 URL
			dramaMPV             *dramaMPVPlayer
			dramaScrub           scrubState
			cinemaMPV            *dramaMPVPlayer
			cinemaScrub          scrubState
			videoDownloads       *videoDownloadManager
			dramaWheelAt         time.Time
			dramaClickAt         time.Time
			searchWeb            *mygo.WebView // 隐藏的全网规则检索 / 预热 WebView2 通道
			searchWebMu          sync.Mutex
			dramaPrewarmStarted  atomic.Bool
			dramaHoverTimer      *time.Timer
			dramaHoverID         int64
			dramaHeroPrewarmedID int64
			stationWeb           *mygo.WebView // Dedicated fixed-origin Station page; never generic videoWeb.
			stationBridge        *stationOriginBridge

		// 边缘节点 (Cloud Node) 状态 - 对齐 FlashMate 桌面端与 FlashVCP Cloud 模型
		nodeCreditTier      string    // AAA / AA / B / probation
		nodeSessionStart    time.Time // 当前会话启动时间
		nodeUploadSpeed     float64   // 实时上传速率 (MB/s)
		nodeDownloadSpeed   float64   // 实时下载速率 (MB/s)
		nodeUploadCapMbps   int       // 用户设置的最大上传带宽限制 (10~1000 Mbps)
		nodeCachedBytes     int64     // 已缓存切片容量
		nodeTotalQuotaBytes int64     // 存储配额总量
		nodeEarnedXFB       float64   // 累计赚取 XFB 资产
		nodeOffsetRMB       float64   // 累计带宽抵扣金 (元)
		nodeStandbyMinor    string    // 待机奖励 (元)
		nodeBusinessMinor   string    // 业务分发奖励 (元)
		nodeScheduleMode    string    // "continuous", "manual", "scheduled"
		nodeWakeOnShare     bool      // 共享时阻止系统休眠
		nodePauseOnBattery  bool      // 电池供电时自动暂停
		nodeTab             int       // 概览、环境检测、共享配置、收益、任务记录、诊断

		// 音乐视界 5 大频道 (对齐手机端)
		swipeSpin              spinState
		swipeAutoplayNext      bool

		// 音乐 MTV
		mtvArea                string
		mtvList                []MTVItem
		mtvActiveIndex         int
		mtvPlaying             bool
		mtvLoading             bool
		mtvQuery               string
		mtvCurrentMv           *MTVItem

		// 智能听书 (Audiobook)
		audiobookCategory      string
		audiobookRankBoard     string // "hot" | "top_rated" | "finished" | "master"
		audiobookSubTag        string // "全部" | "穿越" | "系统" | "悬疑" ...
		audiobookItems         []AudiobookItem
		audiobookLoading       bool
		audiobookHasMore       bool
		audiobookOffset        int
		audiobookActiveBook    *AudiobookItem
		audiobookChapters      []AudiobookChapter
		audiobookActiveChapter *AudiobookChapter
		currentChapterIdx      int
		audiobookSegmentIdx    int // 选集分段索引 (0: 1-50集, 1: 51-100集...)
		audiobookPlaying       bool
		audiobookQuery         string
		audiobookDrawerOpen    bool
		audiobookWeb           *mygo.WebView
		audiobookTrack         *AudiobookPlaybackInfo
		audiobookCurrentSec    float64
		audiobookDurationSec   float64
		audiobookIsPaused      bool

		// 随心小说 (Novel)
		novelCategory          string
		novelRankBoard         string // "hot" | "top_rated" | "finished" | "speed"
		novelSubTag            string // "全部" | "玄幻" | "都市" | "重生" ...
		novelItems             []NovelItem
		novelLoading           bool
		novelHasMore           bool
		novelOffset            int
		novelActiveBook        *NovelItem
		novelChapters          []AudiobookChapter
		novelActiveChapter     *AudiobookChapter
		novelReaderContent     string
		novelParagraphs        []string
		novelQuery             string
		novelReaderOpen        bool
		novelFontSize          float32 // 阅读器正文字号 (默认 16px)
		novelParchmentTheme    bool    // 护眼羊皮纸模式开关

		// 最近播放 / 最近阅读 (History)
		historyTab             int // 0: 音乐播放历史, 1: 听书/小说阅读历史
		recentPlayHistory      []netease.Track
		favoriteTracks         []netease.Track // 独立我喜欢的音乐资产列表
		recentReadingHistory   []AudiobookItem
		bookshelfItems         []BookshelfItem // 我的追更书架 (听书+小说跨端持久化)
		syncingHistory         bool

		// 去中心化统一身份卡 & 跨端云同步状态
		cloudIdentity            *identity.Identity
		cloudIdentityMu          sync.Mutex
		firstRunIdentityOpen     bool
		firstRunIdentityPrompted bool
		firstRunIdentityScan     bool
		cloudDeviceID            string
		cloudEngagement     cloudEngagementSummary
		cloudIdentityOpen   bool
		cloudModalTab       int
		cloudShowMnemonic   bool
		cloudShowSyncQR     bool
		cloudSyncQRAddr     string
		cloudSyncQRPass     string
		cloudSyncQRCode     *qr.Code
		cloudBackupQRAddr   string
		cloudBackupQRCode   *qr.Code
		cloudQrTicket       string
		cloudQrPayload      string
		cloudQrBusy         bool
		cloudQrErr          string
		cloudQrPolling      bool
		cloudExportPass     string
		cloudImportInput    string
		cloudImportPass     string
		cloudImportNeedsPass bool
		cloudImportPendingRaw []byte
		cloudImportErr      string
		cloudSyncStatus     string
		cloudSyncBusy       bool
		cloudLastSyncAt     time.Time
		cloudAutoSyncTimer  *time.Timer
		cloudApplyingRemote bool
		engagementAccSec    int
		engagementLastMedia string
		engagementLastCat   string
		cloudDevices        []cloudBoundDevice
		cloudMaxDevices     int
		cloudDeviceLimitHit bool
		cloudReferral       cloudReferralDashboard
		cloudEntitlement    cloudEntitlementStatus
		cloudInviterInput   string
		cloudInviterStatus  string

		trackList  ui.ListState
	// Where the page and the sidebar are scrolled, kept while Now Playing
	// covers them, unbuilt.
	pageScroll ui.ScrollState
	navScroll  ui.ScrollState
	scrolled   route // the page trackList and pageScroll are of

	mineCollapsed, savedCollapsed bool

	query        string
	searchBox    ui.Handle
	topSearchBox ui.Handle
	hotSearches  []netease.HotSearchItem
	hotLoading   bool
	searches     map[route]*searchData // the results of each search, by its page
	searched     route                 // the search last shown, which the sidebar goes back to
	suggestions  suggestState          // what the search field's query may be after

	// 搜索与发现中的歌单分类导航状态 (AlgerMusicPlayer 架构)
	searchCat     string                        // 当前选中的歌单分类，默认 "每日推荐"
	searchCatList []string                      // 歌单分类标签列表 (来自 /api/playlist/catalogue)
	catPlaylists  map[string][]netease.Playlist // 按分类缓存的歌单列表
	catHasMore    map[string]bool               // 各分类是否还有下一页
	catLoading    bool                          // 是否正在加载分类歌单
	catErr        string                        // 分类歌单加载错误
	catScroll     ui.ScrollState                // 歌单分类横向滑动状态

	// 歌单详情页 (Alger 分栏现代风格) 状态
	plFilterOpen    bool
	plFilterKeyword string
	plScroll        ui.ScrollState

	nowPlaying  bool
	npOpen      bool      // Now Playing as it last showed: open or not
	npChangedAt time.Time // when it last opened or closed
	npPane      int       // paneLyrics, paneQueue, paneStage, paneComments, paneProgram or paneCaptions
	npPaneTop   float32   // how far the cover beside the pane starts below its top
	lyricScroll ui.ScrollState
	lyricGlide  lyricGlide
	lyricAt     int
	lyricTrack  int64
	queueList   ui.ListState
	queueAt     int // the row of the queue pane last scrolled to, -1 while it is hidden
	comments    commentState
	tabCount    rollState // the count on the comments' tab, as it rolls

	fmMode        int    // the FM mode chosen, in fmModes
	radioStarting string // the radio asked for its first songs, or ""

	scrub      float64
	scrubbing  bool
	volume     float64
	volumeOpen bool // the volume popover of the player bar shows
	mutedFrom  float64

	rowBars barState
	// underTop and underBottom say whether the page has content under its
	// bars, which show their scroll edges then.
	underTop, underBottom bool
	barScrub              scrubState
	npScrub               scrubState
	backdropCache         backdropCache // the backdrop of Now Playing, as last painted
	npArt                 *artwork      // the cover whose colors Now Playing shows
	npCoverState          coverState    // the cover of Now Playing, as it is tilted and flicked
	wallState             wallState     // the wall of the queue's covers, as it is dragged
	quiet                 quietState    // the quiet parts of the song playing, for its hot comments
	captions              captionState  // the episode playing's captions, and the model that writes them
	sig                   playerSig
	quitting              bool

	settings        settings
	settingsWin     *mygo.Window
	desktopLyricWin         *mygo.Window
	desktopLyricPaletteOpen bool
	desktopLyricLockHover   bool
	desktopLyricLockStop    chan struct{}
	taskbarPlayerWin        *mygo.Window
	taskbarAnchorStop       chan struct{}
	playlistDrawerOpen      bool
	playlistDrawerScroll    ui.ScrollState
	cacheUsed       int64 // the bytes the song cache takes, -1 until measured
	updates     bool  // the update plugin is used (useUpdater)

	restored     bool   // playback picked up where it was left
	savedSession string // the session as last kept
	sessionDue   bool   // a save of the session is due
}

// post runs fn on the main thread and redraws both windows. Without a
// window, as in tests, it drops fn.
func (a *app) post(fn func()) {
	if a.postUI != nil {
		a.postUI(func() {
			fn()
			a.redraw()
		})
		return
	}
	if a.win == nil {
		return
	}
	a.win.Update(func() {
		fn()
		a.redraw()
	})
}

func (a *app) redraw() {
	if a.win != nil {
		a.win.Invalidate()
	}
	if a.notch != nil && a.notch.win != nil {
		a.notch.win.Invalidate()
	}
	if a.desktopLyricWin != nil {
		a.desktopLyricWin.Invalidate()
	}
	if a.taskbarPlayerWin != nil {
		a.taskbarPlayerWin.Invalidate()
	}
}

// shotHook, when set, drives the app to check its design.
var shotHook func(a *app)

func (a *app) showMain() {
	if a.win != nil {
		if a.win.IsMinimized() {
			a.win.Restore()
		}
		a.win.Show()
		a.win.Focus()
		// From the menu bar alone the app may be inactive.
		mygo.App.Focus()
	}
}

// Run runs the app until it quits.
func Run() error {
	// Enable HEVC / H.265 hardware decoding and allow seamless autoplay in embedded WebView2
	if os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS") == "" {
		_ = os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "--enable-features=PlatformHEVCDecoderSupport --autoplay-policy=no-user-gesture-required")
	}

	a := &app{
		playlists:  map[int64]*netease.Playlist{},
		loadingPl:  map[int64]bool{},
		plErr:      map[int64]string{},
		artists:    map[int64]*artistData{},
		albums:     map[int64]*albumData{},
		users:      map[int64]*userData{},
		podcasts:   map[int64]*podcastData{},
		podcastTab: &podcastTab{},
		route:      route{page: pageHome},
		localCollapsed:      true,
		activeDramaTab:      0,
		dramaPage:           1,
			nowPlaying:          false,
			npPane:              paneLyrics,
			searches:            map[route]*searchData{},
			searchCat:           "每日推荐",
			catPlaylists:        map[string][]netease.Playlist{},
			lyricAt:             -1,
			queueAt:             -1,
			cacheUsed:           -1,
			dramaWidescreenMode: true,
			dramaAutoNext:       true,
			dramaMiniPiP:        false,
		dramaLastEpisodeMap: make(map[string]int),
			nodeCreditTier:      "待评估",
			nodeSessionStart:    time.Now(),
			nodeUploadSpeed:     0.0,
			nodeDownloadSpeed:   0.0,
			nodeUploadCapMbps:   35,
			nodeCachedBytes:     0,
			nodeTotalQuotaBytes: 100 * 1024 * 1024 * 1024,
			nodeEarnedXFB:       0.0,
			nodeOffsetRMB:       0.0,
			nodeStandbyMinor:    "0.00",
			nodeBusinessMinor:   "0.00",
			nodeScheduleMode:    "continuous",
			nodeWakeOnShare:     true,
			nodePauseOnBattery:  true,
			nodeTab:             0,
		}
			a.stationBridge = &stationOriginBridge{}
			mygo.BindAs("StationOriginPlayer", a.stationBridge)
			moveOldData()
			a.useUpdater()
		mygo.App.WhenReady(func() {
			a.settings = loadSettings()
			a.settings.LyricsStage = false
			a.settings.applyAppearance()
			a.npPane = a.lyricsPaneChosen()
			// Before the window: on Windows it lays out its content as it is
			// made, and the view asks the player what plays.
			a.art = newArtCache(a.post)
			a.pl = player.New(a.post)
			a.pl.Quality = func() string { return a.settings.Quality }
			a.pl.Normalize = func() bool { return a.settings.Normalize }
			a.pl.Cache = newSongCache(a.settings.CacheMB)
			a.pl.Changed = func() {
				if a.pl.Playing() {
					a.stopOtherAudioSources("music")
				}
				if cur := a.pl.Current(); cur != nil {
					a.recordTrackHistory(*cur)
				}
				a.keepSession()
				a.syncCaptions()
			}
			a.volume = a.settings.Volume
			a.pl.SetVolume(a.volume)
			a.loadRecentHistory()
			go a.bootstrapIdentityAndCloudSync()

				// Default desktop bounds referencing AlgerMusicPlayer (1782x1059 / user reference screenshot 1848x1086)
				initW, initH := 1782, 1059
				if appData := os.Getenv("APPDATA"); appData != "" {
					algerCfgPath := filepath.Join(appData, "AlgerMusicPlayer", "config.json")
					if data, err := os.ReadFile(algerCfgPath); err == nil {
						var cfg struct {
							WindowState struct {
								Width  int `json:"width"`
								Height int `json:"height"`
							} `json:"windowState"`
						}
						if err := json.Unmarshal(data, &cfg); err == nil && cfg.WindowState.Width >= 1280 && cfg.WindowState.Height >= 720 {
							initW = cfg.WindowState.Width
							initH = cfg.WindowState.Height
						}
					}
				}
				if d := mygo.Screen.PrimaryDisplay(); d.WorkArea.Width > 0 && d.WorkArea.Height > 0 {
					maxW := int(float64(d.WorkArea.Width) * 0.96)
					maxH := int(float64(d.WorkArea.Height) * 0.96)
					if initW > maxW {
						initW = maxW
					}
					if initH > maxH {
						initH = maxH
					}
					if initW < 1280 {
						initW = min(1280, d.WorkArea.Width)
					}
				}

				a.win = mygo.NewWindow(mygo.WindowOptions{
					Title:         "闪播影音",
					Width:         initW,
					Height:        initH,
					MinWidth:      1280,
					MinHeight:     720,
					StateKey:      "main",
					TitleBarStyle: mygo.TitleBarHidden,
					// As tall as the edge over a page (Linux, Windows).
					TitleBarHeight: buttonsHeight,
					// Inset from the corner, within the sidebar, as macOS 26's
					// apps with a sidebar place them.
					TrafficLightPosition: &mygo.Point{X: 20, Y: 20},
					Vibrancy:             mygo.VibrancySidebar,
					BackgroundColor:      "light-dark(#ffffff, #141416)",
					Content:              ui.View(a.view),
				})

				if len(brandIconPNG) > 0 {
					_ = mygo.App.Dock.SetIcon(brandIconPNG)
					_ = a.win.SetIcon(brandIconPNG)
				}
				a.loadWatchedDramaEpisodes()
				a.dramaLibrary = loadDramaLibrary(dramaLibraryPath())

				// Ensure stale legacy window state (<= 1366 or <= 800) is upgraded to match AlgerMusicPlayer's spacious layout
				if curW, curH := a.win.Size(); curW <= 1366 || curH <= 800 {
					a.win.SetSize(initW, initH)
					a.win.Center()
				}
			a.setMenu()
		a.boot()
		a.autoResumeNodeServiceIfAuthorized()
		// The notch player is macOS's, over its menu bar: elsewhere it would
		// hang at the top of the screen as a black box.
		if runtime.GOOS == "darwin" {
			a.notch = newNotch(a)
		}
		// From the menu bar alone, the Dock icon shows while the window
		// does.
		a.syncDock()
		a.win.OnShow(a.syncDock)
		a.win.OnHide(a.syncDock)
		// Shown or switched to the morning after, it shows the new day's.
		a.win.OnFocus(a.freshenHome)
		a.applyTray()
		go a.refreshAppIconsAfterUpgrade()
		if runtime.GOOS == "windows" && (a.settings.TaskbarPlayerOpen == nil || *a.settings.TaskbarPlayerOpen) {
			a.openTaskbarPlayer()
		}
		if shotHook != nil {
			shotHook(a)
		}
			// Closing the window: follow user preference (ask / minimize / close)
			a.win.OnClose(func(e *mygo.CloseEvent) {
				if a.quitting {
					return
				}
				e.PreventDefault()
				action := a.settings.CloseAction
				if action == "" {
					action = "ask"
				}
				switch action {
				case "minimize":
					if runtime.GOOS == "darwin" || a.tray != nil {
						a.win.Hide()
					} else {
						a.win.Minimize()
					}
				case "close":
					a.quitting = true
		a.stopTaskbarAnchorWatch()
		if a.taskbarPlayerWin != nil {
			a.taskbarPlayerWin.Close()
		}
					mygo.App.Quit()
				default: // "ask"
					a.closeConfirm.open = true
					a.closeConfirm.remember = false
					a.redraw()
				}
			})
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		a.leaveCinema()
		a.captureDramaProgress()
		a.flushDramaLibrary()
		a.closeNodeService()
		a.cancelStationPlayback()
		a.quitting = true
		a.stopTaskbarAnchorWatch()
		if a.taskbarPlayerWin != nil {
			a.taskbarPlayerWin.Close()
		}
		a.settings.Volume = a.volume
		a.settings.save()
		a.saveSession()
		a.saveWatchedDramaEpisodes()
		if write := a.transcriptWrite(); write != nil {
			write()
		}
	})
	// Windows leaves an icon in the notification area after its app until
	// the pointer passes over it.
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		if a.tray != nil {
			a.tray.Destroy()
		}
	})
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnActivate(func(bool) { a.showMain() })
	return mygo.App.Run()
}

func (a *app) getStationCurrentEpisodeNumber() int {
	vm := a.stationCatalog
	if vm == nil || vm.selectedID == "" {
		return 1
	}
	if vm.selectedEpisodeID != "" {
		for _, ep := range vm.episodes {
			if ep.EpisodeID == vm.selectedEpisodeID {
				return ep.EpisodeNumber
			}
		}
	}
	if a.dramaLastEpisodeMap != nil {
		if ep, ok := a.dramaLastEpisodeMap[vm.selectedID]; ok && ep > 0 {
			return ep
		}
	}
	return 1
}

func (a *app) setStationCurrentEpisodeNumber(epNum int) {
	vm := a.stationCatalog
	if vm == nil || vm.selectedID == "" || epNum < 1 {
		return
	}
	if a.dramaLastEpisodeMap == nil {
		a.dramaLastEpisodeMap = make(map[string]int)
	}
	a.dramaLastEpisodeMap[vm.selectedID] = epNum
}

// myFavoritesId returns the ID of the user's "I Like" playlist, or 0 if none found.
func (a *app) myFavoritesId() int64 {
	if len(a.mine) > 0 {
		return a.mine[0].ID
	}
	return 0
}

// recordTrackHistory appends or moves a track to the front of recentPlayHistory.
func (a *app) recordTrackHistory(tr netease.Track) {
	if tr.ID == 0 {
		return
	}
	for i, t := range a.recentPlayHistory {
		if t.ID == tr.ID {
			a.recentPlayHistory = append(a.recentPlayHistory[:i], a.recentPlayHistory[i+1:]...)
			break
		}
	}
	a.recentPlayHistory = append([]netease.Track{tr}, a.recentPlayHistory...)
	if len(a.recentPlayHistory) > 200 {
		a.recentPlayHistory = a.recentPlayHistory[:200]
	}
	a.saveRecentHistory()
}

// recordReadingHistory appends or moves an audiobook/novel to the front of reading history.
func (a *app) recordReadingHistory(item AudiobookItem) {
	if item.BookID == "" {
		return
	}
	for i, b := range a.recentReadingHistory {
		if b.BookID == item.BookID {
			a.recentReadingHistory = append(a.recentReadingHistory[:i], a.recentReadingHistory[i+1:]...)
			break
		}
	}
	a.recentReadingHistory = append([]AudiobookItem{item}, a.recentReadingHistory...)
	if len(a.recentReadingHistory) > 200 {
		a.recentReadingHistory = a.recentReadingHistory[:200]
	}
	a.saveRecentHistory()
}

// BookshelfItem keeps a user's tracked audiobook or novel with its latest reading/listening progress.
type BookshelfItem struct {
	BookID      string    `json:"bookId"`
	Title       string    `json:"title"`
	Author      string    `json:"author"`
	CoverURL    string    `json:"coverUrl"`
	Category    string    `json:"category"`
	Type        string    `json:"type"` // "audiobook" or "novel"
	LastChapter string    `json:"lastChapter,omitempty"`
	LastIndex   int       `json:"lastIndex,omitempty"`
	LastTime    time.Time `json:"lastTime,omitempty"`
	IsFavorite  bool      `json:"isFavorite"` // user actively added to shelf
}

func bookshelfFilePath() string {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "bookshelf.json")
}

func (a *app) loadBookshelf() {
	p := bookshelfFilePath()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var items []BookshelfItem
	if err := json.Unmarshal(b, &items); err == nil {
		a.bookshelfItems = items
	}
}

func (a *app) saveBookshelf() {
	p := bookshelfFilePath()
	if p == "" {
		return
	}
	b, err := json.Marshal(a.bookshelfItems)
	if err == nil {
		os.MkdirAll(filepath.Dir(p), 0o700)
		os.WriteFile(p, b, 0o600)
		a.scheduleCloudAutoSync()
	}
}

// updateBookshelfRecord updates or appends a book's reading/listening progress and persists it.
func (a *app) updateBookshelfRecord(item BookshelfItem) {
	if item.BookID == "" {
		return
	}
	found := false
	for i, existing := range a.bookshelfItems {
		if existing.BookID == item.BookID {
			if !item.IsFavorite && existing.IsFavorite {
				item.IsFavorite = true
			}
			a.bookshelfItems[i] = item
			found = true
			break
		}
	}
	if !found {
		a.bookshelfItems = append([]BookshelfItem{item}, a.bookshelfItems...)
	}
	a.saveBookshelf()
}

// toggleBookshelfFavorite toggles bookmarking a book into user's 追更书架.
func (a *app) toggleBookshelfFavorite(item BookshelfItem) bool {
	if item.BookID == "" {
		return false
	}
	fav := true
	found := false
	for i, existing := range a.bookshelfItems {
		if existing.BookID == item.BookID {
			fav = !existing.IsFavorite
			a.bookshelfItems[i].IsFavorite = fav
			found = true
			break
		}
	}
	if !found {
		item.IsFavorite = true
		a.bookshelfItems = append([]BookshelfItem{item}, a.bookshelfItems...)
		fav = true
	}
	a.saveBookshelf()
	return fav
}

// isBookshelfFavorite checks if a book is explicitly added to the shelf.
func (a *app) isBookshelfFavorite(bookID string) bool {
	for _, b := range a.bookshelfItems {
		if b.BookID == bookID && b.IsFavorite {
			return true
		}
	}
	return false
}

// getBookshelfProgress returns the last reading/listening chapter info if recorded.
func (a *app) getBookshelfProgress(bookID string) (lastChapter string, lastIdx int, found bool) {
	for _, b := range a.bookshelfItems {
		if b.BookID == bookID && b.LastChapter != "" {
			return b.LastChapter, b.LastIndex, true
		}
	}
	return "", 0, false
}
