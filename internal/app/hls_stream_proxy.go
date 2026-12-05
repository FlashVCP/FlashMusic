package app

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// hlsStreamProxy provides a local loopback HTTP proxy that pre-fetches HLS segments
// with 4 concurrent workers ahead of the playback cursor ("download ahead while playing").
type hlsStreamProxy struct {
	mu       sync.Mutex
	baseURL  string
	srv      *http.Server
	sessions map[string]*hlsProxySession
	byRawURL map[string]string
}

type hlsProxySession struct {
	id       string
	ctx      context.Context
	cancel   context.CancelFunc
	client   *http.Client
	segs     []hlsSegment
	playlist string

	mu     sync.Mutex
	cache  map[int][]byte
	inflight map[int]chan struct{}
	cursor int
	keys   map[string][]byte
}

func newHLSStreamProxy() (*hlsStreamProxy, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &hlsStreamProxy{
		baseURL:  "http://" + ln.Addr().String(),
		sessions: make(map[string]*hlsProxySession),
		byRawURL: make(map[string]string),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/hls/playlist.m3u8", p.handlePlaylist)
	mux.HandleFunc("/hls/seg", p.handleSegment)
	p.srv = &http.Server{Handler: mux}
	go func() {
		_ = p.srv.Serve(ln)
	}()
	return p, nil
}

func (p *hlsStreamProxy) Close() {
	if p.srv != nil {
		_ = p.srv.Close()
	}
	p.mu.Lock()
	for _, s := range p.sessions {
		s.cancel()
	}
	p.sessions = nil
	p.byRawURL = nil
	p.mu.Unlock()
}

// Prepare fetches the m3u8 playlist, pre-downloads the first 2 segments so playback starts smoothly,
// and returns the local loopback playlist URL while continuing 4-worker prefetching in the background.
func (p *hlsStreamProxy) Prepare(ctx context.Context, rawURL string) (string, error) {
	p.mu.Lock()
	if cached, ok := p.byRawURL[rawURL]; ok && cached != "" {
		p.mu.Unlock()
		return cached, nil
	}
	p.mu.Unlock()
	return p.prepareInternal(ctx, rawURL, 4)
}

// Prefetch warms up the playlist and first 2 segments of an adjacent episode in the background
// without spawning full 4-worker downloads, so switching episodes starts instantaneously.
func (p *hlsStreamProxy) Prefetch(ctx context.Context, rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil
	}
	p.mu.Lock()
	if _, ok := p.byRawURL[rawURL]; ok {
		p.mu.Unlock()
		return nil
	}
	p.mu.Unlock()
	if !strings.Contains(strings.ToLower(rawURL), ".m3u8") {
		client := newDownloadHTTPClient()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Range", "bytes=0-1048575")
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		_, _ = io.CopyN(io.Discard, resp.Body, 1024*1024)
		_ = resp.Body.Close()
		return nil
	}
	_, err := p.prepareInternal(ctx, rawURL, 0)
	return err
}

func (p *hlsStreamProxy) prepareInternal(ctx context.Context, rawURL string, bgWorkers int) (string, error) {
	client := newDownloadHTTPClient()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if !strings.Contains(strings.ToLower(rawURL), ".m3u8") && !strings.Contains(ct, "mpegurl") && !strings.Contains(ct, "m3u8") {
		return rawURL, nil
	}

	var buf strings.Builder
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		buf.WriteString(sc.Text())
		buf.WriteByte('\n')
	}
	text := buf.String()
	baseURL := rawURL

	// Resolve master playlist to first sub-playlist
	if strings.Contains(text, "#EXT-X-STREAM-INF") {
		var sub string
		sc2 := bufio.NewScanner(strings.NewReader(text))
		for sc2.Scan() {
			ln := strings.TrimSpace(sc2.Text())
			if ln != "" && !strings.HasPrefix(ln, "#") {
				sub = resolveRelativeURL(baseURL, ln)
				break
			}
		}
		if sub != "" {
			sreq, sErr := http.NewRequestWithContext(ctx, http.MethodGet, sub, nil)
			if sErr == nil {
				sreq.Header.Set("User-Agent", "Mozilla/5.0")
				if sresp, rErr := client.Do(sreq); rErr == nil {
					var sb strings.Builder
					ssc := bufio.NewScanner(sresp.Body)
					for ssc.Scan() {
						sb.WriteString(ssc.Text())
						sb.WriteByte('\n')
					}
					sresp.Body.Close()
					if sb.Len() > 0 {
						baseURL = sub
						text = sb.String()
					}
				}
			}
		}
	}

	text = cleanM3U8Ads(baseURL, text)

	var segs []hlsSegment
	var localM3U8 strings.Builder
	var curKeyURL string
	var curIV []byte
	seq := 0

	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	sid := hex.EncodeToString(rnd[:])

	sc3 := bufio.NewScanner(strings.NewReader(text))
	for sc3.Scan() {
		ln := strings.TrimSpace(sc3.Text())
		if ln == "" {
			continue
		}
		if strings.HasPrefix(ln, "#EXT-X-MEDIA-SEQUENCE:") {
			fmt.Sscanf(strings.TrimPrefix(ln, "#EXT-X-MEDIA-SEQUENCE:"), "%d", &seq)
			localM3U8.WriteString(ln)
			localM3U8.WriteByte('\n')
			continue
		}
		if strings.HasPrefix(ln, "#EXT-X-KEY:") {
			curKeyURL, curIV = parseHLSKeyLine(baseURL, ln)
			// Key decryption is done inside our proxy, so strip #EXT-X-KEY from rewritten playlist
			continue
		}
		if strings.HasPrefix(ln, "#") {
			localM3U8.WriteString(ln)
			localM3U8.WriteByte('\n')
			continue
		}
		idx := len(segs)
		segs = append(segs, hlsSegment{
			url:    resolveRelativeURL(baseURL, ln),
			keyURL: curKeyURL,
			iv:     curIV,
			seq:    seq,
		})
		seq++
		localM3U8.WriteString(fmt.Sprintf("%s/hls/seg?sid=%s&idx=%d\n", p.baseURL, sid, idx))
	}
	if len(segs) == 0 {
		return rawURL, nil
	}

	sctx, cancel := context.WithCancel(context.Background())
	sess := &hlsProxySession{
		id:       sid,
		ctx:      sctx,
		cancel:   cancel,
		client:   client,
		segs:     segs,
		playlist: localM3U8.String(),
		cache:    make(map[int][]byte),
		inflight: make(map[int]chan struct{}),
		keys:     make(map[string][]byte),
	}

	p.mu.Lock()
	if len(p.sessions) > 6 {
		for k, old := range p.sessions {
			old.cancel()
			delete(p.sessions, k)
			if len(p.sessions) <= 4 {
				break
			}
		}
	}
	p.sessions[sid] = sess
	p.mu.Unlock()

	// Warm up the first 2 segments before returning so playback starts with pre-buffered data
	warmCount := min(2, len(segs))
	var wg sync.WaitGroup
	for i := 0; i < warmCount; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, _ = sess.getSegment(ctx, idx)
		}(i)
	}
	wg.Wait()

	localURL := fmt.Sprintf("%s/hls/playlist.m3u8?sid=%s", p.baseURL, sid)
	p.mu.Lock()
	if p.byRawURL == nil {
		p.byRawURL = make(map[string]string)
	}
	p.byRawURL[rawURL] = localURL
	if len(p.byRawURL) > 24 {
		for k := range p.byRawURL {
			if k != rawURL {
				delete(p.byRawURL, k)
				break
			}
		}
	}
	p.mu.Unlock()

	// Start background prefetcher only when actively playing (bgWorkers > 0)
	if bgWorkers > 0 {
		sess.startPrefetchWorkers(bgWorkers)
	}
	return localURL, nil
}

func (s *hlsProxySession) startPrefetchWorkers(workers int) {
	for w := 0; w < workers; w++ {
		go func() {
			for {
				if s.ctx.Err() != nil {
					return
				}
				nextIdx := s.pickNextToPrefetch()
				if nextIdx < 0 {
					select {
					case <-s.ctx.Done():
						return
					case <-time.After(180 * time.Millisecond):
						continue
					}
				}
				_, _ = s.getSegment(s.ctx, nextIdx)
			}
		}()
	}
}

func (s *hlsProxySession) pickNextToPrefetch() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Keep up to 40 segments ahead of cursor cached
	limit := min(len(s.segs), s.cursor+40)
	for i := s.cursor; i < limit; i++ {
		if _, ok := s.cache[i]; ok {
			continue
		}
		if _, busy := s.inflight[i]; busy {
			continue
		}
		return i
	}
	return -1
}

func (s *hlsProxySession) getSegment(ctx context.Context, idx int) ([]byte, error) {
	if idx < 0 || idx >= len(s.segs) {
		return nil, fmt.Errorf("segment out of range")
	}
	for {
		s.mu.Lock()
		if b, ok := s.cache[idx]; ok {
			s.mu.Unlock()
			return b, nil
		}
		if ch, busy := s.inflight[idx]; busy {
			s.mu.Unlock()
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		ch := make(chan struct{})
		s.inflight[idx] = ch
		s.mu.Unlock()

		seg := s.segs[idx]
		data, err := fetchSegmentWithRetry(ctx, s.client, seg.url, 2)
		if err == nil && seg.keyURL != "" {
			if k, kErr := s.fetchKey(ctx, seg.keyURL); kErr == nil {
				data = decryptAES128CBC(data, k, seg.iv, seg.seq)
			} else {
				err = kErr
			}
		}

		s.mu.Lock()
		if err == nil && len(data) > 0 {
			s.cache[idx] = data
			// Evict far behind segments to keep memory bounded (~120 segments window)
			for k := range s.cache {
				if k < s.cursor-12 {
					delete(s.cache, k)
				}
			}
		}
		delete(s.inflight, idx)
		close(ch)
		s.mu.Unlock()

		if err != nil {
			return nil, err
		}
		return data, nil
	}
}

func (s *hlsProxySession) fetchKey(ctx context.Context, kURL string) ([]byte, error) {
	s.mu.Lock()
	if k, ok := s.keys[kURL]; ok {
		s.mu.Unlock()
		return k, nil
	}
	s.mu.Unlock()
	b, err := fetchSegmentWithRetry(ctx, s.client, kURL, 2)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.keys[kURL] = b
	s.mu.Unlock()
	return b, nil
}

func (p *hlsStreamProxy) handlePlaylist(w http.ResponseWriter, r *http.Request) {
	sid := r.URL.Query().Get("sid")
	p.mu.Lock()
	s := p.sessions[sid]
	p.mu.Unlock()
	if s == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(s.playlist))
}

func (p *hlsStreamProxy) handleSegment(w http.ResponseWriter, r *http.Request) {
	sid := r.URL.Query().Get("sid")
	var idx int
	if _, err := fmt.Sscanf(r.URL.Query().Get("idx"), "%d", &idx); err != nil {
		http.NotFound(w, r)
		return
	}
	p.mu.Lock()
	s := p.sessions[sid]
	p.mu.Unlock()
	if s == nil {
		http.NotFound(w, r)
		return
	}
	s.mu.Lock()
	s.cursor = idx
	s.mu.Unlock()

	data, err := s.getSegment(r.Context(), idx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	_, _ = w.Write(data)
}

// cleanM3U8Ads strips short isolated #EXT-X-DISCONTINUITY ad blocks whose host/path or keywords
// differ from the main movie stream (equivalent to server-side vod_purifier cleanM3u8Content).
func cleanM3U8Ads(baseURL, text string) string {
	if !strings.Contains(text, "#EXT-X-DISCONTINUITY") {
		return text
	}
	type chunk struct {
		lines    []string
		segCount int
		duration float64
		dirKey   string
		hasAdKW  bool
	}
	var chunks []chunk
	cur := chunk{}
	flush := func() {
		if len(cur.lines) > 0 {
			chunks = append(chunks, cur)
			cur = chunk{}
		}
	}
	var nextDur float64
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		ln := strings.TrimSpace(sc.Text())
		if ln == "" {
			continue
		}
		if ln == "#EXT-X-DISCONTINUITY" {
			flush()
			continue
		}
		if strings.HasPrefix(ln, "#EXTINF:") {
			fmt.Sscanf(strings.TrimPrefix(ln, "#EXTINF:"), "%f", &nextDur)
			cur.lines = append(cur.lines, ln)
			continue
		}
		if strings.HasPrefix(ln, "#") {
			cur.lines = append(cur.lines, ln)
			continue
		}
		abs := resolveRelativeURL(baseURL, ln)
		cur.lines = append(cur.lines, ln)
		cur.segCount++
		cur.duration += nextDur
		nextDur = 0
		if cur.dirKey == "" {
			if idx := strings.LastIndex(abs, "/"); idx > 0 {
				cur.dirKey = abs[:idx]
			}
		}
		low := strings.ToLower(abs)
		if strings.Contains(low, "/ad/") || strings.Contains(low, "guanggao") ||
			strings.Contains(low, "casino") || strings.Contains(low, "promo") {
			cur.hasAdKW = true
		}
	}
	flush()

	if len(chunks) <= 1 {
		return text
	}

	// Find dominant directory prefix (the real movie)
	dirCount := map[string]int{}
	totalSegs := 0
	for _, ch := range chunks {
		totalSegs += ch.segCount
		if ch.dirKey != "" {
			dirCount[ch.dirKey] += ch.segCount
		}
	}
	mainDir := ""
	maxCnt := 0
	for d, c := range dirCount {
		if c > maxCnt {
			maxCnt = c
			mainDir = d
		}
	}

	var out strings.Builder
	for i, ch := range chunks {
		isAd := false
		if ch.segCount > 0 && ch.segCount <= 15 && ch.duration <= 45.0 {
			if ch.hasAdKW || (ch.segCount*4 < totalSegs && mainDir != "" && ch.dirKey != "" && ch.dirKey != mainDir) {
				isAd = true
			}
		}
		if isAd {
			continue
		}
		if i > 0 && ch.segCount > 0 {
			// Keep playlist clean without extra discontinuity markers around stripped ads
		}
		for _, l := range ch.lines {
			out.WriteString(l)
			out.WriteByte('\n')
		}
	}
	return out.String()
}
