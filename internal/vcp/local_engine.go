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
	DeviceID   string `json:"device_id"`
	IID        string `json:"iid"`
	CDID       string `json:"cdid"`
	OpenUDID   string `json:"openudid"`
	SavedAt    string `json:"saved_at"`
	Registered bool   `json:"registered"`
}

// StreamResult holds multi-bitrate official CDN links and TTL metadata.
type StreamResult struct {
	SeriesID       string              `json:"series_id"`
	Episode        int                 `json:"episode"`
	DefaultQuality string              `json:"default_quality"`
	Streams        map[string]string   `json:"streams"`
	Codecs         map[string]string   `json:"codecs,omitempty"`
	BackupURLs     map[string][]string `json:"backup_urls,omitempty"`
	ContentKeyHex  string              `json:"content_key_hex"`
	ExpireAt       time.Time           `json:"expire_at"`
	Cached         bool                `json:"cached"`
	Source         string              `json:"source"`
}

// StreamTTLCache provides safe local memory and disk caching for media links (2 hours validity).
type StreamTTLCache struct {
	mu    sync.RWMutex
	items map[string]*StreamResult
}

var globalTTLCache = &StreamTTLCache{
	items: make(map[string]*StreamResult),
}

func cloneStringMap(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func cloneStringSliceMap(src map[string][]string) map[string][]string {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string][]string, len(src))
	for k, v := range src {
		if len(v) == 0 {
			continue
		}
		cp := make([]string, len(v))
		copy(cp, v)
		dst[k] = cp
	}
	return dst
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
	res.Streams = cloneStringMap(item.Streams)
	res.Codecs = cloneStringMap(item.Codecs)
	res.BackupURLs = cloneStringSliceMap(item.BackupURLs)
	res.Cached = true
	return &res, true
}

// Set saves stream links into the local TTL cache with a default 2-hour lifetime.
func (c *StreamTTLCache) Set(seriesID string, epNum int, streams map[string]string, contentKey string, ttl time.Duration) {
	c.SetWithCodecs(seriesID, epNum, streams, nil, contentKey, ttl)
}

// SetWithCodecs saves stream links and codec tags into the local TTL cache.
func (c *StreamTTLCache) SetWithCodecs(seriesID string, epNum int, streams map[string]string, codecs map[string]string, contentKey string, ttl time.Duration) {
	c.SetWithMetadata(seriesID, epNum, streams, codecs, nil, contentKey, ttl)
}

// SetWithMetadata saves stream links, codec tags, and backup CDN lists into the local TTL cache.
func (c *StreamTTLCache) SetWithMetadata(seriesID string, epNum int, streams map[string]string, codecs map[string]string, backupURLs map[string][]string, contentKey string, ttl time.Duration) {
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
		Streams:        cloneStringMap(streams),
		Codecs:         cloneStringMap(codecs),
		BackupURLs:     cloneStringSliceMap(backupURLs),
		ContentKeyHex:  contentKey,
		ExpireAt:       time.Now().Add(ttl),
		Source:         "LocalEngine",
	}
}

var (
	deviceIdentityMu     sync.RWMutex
	cachedDeviceIdentity *ClientDeviceIdentity
)

// deviceIdentityFilePath returns the persistent path for the registered device identity.
func deviceIdentityFilePath() string {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		cfgDir = "."
	}
	baseDir := filepath.Join(cfgDir, "FlashMusic")
	_ = os.MkdirAll(baseDir, 0755)
	return filepath.Join(baseDir, "device_identity.json")
}

// GetRegisteredDeviceIdentity returns an activated, persisted official device identity if available.
func GetRegisteredDeviceIdentity() *ClientDeviceIdentity {
	deviceIdentityMu.RLock()
	if cachedDeviceIdentity != nil && cachedDeviceIdentity.Registered && cachedDeviceIdentity.DeviceID != "" && cachedDeviceIdentity.IID != "" {
		cp := *cachedDeviceIdentity
		deviceIdentityMu.RUnlock()
		return &cp
	}
	deviceIdentityMu.RUnlock()

	idPath := deviceIdentityFilePath()
	if data, err := os.ReadFile(idPath); err == nil {
		var id ClientDeviceIdentity
		if err := json.Unmarshal(data, &id); err == nil && id.Registered && id.DeviceID != "" && id.IID != "" {
			deviceIdentityMu.Lock()
			cp := id
			cachedDeviceIdentity = &cp
			deviceIdentityMu.Unlock()
			return &id
		}
	}
	return nil
}

// SaveRegisteredDeviceIdentity persists a genuinely registered official device profile to disk.
func SaveRegisteredDeviceIdentity(id *ClientDeviceIdentity) error {
	if id == nil || id.DeviceID == "" || id.IID == "" {
		return fmt.Errorf("invalid identity")
	}
	if id.OpenUDID == "" {
		openudidBytes := make([]byte, 8)
		_, _ = rand.Read(openudidBytes)
		id.OpenUDID = hex.EncodeToString(openudidBytes)
	}
	id.Registered = true
	if id.SavedAt == "" {
		id.SavedAt = time.Now().UTC().Format(time.RFC3339)
	}
	b, err := json.MarshalIndent(id, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(deviceIdentityFilePath(), b, 0644); err != nil {
		return err
	}
	deviceIdentityMu.Lock()
	cp := *id
	cachedDeviceIdentity = &cp
	deviceIdentityMu.Unlock()
	return nil
}

// ClearRegisteredDeviceIdentity removes the persisted device profile when upstream rejects or blacklists it.
func ClearRegisteredDeviceIdentity() {
	deviceIdentityMu.Lock()
	cachedDeviceIdentity = nil
	deviceIdentityMu.Unlock()
	_ = os.Remove(deviceIdentityFilePath())
}

// GetOrCreateDeviceIdentity retrieves or initializes the local device profile.
func GetOrCreateDeviceIdentity() (*ClientDeviceIdentity, error) {
	if existing := GetRegisteredDeviceIdentity(); existing != nil {
		if existing.OpenUDID == "" {
			openudidBytes := make([]byte, 8)
			_, _ = rand.Read(openudidBytes)
			existing.OpenUDID = hex.EncodeToString(openudidBytes)
		}
		return existing, nil
	}

	// Generate a fallback Android device identity placeholder until activated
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

	return &ClientDeviceIdentity{
		DeviceID:   deviceID,
		IID:        iid,
		CDID:       cdid,
		OpenUDID:   openudid,
		SavedAt:    time.Now().UTC().Format(time.RFC3339),
		Registered: false,
	}, nil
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
	ContentKeyHex  string            `json:"content_key_hex"`
	TTLSeconds     int               `json:"ttl_seconds"`
}

// ResolveLocalDramaStream queries the in-memory TTL cache (and optional dev loopback 8901 if running).
// Notice: In Scheme-A, production clients NEVER depend on centralized station backend for video stream resolution.
func ResolveLocalDramaStream(dramaID int64, epNum int, vid string) (*StreamResult, error) {
	seriesIDStr := fmt.Sprintf("%d", dramaID)
	// 护城河 1: 内存 TTL 缓存快速命中 (0ms)
	if cached, ok := globalTTLCache.Get(seriesIDStr, epNum); ok && cached != nil {
		return cached, nil
	}

	metaHost := resolveMetadataHost()
	// 仅在开发者本机显式运行 127.0.0.1:8901 时提供开发调试通道；异地生产用户客户端 100% 走客户端规则引擎直连红果官方
	if metaHost != "http://127.0.0.1:8901" {
		return nil, fmt.Errorf("cache_miss_use_client_rule_engine")
	}

	if vid == "" {
		vid = GetEpisodeVID(seriesIDStr, epNum)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	reqURL := fmt.Sprintf("%s/api/v1/scheme-a/resolve?drama_id=%d&ep=%d&vid=%s", metaHost, dramaID, epNum, url.QueryEscape(vid))

	var lastErr error
	for attempt := 1; attempt <= 2; attempt++ {
		resp, err := client.Get(reqURL)
		if err != nil {
			lastErr = err
			time.Sleep(800 * time.Millisecond)
			continue
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("local scheme-a HTTP %d", resp.StatusCode)
			if attempt == 1 {
				time.Sleep(1000 * time.Millisecond)
				continue
			}
			return nil, lastErr
		}

		var res SchemeAResolveResponse
		if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
			return nil, err
		}
		if res.Code != 0 || (res.PlayURL == "" && len(res.Streams) == 0) {
			lastErr = fmt.Errorf("empty streams returned from local engine")
			if attempt == 1 {
				time.Sleep(1000 * time.Millisecond)
				continue
			}
			return nil, lastErr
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
		globalTTLCache.Set(seriesIDStr, epNum, streams, res.ContentKeyHex, ttl)

		result := &StreamResult{
			SeriesID:       seriesIDStr,
			Episode:        epNum,
			DefaultQuality: "1080p",
			Streams:        streams,
			ContentKeyHex:  res.ContentKeyHex,
			ExpireAt:       time.Now().Add(ttl),
			Source:         "SchemeALocal",
		}
		return result, nil
	}
	return nil, lastErr
}

