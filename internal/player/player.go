package player

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/audio"

	"netease-music-mygo/internal/lyrics"
	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/source"
	"netease-music-mygo/internal/vcp"
)

type RepeatMode int

const (
	RepeatOff RepeatMode = iota
	RepeatAll
	RepeatOne
)

// Player plays a queue of tracks. Its methods run on the main thread;
// loading happens on goroutines, whose results post brings back there.
type Player struct {
	post func(func())
	// Quality returns the stream level to load, as the settings say.
	Quality func() string
	// Normalize reports whether to even out the loudness of tracks, as
	// the settings say.
	Normalize func() bool
	// Cache keeps the songs played, if set.
	Cache *Cache
	// Changed, if set, hears that what plays, where it is or whether it
	// plays changed.
	Changed func()

	queue   []netease.Track
	order   []int // the queue's indices in play order: shuffled or not
	at      int   // where in order the current track is, -1 for none
	shuffle bool
	repeat  RepeatMode
	volume  float64

	// A radio goes on with the tracks its feed gives, as the queue nears
	// its end, for as long as nothing else is played.
	radio    string
	feed     func(got func([]netease.Track))
	radioGen int  // counts radios, to drop what an old one gives
	feeding  bool // the feed is asked
	awaiting bool // at the queue's end, for what the feed gives

	track   *netease.Track
	out     *audio.Player
	stream  stream
	info    *netease.Stream // what the current track streams
	fade    fader
	gain    float64 // the current track's normalizing gain
	loading    bool
	playing    bool // what the listener wants: false while paused
	err        string
	gen        int // counts loads, to drop the results of stale ones
	loadCancel context.CancelFunc

	lyrics       []lyrics.Line
	lyricsLoaded bool

	// pending holds a seek asked for while the track loads.
	pending time.Duration
	// A seek playing fades out, then lands, then fades in: meanwhile the
	// position is where it goes.
	seeking bool
	seekTo  time.Duration
	seekGen int

	// Lookahead preloading next track
	preloadMu     sync.Mutex
	preloadedID   int64
	preloadedLvl  string
	preloadedDL   *download
	preloadedInfo *netease.Stream

	prefetch *prefetchStore
}

func New(post func(func())) *Player {
	p := &Player{post: post, at: -1, repeat: RepeatAll, volume: 0.8, gain: 1, prefetch: newPrefetchStore()}
	// Music, mixed far enough ahead to play on while macOS keeps the app
	// waiting, as it does while its appearance changes.
	audio.SetLatency(audio.LatencyPlayback)
	// The media keys, and the controls of Control Center.
	mygo.NowPlaying.OnCommand(func(cmd mygo.MediaCommand, pos time.Duration) {
		switch cmd {
		case mygo.MediaPlay, mygo.MediaPause:
			if (cmd == mygo.MediaPlay) != p.playing {
				p.TogglePlay()
			}
		case mygo.MediaNext:
			p.Next()
		case mygo.MediaPrevious:
			p.Prev()
		case mygo.MediaSeek:
			p.Seek(pos)
		}
		p.post(func() {})
	})
	return p
}

// sync shows the system, and Changed, where playback is.
func (p *Player) sync() {
	if p.Changed != nil {
		defer p.Changed()
	}
	if p.track == nil {
		mygo.NowPlaying.Clear()
		return
	}
	state := mygo.PlaybackPaused
	if p.playing {
		state = mygo.PlaybackPlaying
	}
	mygo.NowPlaying.SetPlayback(state, p.Position())
}

// announce shows the system the track, and its cover once loaded.
func (p *Player) announce(t *netease.Track, artwork []byte) {
	state := mygo.PlaybackPaused
	if p.playing {
		state = mygo.PlaybackPlaying
	}
	mygo.NowPlaying.Set(mygo.NowPlayingInfo{
		Title:    t.Name,
		Artist:   t.ArtistNames(),
		Album:    t.Album.Name,
		Artwork:  artwork,
		Duration: t.Length(),
		Position: p.Position(),
		State:    state,
		Commands: mygo.MediaPlay | mygo.MediaPause | mygo.MediaNext | mygo.MediaPrevious | mygo.MediaSeek,
	})
}

func (p *Player) ended() {
	if p.repeat == RepeatOne {
		p.out.Seek(0)
		p.out.Play()
		return
	}
	if p.at+1 >= len(p.order) && p.feed != nil {
		p.awaitFeed()
		return
	}
	if p.at+1 >= len(p.order) && p.repeat == RepeatOff {
		p.playing = false
		p.sync()
		return
	}
	p.Next()
}

// PlayQueue replaces the queue with tracks and plays the one at start.
func (p *Player) PlayQueue(tracks []netease.Track, start int) {
	if len(tracks) == 0 {
		return
	}
	p.clearPreload()
	p.endRadio()
	start = min(max(start, 0), len(tracks)-1)
	p.queue = append([]netease.Track(nil), tracks...)
	p.order = make([]int, len(p.queue))
	for i := range p.order {
		p.order[i] = i
	}
	if p.shuffle {
		p.shuffleOrder(start)
		p.load(0)
		return
	}
		p.load(start)
	}

// PlayNext inserts t immediately after the current playing track.
func (p *Player) PlayNext(t netease.Track) {
	if len(p.queue) == 0 || p.at < 0 {
		p.PlayQueue([]netease.Track{t}, 0)
		return
	}

	existingQueueIdx := -1
	for i, q := range p.queue {
		if q.ID == t.ID {
			existingQueueIdx = i
			break
		}
	}

	targetQueueIdx := existingQueueIdx
	if targetQueueIdx == -1 {
		p.queue = append(p.queue, t)
		targetQueueIdx = len(p.queue) - 1
	}

	newOrder := make([]int, 0, len(p.order)+1)
	orderPos := -1
	for i, qIdx := range p.order {
		if qIdx == targetQueueIdx {
			orderPos = i
			continue
		}
		newOrder = append(newOrder, qIdx)
	}

	if orderPos >= 0 && orderPos < p.at {
		p.at--
	}

	insertAt := min(p.at+1, len(newOrder))
	newOrder = append(newOrder[:insertAt], append([]int{targetQueueIdx}, newOrder[insertAt:]...)...)
	p.order = newOrder
	p.sync()
}

// AppendQueue adds t to the very end of the playback queue.
func (p *Player) AppendQueue(t netease.Track) {
	if len(p.queue) == 0 {
		p.PlayQueue([]netease.Track{t}, 0)
		return
	}

	existingQueueIdx := -1
	for i, q := range p.queue {
		if q.ID == t.ID {
			existingQueueIdx = i
			break
		}
	}

	targetQueueIdx := existingQueueIdx
	if targetQueueIdx == -1 {
		p.queue = append(p.queue, t)
		targetQueueIdx = len(p.queue) - 1
		p.order = append(p.order, targetQueueIdx)
	} else {
		orderPos := -1
		newOrder := make([]int, 0, len(p.order))
		for i, qIdx := range p.order {
			if qIdx == targetQueueIdx {
				orderPos = i
				continue
			}
			newOrder = append(newOrder, qIdx)
		}
		if orderPos >= 0 && orderPos < p.at {
			p.at--
		}
		newOrder = append(newOrder, targetQueueIdx)
		p.order = newOrder
	}
	p.sync()
}

// AppendQueueAll appends tracks not yet in the playback queue to the end and returns how many were added.
func (p *Player) AppendQueueAll(tracks []netease.Track) int {
	if len(tracks) == 0 {
		return 0
	}
	if len(p.queue) == 0 {
		p.PlayQueue(tracks, 0)
		return len(tracks)
	}
	seen := make(map[int64]bool, len(p.queue))
	for _, q := range p.queue {
		seen[q.ID] = true
	}
	added := 0
	for _, t := range tracks {
		if t.ID == 0 || seen[t.ID] {
			continue
		}
		seen[t.ID] = true
		p.queue = append(p.queue, t)
		p.order = append(p.order, len(p.queue)-1)
		added++
	}
	if added > 0 {
		p.sync()
	}
	return added
}

// PlaySingle plays a single track immediately. If it's already in queue, jumps to it.
func (p *Player) PlaySingle(t netease.Track) {
	if len(p.queue) == 0 {
		p.PlayQueue([]netease.Track{t}, 0)
		return
	}
	for i, q := range p.queue {
		if q.ID == t.ID {
			p.Jump(i)
			return
		}
	}
	p.PlayNext(t)
	p.Next()
}

// PlayRadio plays tracks in their order, then goes on with those feed
// gives as the queue nears its end, until something else is played. The
// radio's name says which it is. feed calls got on the main thread.
func (p *Player) PlayRadio(name string, tracks []netease.Track, feed func(got func([]netease.Track))) {
	if len(tracks) == 0 {
		return
	}
	shuffle := p.shuffle
	p.shuffle = false
	p.PlayQueue(tracks, 0)
	p.shuffle = shuffle
	p.AttachRadio(name, feed)
}

// RadioFrom makes the track playing the first of a radio's queue, which
// goes on with tracks, then with those feed gives: without starting it
// over.
func (p *Player) RadioFrom(name string, tracks []netease.Track, feed func(got func([]netease.Track))) {
	if p.track == nil {
		return
	}
	p.queue, p.order, p.at = []netease.Track{*p.track}, []int{0}, 0
	p.appendTracks(tracks)
	p.AttachRadio(name, feed)
}

// AttachRadio makes the queue the radio name's, which feed goes on with,
// as after restoring a session that played it.
func (p *Player) AttachRadio(name string, feed func(got func([]netease.Track))) {
	p.endRadio()
	p.radio, p.feed = name, feed
	p.refill()
}

// EndRadio stops the radio playing: the song playing plays on, but the
// songs the radio queued after it go, and it adds no more.
func (p *Player) EndRadio() {
	if p.radio == "" && p.feed == nil {
		return
	}
	awaiting := p.awaiting
	p.endRadio()
	if p.at >= 0 && p.at+1 < len(p.order) {
		kept := make([]netease.Track, p.at+1)
		for i, k := range p.order[:p.at+1] {
			kept[i] = p.queue[k]
		}
		p.queue, p.order = kept, make([]int, len(kept))
		for i := range p.order {
			p.order[i] = i
		}
	}
	if awaiting {
		// At its end, waiting for more: nothing plays on.
		p.playing = false
		p.sync()
	}
}

func (p *Player) endRadio() {
	p.radioGen++
	p.radio, p.feed, p.feeding, p.awaiting = "", nil, false, false
}

// Radio returns the name of the radio playing, or "".
func (p *Player) Radio() string { return p.radio }

// refill asks the radio for more once the queue is near its end.
func (p *Player) refill() {
	if p.feed == nil || p.feeding || p.at < len(p.order)-2 {
		return
	}
	p.feeding = true
	gen := p.radioGen
	p.feed(func(more []netease.Track) {
		if gen != p.radioGen {
			return
		}
		p.feeding = false
		p.appendTracks(more)
		switch {
		case !p.awaiting:
		case p.at+1 < len(p.order):
			p.awaiting = false
			p.load(p.at + 1)
		default:
			// The radio has nothing more: it stops at its end.
			p.awaiting, p.playing = false, false
			p.err = "电台暂时没有更多歌曲"
			p.sync()
		}
	})
}

// awaitFeed waits at the end of a radio's queue for what its feed gives.
func (p *Player) awaitFeed() {
	p.awaiting = true
	p.refill()
}

// appendTracks adds tracks to the end of the queue, but those in it.
func (p *Player) appendTracks(tracks []netease.Track) {
	in := make(map[int64]bool, len(p.queue))
	for _, t := range p.queue {
		in[t.ID] = true
	}
	for _, t := range tracks {
		if !in[t.ID] {
			in[t.ID] = true
			p.order = append(p.order, len(p.queue))
			p.queue = append(p.queue, t)
		}
	}
}

// shuffleOrder shuffles the order, with first first.
func (p *Player) shuffleOrder(first int) {
	rand.Shuffle(len(p.order), func(i, j int) { p.order[i], p.order[j] = p.order[j], p.order[i] })
	for i, v := range p.order {
		if v == first {
			p.order[0], p.order[i] = p.order[i], p.order[0]
		}
	}
}

func (p *Player) ToggleShuffle() {
	p.shuffle = !p.shuffle
	if len(p.order) == 0 {
		return
	}
	cur := p.order[max(p.at, 0)]
	if p.shuffle {
		p.shuffleOrder(cur)
		p.at = 0
	} else {
		for i := range p.order {
			p.order[i] = i
		}
		p.at = cur
	}
}

func (p *Player) CycleRepeat() { p.repeat = (p.repeat + 1) % 3 }

// Current returns the track playing or loading, or nil.
func (p *Player) Current() *netease.Track { return p.track }

// Queue returns the tracks queued, in the order they were given.
func (p *Player) Queue() []netease.Track { return p.queue }

// Playing reports what the listener wants: false while paused.
func (p *Player) Playing() bool { return p.playing }

// Loading reports whether the current track is still loading.
func (p *Player) Loading() bool { return p.loading || p.awaiting }

// Ready reports whether the current track has loaded, to play.
func (p *Player) Ready() bool { return p.out != nil }

// Err returns why the current track did not play, or "".
func (p *Player) Err() string { return p.err }

// Stream returns what the current track streams, once loaded, or nil.
func (p *Player) Stream() *netease.Stream { return p.info }

func (p *Player) Shuffle() bool      { return p.shuffle }
func (p *Player) Repeat() RepeatMode { return p.repeat }

// Lyrics returns the current track's lyrics, and whether they have loaded.
func (p *Player) Lyrics() ([]lyrics.Line, bool) { return p.lyrics, p.lyricsLoaded }

// Downloaded returns the share of the current track downloaded so far, or
// false before it has started to.
func (p *Player) Downloaded() (float64, bool) {
	if p.stream == nil {
		return 0, false
	}
	dl, _ := p.stream.source()
	return dl.Progress(), true
}

// Audio is the current track's sound decoded apart from what plays, as
// OpenAudio opens it: interleaved stereo at its rate, read as it
// downloads.
type Audio interface {
	SampleRate() int
	Channels() int
	Read(dst []float32) (int, error)
	// SetPosition goes to a frame, of SampleRate a second.
	SetPosition(frame int64) error
	Close() error
}

// OpenAudio opens the current track's sound again, for decoding apart
// from what plays, as for transcribing an episode. It reads the same
// download, waiting for what has not come in, and fails once the track
// changes. It works on any goroutine once opened; close it when done.
func (p *Player) OpenAudio() (Audio, error) {
	if p.stream == nil || p.track == nil {
		return nil, errors.New("player: nothing loaded")
	}
	dl, _ := p.stream.source()
	return openShared(dl, p.track.Duration)
}

// PlayOrder returns the queue's indices in play order, and where the
// current track is among them, -1 for none.
func (p *Player) PlayOrder() ([]int, int) { return p.order, p.at }

func (p *Player) Next() {
	if len(p.order) == 0 {
		return
	}
	at := p.at + 1
	if at >= len(p.order) {
		if p.feed != nil {
			p.stop()
			p.awaitFeed()
			return
		}
		at = 0
	}
	p.load(at)
}

// Prev plays the track before this one, however far this one has played:
// once a few seconds in, going back to its start only kept the listener
// pressing twice.
func (p *Player) Prev() {
	if len(p.order) == 0 {
		return
	}
	at := p.at - 1
	if at < 0 {
		at = len(p.order) - 1
	}
	p.load(at)
}

// Jump plays the queue's track i.
func (p *Player) Jump(i int) {
	for k, v := range p.order {
		if v == i {
			p.load(k)
			return
		}
	}
}

// RemoveAt removes the track at queue index i.
func (p *Player) RemoveAt(i int) {
	if i < 0 || i >= len(p.queue) {
		return
	}
	curIdx := -1
	if p.at >= 0 && p.at < len(p.order) {
		curIdx = p.order[p.at]
	}
	p.queue = append(p.queue[:i], p.queue[i+1:]...)
	if len(p.queue) == 0 {
		p.ClearQueue()
		return
	}
	var newOrder []int
	newAt := 0
	for k, v := range p.order {
		if v == i {
			continue
		}
		if v > i {
			v--
		}
		if k == p.at {
			newAt = len(newOrder)
		} else if k < p.at && curIdx != i {
			// Keep relative position before current
		}
		newOrder = append(newOrder, v)
	}
	if len(newOrder) == 0 {
		p.ClearQueue()
		return
	}
	if newAt >= len(newOrder) {
		newAt = 0
	}
	p.order = newOrder
	if curIdx == i {
		p.load(newAt)
		return
	}
	// Recompute p.at for curIdx (adjusted if > i)
	target := curIdx
	if curIdx > i {
		target--
	}
	for k, v := range p.order {
		if v == target {
			p.at = k
			break
		}
	}
	p.sync()
}

// ClearQueue clears all tracks from the queue and stops playback.
func (p *Player) ClearQueue() {
	p.endRadio()
	p.stop()
	p.queue = nil
	p.order = nil
	p.at = 0
	p.track = nil
	p.playing = false
	p.sync()
}

// Pause halts playback immediately without toggling.
func (p *Player) Pause() {
	if !p.playing {
		return
	}
	p.playing = false
	out := p.out
	if out != nil {
		p.fade.fade(0, fadeOut, func() {
			p.post(func() {
				if p.out == out && !p.playing {
					out.Pause()
					p.sync()
				}
			})
		})
	}
	p.sync()
}

// TogglePlay pauses, fading out, or plays, fading in.
func (p *Player) TogglePlay() {
	if p.out == nil {
		switch {
		case p.loading:
			// It plays once loaded, or not.
			p.playing = !p.playing
			p.sync()
		case len(p.order) > 0:
			p.loadSkipping(max(p.at, 0), 0, true, p.pending)
		}
		return
	}
	out := p.out
	if p.playing {
		p.playing = false
		p.fade.fade(0, fadeOut, func() {
			p.post(func() {
				if p.out == out && !p.playing {
					out.Pause()
					p.sync()
				}
			})
		})
		p.sync()
		return
	}
	p.playing = true
	if !p.seeking && !out.Playing() {
		if out.Position() >= out.Duration()-time.Second {
			out.Seek(0)
		}
		out.Play()
	}
	p.fade.fade(1, fadeIn, nil)
	p.sync()
}

// seekGap is how long a seek waits for what plays to fade out, which the
// audio player does over 5 ms, as it pauses: within the next buffer or
// two it sends the system.
const seekGap = 30 * time.Millisecond

// Seek moves to t. Playing, it pauses and plays again around the jump,
// which the audio player fades over a few milliseconds, rather than
// cutting from one sound to the other with a click.
func (p *Player) Seek(t time.Duration) {
	if p.out == nil {
		p.pending = t
		return
	}
	out := p.out
	// Paused, it jumps at once; but a seek on its way paused it only for
	// the jump, and this one takes its place, playing on from there.
	if !out.Playing() && !p.seeking {
		out.Seek(t)
		p.sync()
		return
	}
	p.seekGen++
	gen := p.seekGen
	p.seeking, p.seekTo = true, t
	out.Pause()
	time.AfterFunc(seekGap, func() {
		p.post(func() {
			if gen != p.seekGen || p.out != out {
				return
			}
			p.seeking = false
			out.Seek(t)
			if p.playing || !p.fade.silent() {
				out.Play()
			}
			p.sync()
		})
	})
	p.sync()
}

func (p *Player) SetVolume(v float64) {
	p.volume = v
	p.applyGain()
}

// applyGain sets the volume of what plays: the listener's, which the ear
// hears in powers, and the track's gain, if normalizing.
func (p *Player) applyGain() {
	g := p.volume * p.volume
	if p.Normalize != nil && p.Normalize() {
		g *= p.gain
	}
	p.fade.setGain(g)
}

// normPreamp lifts normalized tracks, which NetEase brings to the quiet
// loudness of ReplayGain, nearer to how loud music plays elsewhere.
const normPreamp = 4

// normGain is the gain that brings a track as loud as others, as NetEase
// measured it, but never so loud that its peaks would clip.
func normGain(st *netease.Stream) float64 {
	if st == nil || st.Gain == 0 && st.Peak == 0 {
		return 1
	}
	g := math.Pow(10, (st.Gain+normPreamp)/20)
	if st.Peak > 0 {
		g = min(g, 1/st.Peak)
	}
	return g
}

func (p *Player) Position() time.Duration {
	switch {
	case p.out == nil:
		return p.pending
	case p.seeking:
		return p.seekTo
	}
	pos := p.out.Position()
	p.CheckLookaheadPreload()
	return pos
}

func (p *Player) Duration() time.Duration {
	if p.track == nil {
		return 0
	}
	return p.track.Length()
}

// Levels returns the spectrum of what plays now.
func (p *Player) Levels() ([Bands]float32, bool) {
	if p.stream == nil || p.out == nil || !p.playing {
		return [Bands]float32{}, false
	}
	_, spec := p.stream.source()
	frame := int64(p.Position().Seconds() * float64(p.stream.SampleRate()))
	return spec.at(frame)
}

func (p *Player) stop() {
	if p.loadCancel != nil {
		p.loadCancel()
		p.loadCancel = nil
	}
	if p.prefetch != nil {
		p.prefetch.cancelWindow()
	}
	if p.stream != nil {
		if dl, _ := p.stream.source(); dl != nil && dl.cancel != nil {
			dl.cancel()
		}
	}
	if out := p.out; out != nil {
		// Paused first, it fades out over a few milliseconds, rather than
		// stopping with a click.
		out.Pause()
		time.AfterFunc(100*time.Millisecond, out.Close)
	}
	p.out, p.stream, p.info = nil, nil, nil
	p.seeking = false
	p.fade.attach(nil, 1)
}

// load plays the track at order[at], skipping those that cannot play.
func (p *Player) load(at int) {
	p.loadSkipping(at, 0, true, 0)
}

// loadSkipping loads the track at order[at], to play or not, from from,
// skipping those that cannot play: skipped of them so far.
func (p *Player) loadSkipping(at, skipped int, play bool, from time.Duration) {
	p.stop()
	p.gen++
	gen := p.gen
	loadCtx, loadCancel := context.WithCancel(context.Background())
	p.loadCancel = loadCancel
	p.at = at
	t := p.queue[p.order[at]]
	p.track = &t
	p.preloadMu.Lock()
	if t.ID != p.preloadedID {
		if p.preloadedDL != nil {
			p.preloadedDL.Close()
			p.preloadedDL = nil
		}
		p.preloadedID = 0
		p.preloadedInfo = nil
		p.preloadedLvl = ""
	}
	p.preloadMu.Unlock()
	p.loading, p.playing, p.err = true, play, ""
	p.awaiting = false
	p.lyrics, p.lyricsLoaded = nil, false
	p.pending = from
	p.announce(&t, nil)
	p.sync()
	p.refill()

	go func() {
		cover, err := netease.Fetch(netease.Sized(t.Album.PicURL, 600))
		if err == nil {
			p.post(func() {
				if gen == p.gen {
					p.announce(&t, cover)
				}
			})
		}
	}()

		go func() {
			if source.IsLocal(t.ID) {
				if lt, ok := source.GetLocal(t.ID); ok && lt.Lyrics != "" {
					lines := lyrics.Build(lt.Lyrics, "", "")
					p.post(func() {
						if gen == p.gen {
							p.lyrics = lines
							p.lyricsLoaded = true
						}
					})
					return
				}
			}
			// 优先向服务端 FlashVCP 统一网关拉取歌词
			var lines []lyrics.Line
			trackIDStr := ""
			if t.ID > 0 {
				trackIDStr = fmt.Sprint(t.ID)
			}
			if sLrc, sErr := vcp.FetchLyrics(trackIDStr); sErr == nil && sLrc != "" {
				lines = lyrics.Build(sLrc, "", "")
			} else {
				lrc, trans, yrc, err := netease.Lyrics(t.ID)
				if err == nil {
					lines = lyrics.Build(lrc, trans, yrc)
				}
			}
			p.post(func() {
				if gen == p.gen {
					p.lyrics = lines
					p.lyricsLoaded = true
				}
			})
		}()
	level := "exhigh"
	if p.Quality != nil {
		level = p.Quality()
	}
	p.schedulePrefetch(at, level)

	go func() {
		info, s, err := p.open(loadCtx, t, level)
		p.post(func() {
			if gen != p.gen || errors.Is(err, context.Canceled) {
				if s != nil {
					s.Close()
				}
				return
			}
			p.loading = false
			if err != nil {
				p.err = err.Error()
				switch {
				case err != netease.ErrUnavailable:
				case t.ProgramID != 0:
					p.err = "这期节目需要购买才能收听"
				default:
					p.err = "这首歌需要 VIP 才能播放"
				}
				// Skip what cannot play, limited to max 3 skips to prevent UI flashing
				if skipped+1 < len(p.order) && skipped < 3 {
					next := at + 1
					if next >= len(p.order) {
						next = 0
					}
					p.loadSkipping(next, skipped+1, p.playing, 0)
				} else {
					p.playing = false
					p.sync()
				}
				return
			}
			p.stream, p.info = s, info
			p.gain = normGain(info)
			p.out = audio.NewPlayer(s)
			// From its middle, as a session picked up again, it fades in.
			level := 1.0
			if p.pending > 0 {
				level = 0
			}
			p.fade.attach(p.out, level)
			p.applyGain()
			p.out.OnEnd(func() {
				p.post(func() {
					if gen == p.gen {
						p.ended()
					}
				})
			})
			if p.pending > 0 {
				p.out.Seek(p.pending)
				p.pending = 0
			}
			if p.playing {
				p.out.Play()
				p.fade.fade(1, fadeIn, nil)
			}
			p.sync()
		})
	}()
}

// open opens track t's audio at level: kept in the cache, or else
// streamed into it, and kept once it has all come in.
func (p *Player) open(ctx context.Context, t netease.Track, level string) (*netease.Stream, stream, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if source.IsLocal(t.ID) {
		lt, ok := source.GetLocal(t.ID)
		if !ok {
			return nil, nil, fmt.Errorf("local track not found: %d", t.ID)
		}
		f, err := os.Open(lt.Path)
		if err != nil {
			return nil, nil, err
		}
		fi, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, nil, err
		}
		dl := opened(f, fi.Size())
		s, err := openStream(dl, t.Duration)
		if err != nil {
			dl.Close()
			return nil, nil, err
		}
			streamLevel := "standard"
			if lt.Format == "flac" {
				if lt.BitDepth >= 24 || lt.SampleRate >= 88200 {
					streamLevel = "hires"
				} else {
					streamLevel = "lossless"
				}
			} else if lt.Bitrate >= 320 {
				streamLevel = "exhigh"
			} else if lt.Bitrate >= 192 {
				streamLevel = "higher"
			}
			info := &netease.Stream{
				URL:   lt.Path,
				Level: streamLevel,
				Size:  lt.Size,
			}
		return info, s, nil
	}

	if t.DirectStreamURL != "" {
		info := &netease.Stream{
			URL:    t.DirectStreamURL,
			Level:  "exhigh",
			Type:   "mp3",
			Source: "audiobook",
		}
		dl := p.Cache.download(t.ID, info)
		s, err := openStream(dl, t.Duration)
		if err != nil {
			dl.Close()
			return nil, nil, err
		}
		return info, s, nil
	}

	p.preloadMu.Lock()
	var preloadedDL *download
	var preloadedInfo *netease.Stream
	if p.preloadedID == t.ID && p.preloadedLvl == level && p.preloadedDL != nil && !p.preloadedDL.closed && p.preloadedDL.err == nil {
		preloadedDL = p.preloadedDL
		preloadedInfo = p.preloadedInfo
		p.preloadedDL = nil
	} else if p.preloadedDL != nil {
		p.preloadedDL.Close()
		p.preloadedDL = nil
	}
	p.preloadMu.Unlock()

	var dl *download
	var info *netease.Stream
	var fromPrefetch bool
	if preloadedDL != nil {
		dl = preloadedDL
		info = preloadedInfo
	} else {
		var ok bool
		dl, info, ok = p.Cache.lookup(t.ID, level)
		if !ok {
			if p.prefetch != nil {
				if cachedInfo, hit := p.prefetch.getIntent(t, level); hit {
					info = cachedInfo
					fromPrefetch = true
				}
			}
			if info == nil {
				// 核心对齐：优先向 FlashVCP 统一网关请求专线路由 play-intent！
				// 自动调度 4000万冷库倒排引擎、一号专线 (VIP 母带直通)、二号专线 (VIP 母带直通)、边缘高速缓存
				trackIDStr := ""
				if t.ID > 0 {
					trackIDStr = fmt.Sprint(t.ID)
				}
				intent, intentErr := vcp.ResolvePlayIntentContext(ctx, trackIDStr, t.Name, t.ArtistNames(), level)
				if ctx.Err() != nil {
					return nil, nil, ctx.Err()
				}
				if (intentErr != nil || intent == nil || intent.URL == "") && level != "standard" {
					// 自适应音质平滑降级：无损或高品质源解析失败时，自动重试标准音质标准流
					intent, _ = vcp.ResolvePlayIntentContext(ctx, trackIDStr, t.Name, t.ArtistNames(), "standard")
					if ctx.Err() != nil {
						return nil, nil, ctx.Err()
					}
				}

				if intent != nil && intent.URL != "" {
					format := intent.Format
					if format == "" {
						format = "mp3"
					}
					info = &netease.Stream{
						URL:     intent.URL,
						Level:   level,
						Type:    format,
						Source:  intent.Source,
						Headers: intent.Headers,
					}
					if p.prefetch != nil {
						p.prefetch.putIntent(t, level, info)
					}
				} else {
					var err error
					info, err = netease.SongURLForTrack(t, level)
					if err != nil && level != "standard" {
						info, err = netease.SongURLForTrack(t, "standard")
					}
					if err != nil {
						return nil, nil, err
					}
				}
			}

			var head []byte
			var totalSize int64
			var headComplete bool
			var hasHead bool
			if p.prefetch != nil {
				head, totalSize, headComplete, hasHead = p.prefetch.takeHead(t, level)
				if hasHead && totalSize > 0 && info.Size <= 0 {
					info.Size = totalSize
				}
			}
			if hasHead && len(head) > 0 {
				dl = p.Cache.downloadWithHead(t.ID, info, head, headComplete)
			} else {
				dl = p.Cache.download(t.ID, info)
			}
		}
	}
	s, err := openStream(dl, t.Duration)
	if err != nil {
		dl.Close()
		if fromPrefetch && p.prefetch != nil {
			// Prefetched URL might have expired; invalidate and re-resolve once cleanly.
			p.prefetch.invalidate(t, level)
			if ctx.Err() == nil {
				return p.open(ctx, t, level)
			}
		}
		// 若高品质流由于网络抖动或首包损坏解码失败，且当前不是标准流，自适应降级重试一次 standard
		if level != "standard" && ctx.Err() == nil {
			return p.open(ctx, t, "standard")
		}
		return nil, nil, err
	}
	return info, s, nil
}

// PeekNextTrack returns the track next in order to play, or nil if none.
func (p *Player) PeekNextTrack() *netease.Track {
	if len(p.order) == 0 || p.at < 0 {
		return nil
	}
	nextAt := p.at + 1
	if nextAt >= len(p.order) {
		if p.repeat == RepeatAll {
			nextAt = 0
		} else {
			return nil
		}
	}
	t := p.queue[p.order[nextAt]]
	return &t
}

// CheckLookaheadPreload checks if current playback is within 15 seconds of track end
// or past 80% progress, and preloads the next track into cache and memory ahead of time.
func (p *Player) CheckLookaheadPreload() {
	if !p.playing || p.out == nil || p.track == nil {
		return
	}
	dur := p.Duration()
	if dur <= 0 {
		return
	}
	pos := p.out.Position()
	// Trigger when remaining <= 15s OR progress >= 80%
	if dur-pos > 15*time.Second && (dur < 10*time.Second || pos < dur*8/10) {
		return
	}

	next := p.PeekNextTrack()
	if next == nil {
		return
	}

	level := "exhigh"
	if p.Quality != nil {
		level = p.Quality()
	}

	p.preloadMu.Lock()
	if p.preloadedID == next.ID && p.preloadedLvl == level {
		p.preloadMu.Unlock()
		return
	}
	p.preloadedID = next.ID
	p.preloadedLvl = level
	p.preloadMu.Unlock()

	go p.executePreload(*next, level)
}

// schedulePrefetch warms a sliding window around at:
// - at+1, at+2, and at-1: URL + 512KB head bytes for instant manual switching
// - at+3, at+4: lightweight URL resolution only
func (p *Player) schedulePrefetch(at int, level string) {
	if p.prefetch == nil || len(p.order) <= 1 || at < 0 {
		return
	}
	offsets := []struct {
		delta    int
		wantHead bool
	}{
		{1, true},
		{2, true},
		{-1, true},
		{3, false},
		{4, false},
	}
	seen := map[int]bool{p.order[at]: true}
	var tasks []prefetchTask
	for _, off := range offsets {
		idx := at + off.delta
		if idx < 0 || idx >= len(p.order) {
			if p.repeat == RepeatAll && len(p.order) > 1 {
				idx = (idx%len(p.order) + len(p.order)) % len(p.order)
			} else {
				continue
			}
		}
		qIdx := p.order[idx]
		if qIdx < 0 || qIdx >= len(p.queue) || seen[qIdx] {
			continue
		}
		seen[qIdx] = true
		tasks = append(tasks, prefetchTask{track: p.queue[qIdx], wantHead: off.wantHead})
	}
	p.prefetch.scheduleWindow(tasks, level, p.Cache)
}

func (p *Player) executePreload(t netease.Track, level string) {
	if p.Cache == nil || source.IsLocal(t.ID) || t.DirectStreamURL != "" {
		return
	}
	if dl, info, ok := p.Cache.lookup(t.ID, level); ok {
		dl.Close()
		p.preloadMu.Lock()
		if p.preloadedID == t.ID && p.preloadedLvl == level {
			p.preloadedInfo = info
		}
		p.preloadMu.Unlock()
		return
	}

	var info *netease.Stream
	if p.prefetch != nil {
		if cached, hit := p.prefetch.getIntent(t, level); hit {
			info = cached
		}
	}
	if info == nil {
		trackIDStr := ""
		if t.ID != 0 {
			trackIDStr = fmt.Sprint(t.ID)
		}
		intent, err := vcp.ResolvePlayIntent(trackIDStr, t.Name, t.ArtistNames(), level)
		if err != nil || intent == nil || intent.URL == "" {
			if t.Name != "" {
				q := t.Name
				if artists := t.ArtistNames(); artists != "" {
					q += " " + artists
				}
				if sRes, sErr := vcp.SearchMusic(q, 1, 1); sErr == nil && len(sRes) > 0 {
					intent, _ = vcp.ResolvePlayIntent(sRes[0].TrackID, sRes[0].Title, sRes[0].Artist, level)
				}
			}
		}

		if intent != nil && intent.URL != "" {
			format := intent.Format
			if format == "" {
				format = "mp3"
			}
			info = &netease.Stream{
				URL:     intent.URL,
				Level:   level,
				Type:    format,
				Source:  intent.Source,
				Headers: intent.Headers,
			}
			if p.prefetch != nil {
				p.prefetch.putIntent(t, level, info)
			}
		} else {
			var err error
			info, err = netease.SongURLForTrack(t, level)
			if err != nil {
				return
			}
		}
	}

	var dl *download
	if p.prefetch != nil {
		if head, totalSize, headComplete, hasHead := p.prefetch.takeHead(t, level); hasHead && len(head) > 0 {
			if totalSize > 0 && info.Size <= 0 {
				info.Size = totalSize
			}
			dl = p.Cache.downloadWithHead(t.ID, info, head, headComplete)
		}
	}
	if dl == nil {
		dl = p.Cache.download(t.ID, info)
	}
	if dl == nil {
		return
	}

	p.preloadMu.Lock()
	if p.preloadedID == t.ID && p.preloadedLvl == level {
		if p.preloadedDL != nil {
			p.preloadedDL.Close()
		}
		p.preloadedDL = dl
		p.preloadedInfo = info
	} else {
		dl.Close()
	}
	p.preloadMu.Unlock()
}

func (p *Player) clearPreload() {
	p.preloadMu.Lock()
	defer p.preloadMu.Unlock()
	if p.preloadedDL != nil {
		p.preloadedDL.Close()
		p.preloadedDL = nil
	}
	p.preloadedID = 0
	p.preloadedInfo = nil
	p.preloadedLvl = ""
}

// Session is where playback was left, to pick up again.
type Session struct {
	Queue    []netease.Track `json:"queue"`
	Order    []int           `json:"order"`
	At       int             `json:"at"`
	Shuffle  bool            `json:"shuffle"`
	Repeat   RepeatMode      `json:"repeat"`
	Position int64           `json:"position"` // milliseconds
	Radio    string          `json:"radio,omitempty"`
}

// Session returns where playback is, or false with nothing queued.
func (p *Player) Session() (Session, bool) {
	if p.track == nil || p.at < 0 {
		return Session{}, false
	}
	return Session{
		Queue:    p.queue,
		Order:    p.order,
		At:       p.at,
		Shuffle:  p.shuffle,
		Repeat:   p.repeat,
		Position: p.Position().Milliseconds(),
		Radio:    p.radio,
	}, true
}

// Restore picks up a session where it was left, paused, and loads its
// track to play at once when asked.
func (p *Player) Restore(s Session) {
	n := len(s.Queue)
	if n == 0 || len(s.Order) != n || s.At < 0 || s.At >= n {
		return
	}
	seen := make([]bool, n)
	for _, i := range s.Order {
		if i < 0 || i >= n || seen[i] {
			return
		}
		seen[i] = true
	}
	p.queue, p.order = s.Queue, s.Order
	p.shuffle, p.repeat = s.Shuffle, s.Repeat%3
	p.loadSkipping(s.At, 0, false, time.Duration(s.Position)*time.Millisecond)
}
