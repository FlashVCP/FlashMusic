package vcp

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// RuleEnginePublicKeyHex is the official Ed25519 public key (32 bytes) for verifying engine-rules.js.
const RuleEnginePublicKeyHex = "4d4f65caec4bb985e0559fe3b3f9f04187d178a9612083892583de12d7ebccd8"

// ClientDeviceIdentity stores the local, unique hardware and app registration profile.
type ClientDeviceIdentity struct {
	DeviceID string `json:"device_id"`
	IID      string `json:"iid"`
	CDID     string `json:"cdid"`
	OpenUDID string `json:"openudid"`
	SavedAt  string `json:"saved_at"`
}

// StreamResult holds multi-bitrate official CDN links and TTL metadata.
type StreamResult struct {
	SeriesID       string            `json:"series_id"`
	Episode        int               `json:"episode"`
	DefaultQuality string            `json:"default_quality"`
	Streams        map[string]string `json:"streams"`
	ExpireAt       time.Time         `json:"expire_at"`
	Cached         bool              `json:"cached"`
	Source         string            `json:"source"`
}

// StreamTTLCache provides safe local memory and disk caching for media links (2 hours validity).
type StreamTTLCache struct {
	mu    sync.RWMutex
	items map[string]*StreamResult
}

var globalTTLCache = &StreamTTLCache{
	items: make(map[string]*StreamResult),
}

// Get retrieves valid cached streams for a given drama and episode.
func (c *StreamTTLCache) Get(seriesID string, epNum int) (*StreamResult, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	key := fmt.Sprintf("%s:%d", seriesID, epNum)
	item, ok := c.items[key]
	if !ok {
		return nil, false
	}
	if time.Now().After(item.ExpireAt) {
		return nil, false
	}
	// Return a copy with Cached = true
	res := *item
	res.Cached = true
	return &res, true
}

// Set saves stream links into the local TTL cache with a default 2-hour lifetime.
func (c *StreamTTLCache) Set(seriesID string, epNum int, streams map[string]string, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if ttl == 0 {
		ttl = 2 * time.Hour
	}
	key := fmt.Sprintf("%s:%d", seriesID, epNum)
	c.items[key] = &StreamResult{
		SeriesID:       seriesID,
		Episode:        epNum,
		DefaultQuality: "1080p",
		Streams:        streams,
		ExpireAt:       time.Now().Add(ttl),
		Source:         "LocalEngine",
	}
}

// GetOrCreateDeviceIdentity retrieves or initializes the local device profile.
func GetOrCreateDeviceIdentity() (*ClientDeviceIdentity, error) {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		cfgDir = "."
	}
	baseDir := filepath.Join(cfgDir, "FlashMusic")
	_ = os.MkdirAll(baseDir, 0755)
	idPath := filepath.Join(baseDir, "device_identity.json")

	if data, err := os.ReadFile(idPath); err == nil {
		var id ClientDeviceIdentity
		if err := json.Unmarshal(data, &id); err == nil && id.DeviceID != "" {
			return &id, nil
		}
	}

	// Generate a unique, compliant Android device identity for this PC
	rand16, _ := rand.Int(rand.Reader, big.NewInt(9000000000000000))
	randIID, _ := rand.Int(rand.Reader, big.NewInt(9000000000000000))
	deviceID := fmt.Sprintf("%d", 3000000000000000+rand16.Int64())
	iid := fmt.Sprintf("%d", 3000000000000000+randIID.Int64())

	cdidBytes := make([]byte, 16)
	_, _ = rand.Read(cdidBytes)
	cdid := fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		cdidBytes[0:4], cdidBytes[4:6], cdidBytes[6:8], cdidBytes[8:10], cdidBytes[10:16])

	openudidBytes := make([]byte, 8)
	_, _ = rand.Read(openudidBytes)
	openudid := hex.EncodeToString(openudidBytes)

	newID := &ClientDeviceIdentity{
		DeviceID: deviceID,
		IID:      iid,
		CDID:     cdid,
		OpenUDID: openudid,
		SavedAt:  time.Now().UTC().Format(time.RFC3339),
	}

	if b, err := json.MarshalIndent(newID, "", "  "); err == nil {
		_ = os.WriteFile(idPath, b, 0644)
	}
	return newID, nil
}

// VerifyRuleSignature verifies whether data matches the given Ed25519 signature.
func VerifyRuleSignature(data []byte, sigHex string) bool {
	pubKeyBytes, err := hex.DecodeString(RuleEnginePublicKeyHex)
	if err != nil || len(pubKeyBytes) != ed25519.PublicKeySize {
		return false
	}
	sigBytes, err := hex.DecodeString(sigHex)
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(pubKeyBytes, data, sigBytes)
}

// PrefetchNextEpisodeSegment performs lookahead dual-buffer prefetching for the next episode.
func PrefetchNextEpisodeSegment(targetURL string) {
	if targetURL == "" {
		return
	}
	go func() {
		client := &http.Client{Timeout: 5 * time.Second}
		req, err := http.NewRequest("GET", targetURL, nil)
		if err != nil {
			return
		}
		// Request initial 1MB data block for instant playback preheating
		req.Header.Set("Range", "bytes=0-1048575")
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")

		resp, err := client.Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		_, _ = io.CopyN(io.Discard, resp.Body, 1024*1024)
		log.Printf("⚡ [Dual-Buffer] Prefetched initial 1MB segment for next episode (HTTP %d)", resp.StatusCode)
	}()
}

// SchemeAResolveResponse models the JSON returned by /api/v1/scheme-a/resolve.
type SchemeAResolveResponse struct {
	Code           int               `json:"code"`
	Cached         bool              `json:"cached"`
	SeriesID       string            `json:"series_id"`
	Episode        int               `json:"episode"`
	ItemID         string            `json:"item_id"`
	DefaultQuality string            `json:"default_quality"`
	Streams        map[string]string `json:"streams"`
	PlayURL        string            `json:"playUrl"`
	TTLSeconds     int               `json:"ttl_seconds"`
}

// ResolveLocalDramaStream queries the local Scheme-A engine for direct official CDN stream links.
func ResolveLocalDramaStream(dramaID int64, epNum int, vid string) (*StreamResult, error) {
	seriesIDStr := fmt.Sprintf("%d", dramaID)
	// 护城河 1: 内存 TTL 缓存快速命中 (0ms)
	if cached, ok := globalTTLCache.Get(seriesIDStr, epNum); ok && cached != nil {
		return cached, nil
	}

	client := &http.Client{Timeout: 5 * time.Second}
	reqURL := fmt.Sprintf("http://127.0.0.1:8901/api/v1/scheme-a/resolve?drama_id=%d&ep=%d&vid=%s", dramaID, epNum, url.QueryEscape(vid))
	resp, err := client.Get(reqURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("local scheme-a HTTP %d", resp.StatusCode)
	}

	var res SchemeAResolveResponse
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	if res.Code != 0 || (res.PlayURL == "" && len(res.Streams) == 0) {
		return nil, fmt.Errorf("empty streams returned from local engine")
	}

	streams := res.Streams
	if streams == nil {
		streams = make(map[string]string)
	}
	if streams["1080p"] == "" && res.PlayURL != "" {
		streams["1080p"] = res.PlayURL
	}

	ttl := time.Duration(res.TTLSeconds) * time.Second
	if ttl <= 0 {
		ttl = 2 * time.Hour
	}
	globalTTLCache.Set(seriesIDStr, epNum, streams, ttl)

	result := &StreamResult{
		SeriesID:       seriesIDStr,
		Episode:        epNum,
		DefaultQuality: "1080p",
		Streams:        streams,
		ExpireAt:       time.Now().Add(ttl),
		Source:         "SchemeALocal",
	}
	return result, nil
}

