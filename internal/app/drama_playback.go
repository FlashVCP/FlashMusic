package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"netease-music-mygo/internal/vcp"
)

const dramaEpisodeRangeSize = 80
const dramaEpisodeColumns = 5
const dramaEpisodeRowHeight = 42
const dramaStateTitlePrefix = "mygo:drama-state:"

type dramaPlaybackSession struct {
	token     string
	url       string
	scope     string
	drama     *vcp.DramaItem
	episode   int
	resume    float64
	failed    bool
	sequence  uint64
	lastSaved time.Time
	finished  bool
}

type dramaPlaybackReport struct {
	Token    string  `json:"token"`
	Sequence uint64  `json:"sequence"`
	Second   float64 `json:"second"`
	Ended    bool    `json:"ended"`
}

func (a *app) revealDramaEpisode() {
	index := max(0, a.activeEpisodeIndex)
	a.dramaEpRangeStart = index / dramaEpisodeRangeSize * dramaEpisodeRangeSize
	row := (index - a.dramaEpRangeStart) / dramaEpisodeColumns
	a.dramaDrawerScroll.Y = float32(max(0, row-2) * dramaEpisodeRowHeight)
}

func (a *app) openDrama(drama *vcp.DramaItem) {
	if drama == nil || drama.AwaitingRelease {
		return
	}
	a.loadDramaSeasons(drama)
	if a.dramaPlaying && a.activeDramaID == drama.ID && a.dramaPlayback.scope == currentDramaScope() {
		a.activeDramaTab, a.dramaMiniPiP = 1, false
		a.revealDramaEpisode()
		a.redraw()
		return
	}
	if failed := a.dramaPlayback; failed.failed && failed.scope == currentDramaScope() && failed.drama.ID == drama.ID {
		a.playDramaFrom(drama, failed.episode, failed.resume)
		return
	}
	index, second := a.dramaResumePoint(drama)
	a.playDramaFrom(drama, index, second)
}

func (a *app) loadDramaSeasons(drama *vcp.DramaItem) {
	if drama == nil {
		return
	}
	cloudID := strings.TrimSpace(drama.CloudDramaID)
	if cloudID == "" && drama.ID > 0 {
		cloudID = "drama-" + strconv.FormatInt(drama.ID, 10)
	}
	if cloudID == "" || a.dramaSeasonsDramaID == cloudID {
		return
	}
	a.dramaSeasonsDramaID = cloudID
	a.dramaSeasons = nil
	a.dramaRelated = nil
	a.dramaSeasonsLoading = true
	title := drama.Title
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		seasons, related, err := vcp.FetchDramaSeasons(ctx, cloudID, title)
		a.post(func() {
			if a.dramaSeasonsDramaID != cloudID {
				return
			}
			a.dramaSeasonsLoading = false
			if err == nil {
				a.dramaSeasons = seasons
				a.dramaRelated = related
			}
			a.redraw()
		})
	}()
}

func (a *app) dramaResumePoint(drama *vcp.DramaItem) (int, float64) {
	record := a.dramaLibrary.lookup(currentDramaScope(), drama.ID)
	if record == nil || record.WatchedAt.IsZero() || record.EpisodeIndex < 0 ||
		record.EpisodeIndex >= max(1, dramaEpisodeCount(drama)) {
		return 0, 0
	}
	if record.Completed {
		return min(record.EpisodeIndex+1, max(0, dramaEpisodeCount(drama)-1)), 0
	}
	return record.EpisodeIndex, record.Second
}

func dramaEpisodeCount(drama *vcp.DramaItem) int {
	if len(drama.Episodes) > 0 {
		return len(drama.Episodes)
	}
	return drama.EpisodeCount
}

func (a *app) playDramaFrom(drama *vcp.DramaItem, index int, second float64) {
	if drama == nil || drama.AwaitingRelease || index < 0 || index >= max(1, dramaEpisodeCount(drama)) {
		return
	}
	a.captureDramaProgress()
	a.flushDramaLibrary()

	vcp.SaveDrama(drama)
	vcp.PrewarmDramaPlayback(drama)
	vcp.PrefetchDramaEpisodes(drama.ID, index, 3)
	a.activeDramaID, a.activeEpisodeIndex = drama.ID, index
	a.revealDramaEpisode()
	a.activeDramaTab, a.dramaPlaying, a.dramaMiniPiP = 1, true, false
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		a.dramaPlaying = false
		return
	}
	token := hex.EncodeToString(nonce[:])
	a.dramaPlayback = dramaPlaybackSession{token: token, scope: currentDramaScope(), drama: drama, episode: index, resume: second}
	a.stopOtherAudioSources("drama")

	if a.dramaMPV == nil {
		if p, err := newDramaMPVPlayer(a); err == nil {
			a.dramaMPV = p
		} else {
			log.Printf("FlashMusic: init libmpv failed, falling back to WebView2: %v", err)
		}
	}
	if a.dramaMPV != nil {
		a.dramaMPV.PlayEpisode(drama, index, second, token)
		a.redraw()
		return
	}

	embedURL := vcp.AttachTheaterGateway(vcp.GetDramaEpisodeEmbedURL(drama, index), drama, index)
	a.dramaPlayback.url = dramaPlaybackURL(embedURL, token, second)

	if err := a.playVideo(a.dramaPlayback.url); err != nil {
		a.failDramaPlayback(token)
	}
	a.redraw()
}

func dramaPlaybackURL(raw, token string, second float64) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	q.Set("playback_token", token)
	if isDramaPlaybackSecond(second) && second > 0 {
		q.Set("resume_second", strconv.FormatFloat(second, 'f', 3, 64))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func isDramaPlaybackSecond(second float64) bool {
	return !math.IsNaN(second) && !math.IsInf(second, 0) && second >= 0 && second <= 86400
}

func (a *app) consumeDramaProgress(report dramaPlaybackReport) bool {
	session := &a.dramaPlayback
	if session.drama == nil || session.token == "" || session.token != report.Token || report.Sequence <= session.sequence ||
		!isDramaPlaybackSecond(report.Second) {
		return false
	}
	session.sequence = report.Sequence
	session.finished = report.Ended
	session.resume = report.Second
	now := time.Now()
	a.dramaLibrary.checkpoint(session.scope, session.drama, session.episode, report.Second, report.Ended, now)
	if report.Ended {
		a.markDramaEpisodeWatched(session.drama, session.episode)
	}
	if report.Ended || now.Sub(session.lastSaved) >= 3*time.Second {
		session.lastSaved = now
		a.flushDramaLibrary()
		if session.drama != nil && report.Second > 0 {
			a.pushSingleCloudProgress("drama", strconv.FormatInt(session.drama.ID, 10), session.drama.Title, resolveDramaCoverURL(session.drama), session.drama.Category, session.episode, report.Second, now)
		}
	}
	return true
}

func (a *app) failDramaPlayback(token string) {
	if token == "" || token != a.dramaPlayback.token {
		return
	}
	a.captureDramaProgress()
	a.flushDramaLibrary()
	a.dramaPlayback.token = ""
	a.dramaPlayback.failed = true
	a.dramaPlaying = false
	a.videoWebURL = ""
	a.redraw()
}

func (a *app) captureDramaProgress() {
	if a.dramaPlayback.token == "" || a.dramaPlayback.finished {
		return
	}
	if a.dramaMPV != nil {
		snap := a.dramaMPV.snapshot()
		if snap.position > 0 {
			a.consumeDramaProgress(dramaPlaybackReport{
				Token:    a.dramaPlayback.token,
				Sequence: uint64(time.Now().UnixNano()),
				Second:   snap.position,
				Ended:    false,
			})
		}
		return
	}
	if a.videoWeb == nil || a.videoWeb.IsDestroyed() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	result, err := a.videoWeb.Page().EvalContext(ctx, "window.__fmDramaState ? window.__fmDramaState() : ''")
	if encoded, ok := result.(string); err == nil && ok && encoded != "" {
		a.acceptDramaProgress(encoded)
	}
}

func (a *app) acceptDramaProgress(raw string) bool {
	var report dramaPlaybackReport
	return json.Unmarshal([]byte(raw), &report) == nil && a.consumeDramaProgress(report) && report.Ended
}

func (a *app) flushDramaLibrary() {
	wasDirty := a.dramaLibrary.dirty
	if err := a.dramaLibrary.save(); err != nil {
		log.Printf("FlashMusic: save theater library: %v", err)
		return
	}
	if wasDirty {
		a.scheduleCloudAutoSync()
	}
}
