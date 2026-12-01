package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const biliBrowserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

type liveCategorySpec struct {
	Label        string
	ParentAreaID int
	AreaID       int
}

var liveCategories = []liveCategorySpec{
	{Label: "热门电台", ParentAreaID: 5, AreaID: 0},
	{Label: "唱见电台", ParentAreaID: 5, AreaID: 190},
	{Label: "聊天电台", ParentAreaID: 5, AreaID: 192},
	{Label: "娱乐现场", ParentAreaID: 1, AreaID: 0},
	{Label: "虚拟主播", ParentAreaID: 9, AreaID: 0},
}

type biliLiveRoom struct {
	RoomID     int64  `json:"roomid"`
	UID        int64  `json:"uid"`
	Title      string `json:"title"`
	Uname      string `json:"uname"`
	Online     int64  `json:"online"`
	UserCover  string `json:"user_cover"`
	SystemCover string `json:"system_cover"`
	Cover      string `json:"cover"`
	Face       string `json:"face"`
	AreaName   string `json:"area_name"`
	ParentName string `json:"parent_name"`
}

func (r biliLiveRoom) bestCover() string {
	for _, u := range []string{r.UserCover, r.Cover, r.SystemCover} {
		u = strings.TrimSpace(u)
		if u != "" {
			if strings.HasPrefix(u, "http://") {
				u = "https://" + strings.TrimPrefix(u, "http://")
			}
			return u
		}
	}
	return ""
}

func formatOnlineCount(n int64) string {
	if n >= 10000 {
		return fmt.Sprintf("%.1f万", float64(n)/10000.0)
	}
	return fmt.Sprintf("%d", n)
}

type liveState struct {
	category   string
	rooms      []biliLiveRoom
	cache      map[string]liveCacheEntry
	page       int
	hasMore    bool
	loading    bool
	err        string
	seq        uint64
	selected   *biliLiveRoom
	streamBusy bool
	streamErr  string
	streamURL  string
	token      string
	paused     bool
}

type liveCacheEntry struct {
	rooms   []biliLiveRoom
	page    int
	hasMore bool
	at      time.Time
}

type radioCategorySpec struct {
	Label string
	Query string
}

var radioCategories = []radioCategorySpec{
	{Label: "主持谈话", Query: "tag=talk"},
	{Label: "华语广播", Query: "language=chinese"},
	{Label: "新闻访谈", Query: "tag=news"},
	{Label: "流行音乐", Query: "tag=pop"},
	{Label: "爵士布鲁斯", Query: "tag=jazz"},
	{Label: "古典钢琴", Query: "tag=classical"},
}

type radioStation struct {
	StationUUID string `json:"stationuuid"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	URLResolved string `json:"url_resolved"`
	Favicon     string `json:"favicon"`
	Tags        string `json:"tags"`
	Country     string `json:"country"`
	CountryCode string `json:"countrycode"`
	Language    string `json:"language"`
	Bitrate     int    `json:"bitrate"`
	Codec       string `json:"codec"`
	Votes       int    `json:"votes"`
	ClickCount  int    `json:"clickcount"`
}

func (s radioStation) streamURL() string {
	if u := strings.TrimSpace(s.URLResolved); u != "" {
		return u
	}
	return strings.TrimSpace(s.URL)
}

type radioCacheEntry struct {
	stations []radioStation
	hasMore  bool
	at       time.Time
}

type radioState struct {
	category string
	stations []radioStation
	cache    map[string]radioCacheEntry
	hasMore  bool
	loading  bool
	err      string
	seq      uint64
	playing  *radioStation
	token    string
	status   string
	paused   bool
}

var liveRadioHTTP = &http.Client{Timeout: 10 * time.Second}

func fetchBiliLiveRooms(ctx context.Context, parentAreaID, areaID, page int) ([]biliLiveRoom, error) {
	if page < 1 {
		page = 1
	}
	endpoint := fmt.Sprintf(
		"https://api.live.bilibili.com/room/v3/area/getRoomList?platform=web&parent_area_id=%d&cate_id=0&area_id=%d&sort_type=online&page=%d&page_size=24",
		parentAreaID, areaID, page,
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", biliBrowserUA)
	req.Header.Set("Referer", "https://live.bilibili.com/")
	resp, err := liveRadioHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			List []biliLiveRoom `json:"list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	if parsed.Code != 0 {
		return nil, fmt.Errorf("Bilibili 直播接口返回异常 (%d): %s", parsed.Code, parsed.Message)
	}
	return parsed.Data.List, nil
}

func fetchBiliLivePlayURL(ctx context.Context, roomID int64) (string, error) {
	endpoint := fmt.Sprintf(
		"https://api.live.bilibili.com/room/v1/Room/playUrl?cid=%d&platform=h5&quality=4",
		roomID,
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", biliBrowserUA)
	req.Header.Set("Referer", "https://live.bilibili.com/")
	resp, err := liveRadioHTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return "", err
	}
	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Durl []struct {
				URL string `json:"url"`
			} `json:"durl"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	if parsed.Code != 0 || len(parsed.Data.Durl) == 0 || parsed.Data.Durl[0].URL == "" {
		return "", fmt.Errorf("未获取到可用直播流 (%d): %s", parsed.Code, parsed.Message)
	}
	return parsed.Data.Durl[0].URL, nil
}

var radioBrowserHosts = []string{
	"https://de1.api.radio-browser.info",
	"https://fi1.api.radio-browser.info",
	"https://at1.api.radio-browser.info",
}

func fetchRadioStations(ctx context.Context, queryParam string, offset int) ([]radioStation, error) {
	if offset < 0 {
		offset = 0
	}
	var lastErr error
	for _, host := range radioBrowserHosts {
		endpoint := fmt.Sprintf(
			"%s/json/stations/search?limit=24&offset=%d&hidebroken=true&order=clickcount&reverse=true&%s",
			host, offset, queryParam,
		)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "FlashMusic/0.2.0")
		resp, err := liveRadioHTTP.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("Radio Browser HTTP %d", resp.StatusCode)
			continue
		}
		var list []radioStation
		if err := json.Unmarshal(body, &list); err != nil {
			lastErr = err
			continue
		}
		filtered := make([]radioStation, 0, len(list))
		for _, st := range list {
			if st.streamURL() != "" && strings.TrimSpace(st.Name) != "" {
				st.Name = strings.TrimSpace(st.Name)
				filtered = append(filtered, st)
			}
		}
		return filtered, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("无法连接全球电台服务器")
	}
	return nil, lastErr
}

func (a *app) ensureLive() {
	s := &a.live
	if s.category == "" {
		s.category = liveCategories[0].Label
	}
	if s.cache == nil {
		s.cache = make(map[string]liveCacheEntry)
	}
	if len(s.rooms) == 0 && !s.loading && s.err == "" {
		a.loadLiveCategory(s.category, false)
	}
}

func (a *app) loadLiveCategory(cat string, force bool) {
	s := &a.live
	s.category = cat
	if s.cache == nil {
		s.cache = make(map[string]liveCacheEntry)
	}
	if !force {
		if cached, ok := s.cache[cat]; ok && time.Since(cached.at) < 25*time.Second {
			s.rooms = cached.rooms
			s.page = cached.page
			s.hasMore = cached.hasMore
			s.err = ""
			s.loading = false
			return
		}
	}
	spec := liveCategories[0]
	for _, c := range liveCategories {
		if c.Label == cat {
			spec = c
			break
		}
	}
	s.loading = true
	s.err = ""
	s.seq++
	seq := s.seq
	win := a.win
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		rooms, err := fetchBiliLiveRooms(ctx, spec.ParentAreaID, spec.AreaID, 1)
		if win == nil || win.IsDestroyed() {
			return
		}
		win.Update(func() {
			if a.live.seq != seq {
				return
			}
			a.live.loading = false
			if err != nil {
				a.live.err = err.Error()
				return
			}
			a.live.err = ""
			a.live.rooms = rooms
			a.live.page = 1
			a.live.hasMore = len(rooms) >= 24
			a.live.cache[cat] = liveCacheEntry{rooms: rooms, page: 1, hasMore: a.live.hasMore, at: time.Now()}
		})
	}()
}

func (a *app) loadMoreLiveRooms() {
	s := &a.live
	if s.loading || !s.hasMore {
		return
	}
	cat := s.category
	spec := liveCategories[0]
	for _, c := range liveCategories {
		if c.Label == cat {
			spec = c
			break
		}
	}
	nextPage := s.page + 1
	if nextPage < 2 {
		nextPage = 2
	}
	s.loading = true
	seq := s.seq
	win := a.win
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		moreRooms, err := fetchBiliLiveRooms(ctx, spec.ParentAreaID, spec.AreaID, nextPage)
		if win == nil || win.IsDestroyed() {
			return
		}
		win.Update(func() {
			if a.live.seq != seq {
				return
			}
			a.live.loading = false
			if err != nil {
				return
			}
			seen := make(map[int64]bool, len(a.live.rooms))
			for _, r := range a.live.rooms {
				seen[r.RoomID] = true
			}
			for _, r := range moreRooms {
				if !seen[r.RoomID] {
					seen[r.RoomID] = true
					a.live.rooms = append(a.live.rooms, r)
				}
			}
			a.live.page = nextPage
			a.live.hasMore = len(moreRooms) >= 24
			a.live.cache[cat] = liveCacheEntry{rooms: a.live.rooms, page: nextPage, hasMore: a.live.hasMore, at: time.Now()}
		})
	}()
}

func (a *app) ensureDirectMPV() *dramaMPVPlayer {
	if a.cinemaMPV == nil {
		if p, err := newDramaMPVPlayer(a); err == nil {
			a.cinemaMPV = p
		}
	}
	return a.cinemaMPV
}

func (a *app) selectLiveRoom(rm biliLiveRoom) {
	s := &a.live
	// Stop any active audio / radio / cinema playback cleanly
	if a.pl != nil && a.pl.Playing() {
		a.pl.Pause()
	}
	a.radio.playing = nil
	a.radio.status = ""
	a.cinema.selected = nil

	cp := rm
	s.selected = &cp
	s.streamBusy = true
	s.streamErr = ""
	s.streamURL = ""
	s.paused = false
	s.token = fmt.Sprintf("live-%d-%d", rm.RoomID, time.Now().UnixNano())
	tok := s.token
	win := a.win

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		streamURL, err := fetchBiliLivePlayURL(ctx, rm.RoomID)
		if win == nil || win.IsDestroyed() {
			return
		}
		win.Update(func() {
			if a.live.token != tok || a.live.selected == nil {
				return
			}
			a.live.streamBusy = false
			if err != nil {
				a.live.streamErr = err.Error()
				return
			}
			a.live.streamURL = streamURL
			mpvPlayer := a.ensureDirectMPV()
			if mpvPlayer == nil {
				a.live.streamErr = "视频播放器初始化失败"
				return
			}
			mpvPlayer.PlayDirectStream(
				fmt.Sprintf("live-%d", rm.RoomID),
				streamURL,
				1,
				0,
				tok,
				false,
				nil,
				func(event string, token string, _ float64, _ bool, paused bool) {
					if win == nil || win.IsDestroyed() {
						return
					}
					win.Update(func() {
						if a.live.token != token {
							return
						}
						a.live.paused = paused
						if event == "failed" {
							a.live.streamErr = "直播流连接失败或主播已下播，请点击重试"
						}
					})
				},
			)
		})
	}()
}

func (a *app) closeLiveRoom() {
	if a.cinemaMPV != nil {
		a.cinemaMPV.Stop()
	}
	a.live.selected = nil
	a.live.streamBusy = false
	a.live.streamErr = ""
	a.live.streamURL = ""
	a.live.token = ""
	a.setCinemaFullscreen(false)
}

func (a *app) ensureRadio() {
	s := &a.radio
	if s.category == "" {
		s.category = radioCategories[0].Label
	}
	if s.cache == nil {
		s.cache = make(map[string]radioCacheEntry)
	}
	if len(s.stations) == 0 && !s.loading && s.err == "" {
		a.loadRadioCategory(s.category, false)
	}
}

func (a *app) loadRadioCategory(cat string, force bool) {
	s := &a.radio
	s.category = cat
	if s.cache == nil {
		s.cache = make(map[string]radioCacheEntry)
	}
	if !force {
		if cached, ok := s.cache[cat]; ok && time.Since(cached.at) < 60*time.Second {
			s.stations = cached.stations
			s.hasMore = cached.hasMore
			s.err = ""
			s.loading = false
			return
		}
	}
	query := radioCategories[0].Query
	for _, c := range radioCategories {
		if c.Label == cat {
			query = c.Query
			break
		}
	}
	s.loading = true
	s.err = ""
	s.seq++
	seq := s.seq
	win := a.win
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		stations, err := fetchRadioStations(ctx, query, 0)
		if win == nil || win.IsDestroyed() {
			return
		}
		win.Update(func() {
			if a.radio.seq != seq {
				return
			}
			a.radio.loading = false
			if err != nil {
				a.radio.err = err.Error()
				return
			}
			a.radio.err = ""
			a.radio.stations = stations
			a.radio.hasMore = len(stations) >= 24
			a.radio.cache[cat] = radioCacheEntry{stations: stations, hasMore: a.radio.hasMore, at: time.Now()}
		})
	}()
}

func (a *app) loadMoreRadioStations() {
	s := &a.radio
	if s.loading || !s.hasMore {
		return
	}
	cat := s.category
	query := radioCategories[0].Query
	for _, c := range radioCategories {
		if c.Label == cat {
			query = c.Query
			break
		}
	}
	offset := len(s.stations)
	s.loading = true
	seq := s.seq
	win := a.win
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		moreStations, err := fetchRadioStations(ctx, query, offset)
		if win == nil || win.IsDestroyed() {
			return
		}
		win.Update(func() {
			if a.radio.seq != seq {
				return
			}
			a.radio.loading = false
			if err != nil {
				return
			}
			seen := make(map[string]bool, len(a.radio.stations))
			for _, st := range a.radio.stations {
				seen[st.StationUUID] = true
			}
			for _, st := range moreStations {
				if !seen[st.StationUUID] {
					seen[st.StationUUID] = true
					a.radio.stations = append(a.radio.stations, st)
				}
			}
			a.radio.hasMore = len(moreStations) >= 24
			a.radio.cache[cat] = radioCacheEntry{stations: a.radio.stations, hasMore: a.radio.hasMore, at: time.Now()}
		})
	}()
}

func (a *app) playRadioStation(st radioStation) {
	if a.pl != nil && a.pl.Playing() {
		a.pl.Pause()
	}
	a.live.selected = nil
	a.cinema.selected = nil

	cp := st
	s := &a.radio
	s.playing = &cp
	s.status = "正在连接电台实时流…"
	s.paused = false
	s.token = fmt.Sprintf("radio-%s-%d", st.StationUUID, time.Now().UnixNano())
	tok := s.token

	mpvPlayer := a.ensureDirectMPV()
	if mpvPlayer == nil {
		s.status = "音频流播放器初始化失败"
		return
	}
	win := a.win
	mpvPlayer.PlayDirectStream(
		"radio-"+st.StationUUID,
		st.streamURL(),
		1,
		0,
		tok,
		false,
		nil,
		func(event string, token string, _ float64, ready bool, paused bool) {
			if win == nil || win.IsDestroyed() {
				return
			}
			win.Update(func() {
				if a.radio.token != token {
					return
				}
				a.radio.paused = paused
				switch event {
				case "ready":
					if paused {
						a.radio.status = "已暂停收听"
					} else {
						a.radio.status = "实时广播收听中"
					}
				case "failed":
					a.radio.status = "该电台信号暂时无法连接，请切换其他频道"
				case "buffering":
					if !ready {
						a.radio.status = "正在缓冲电台信号…"
					}
				}
			})
		},
	)
}

func (a *app) stopRadio() {
	if a.cinemaMPV != nil {
		a.cinemaMPV.Stop()
	}
	a.radio.playing = nil
	a.radio.status = ""
	a.radio.token = ""
	a.radio.paused = false
}

// rawCoverFill draws an external artwork URL without NetEase ?param= rewriting.
func (a *app) rawCoverFill(c *ui.Context, rawURL string, radius float32) {
	var bmp *ui.Bitmap
	if u := strings.TrimSpace(rawURL); u != "" {
		if _, err := url.ParseRequestURI(u); err == nil {
			bmp = bitmap(a.art.get(u, false))
		}
	}
	box := ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(radius)
	in := artIn(box, bmp)
	if in < 1 {
		box.Background(a.pal.hover)
	}
	box.Children(func() { artImage(c, bmp, radius, in) })
}
