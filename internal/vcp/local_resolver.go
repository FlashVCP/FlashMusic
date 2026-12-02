package vcp

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrDramaUnavailable indicates the episode currently has no playable upstream source.
var ErrDramaUnavailable = errors.New("drama episode unavailable")

const (
	officialAppVersionCode = "74532"
	officialAppVersionName = "7.4.5.32"
	officialPlaybackUA     = "com.phoenix.read/73932 (Linux; U; Android 16; zh_CN; 25053RT47C; Build/BP2A.250605.031.A3; Cronet/TTNetVersion:04657795 2026-01-23 QuicVersion:c67e9834 2025-09-08)"

	preloadModelURL      = "https://reading.snssdk.com/novel/player/multi_video_model/preload/v1"
	tabModelURL          = "https://reading.snssdk.com/reading/bookapi/video_tab/multi_video_model/v1/"
	tabModelURLA         = "https://api5-normal-sinfonlinea.fqnovel.com/reading/bookapi/video_tab/multi_video_model/v1/"
	tabModelURLB         = "https://api5-normal-sinfonlineb.fqnovel.com/reading/bookapi/video_tab/multi_video_model/v1/"
	playbackModelURLA    = "https://api5-normal-sinfonlinea.fqnovel.com/novel/player/multi_video_model/player/v1"
	playbackModelURLB    = "https://api5-normal-sinfonlineb.fqnovel.com/novel/player/multi_video_model/player/v1"
	sdkShortplayModelURL = "https://api3-normal-sinfonlinea.fqnovel.com/novel/player/video_model/v1/"
)

var defRegex = regexp.MustCompile(`(?i)(\d{3,4})p`)

// candidateStream holds an extracted stream candidate with resolution and decryption info.
type candidateStream struct {
	mainURL    string
	backupURLs []string
	codec      string
	height     int
	quality    string
	keyHex     string
	kid        string
}

func decodeBase64URLMaybe(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return s
	}
	dec, err := base64.StdEncoding.DecodeString(s)
	if err == nil {
		decStr := strings.TrimSpace(string(dec))
		if strings.HasPrefix(decStr, "http://") || strings.HasPrefix(decStr, "https://") {
			return decStr
		}
	}
	return s
}

func parseVideoModelToStreamResult(modelMap map[string]interface{}, seriesID string, epNum int) *StreamResult {
	if modelMap == nil {
		return nil
	}
	rawVideoList, ok := modelMap["video_list"]
	if !ok || rawVideoList == nil {
		return nil
	}

	var listVariants []map[string]interface{}
	switch vl := rawVideoList.(type) {
	case []interface{}:
		for _, item := range vl {
			if m, ok := item.(map[string]interface{}); ok {
				listVariants = append(listVariants, m)
			}
		}
	case map[string]interface{}:
		for _, item := range vl {
			if m, ok := item.(map[string]interface{}); ok {
				listVariants = append(listVariants, m)
			}
		}
	}

	if len(listVariants) == 0 {
		return nil
	}

	var candidates []candidateStream
	for _, v := range listVariants {
		mainURL := decodeBase64URLMaybe(fmt.Sprint(v["main_url"]))
		if !strings.HasPrefix(mainURL, "http://") && !strings.HasPrefix(mainURL, "https://") {
			continue
		}
		var backupURLs []string
		for _, bKey := range []string{"backup_url_1", "backup_url_2", "backup_url_3"} {
			if rawB, exists := v[bKey]; exists {
				bu := decodeBase64URLMaybe(fmt.Sprint(rawB))
				if strings.HasPrefix(bu, "http://") || strings.HasPrefix(bu, "https://") {
					backupURLs = append(backupURLs, bu)
				}
			}
		}

		spadeA := ""
		rawKid := ""
		if encInfo, ok := v["encrypt_info"].(map[string]interface{}); ok && encInfo != nil {
			if sa, ok := encInfo["spade_a"]; ok {
				spadeA = fmt.Sprint(sa)
			}
			if k, ok := encInfo["kid"]; ok {
				rawKid = fmt.Sprint(k)
			}
		}
		if spadeA == "" {
			if sa, ok := v["spade_a"]; ok {
				spadeA = fmt.Sprint(sa)
			}
		}
		if rawKid == "" {
			if k, ok := v["kid"]; ok {
				rawKid = fmt.Sprint(k)
			}
		}

		var keyHex string
		if spadeA != "" {
			keyHex = DeriveContentKey(spadeA)
		}

		var width, height int
		defStr := ""
		rawCodec := ""
		if vMeta, ok := v["video_meta"].(map[string]interface{}); ok && vMeta != nil {
			if h, ok := vMeta["vheight"].(float64); ok {
				height = int(h)
			}
			if w, ok := vMeta["vwidth"].(float64); ok {
				width = int(w)
			}
			if d, ok := vMeta["definition"]; ok {
				defStr = fmt.Sprint(d)
			}
			if ct, ok := vMeta["codec_type"]; ok && ct != nil {
				rawCodec = strings.ToLower(fmt.Sprint(ct))
			}
		}
		if rawCodec == "" {
			if ct, ok := v["codec_type"]; ok && ct != nil {
				rawCodec = strings.ToLower(fmt.Sprint(ct))
			}
		}
		normalizedCodec := "h264"
		if strings.Contains(rawCodec, "265") || strings.Contains(rawCodec, "hevc") || strings.Contains(rawCodec, "bytevc1") {
			normalizedCodec = "hevc"
		} else if strings.Contains(rawCodec, "266") || strings.Contains(rawCodec, "bytevc2") || strings.Contains(rawCodec, "vvc") {
			normalizedCodec = "bytevc2"
		}
		if height <= 0 {
			if h, ok := v["vheight"].(float64); ok {
				height = int(h)
			}
		}
		if width <= 0 {
			if w, ok := v["vwidth"].(float64); ok {
				width = int(w)
			}
		}
		if defStr == "" {
			if d, ok := v["definition"]; ok {
				defStr = fmt.Sprint(d)
			}
		}
		if height <= 0 && defStr != "" {
			if m := defRegex.FindStringSubmatch(defStr); len(m) > 1 {
				height, _ = strconv.Atoi(m[1])
			}
		}

		maxDim := height
		if width > maxDim {
			maxDim = width
		}
		minDim := height
		if width > 0 && (minDim <= 0 || width < minDim) {
			minDim = width
		}

		quality := "540P"
		lowerDef := strings.ToLower(defStr)
		if maxDim >= 1800 || minDim >= 1000 || strings.Contains(lowerDef, "1080") {
			quality = "1080P"
		} else if maxDim >= 1200 || minDim >= 700 || strings.Contains(lowerDef, "720") {
			quality = "720P"
		} else if maxDim >= 900 || minDim >= 500 || strings.Contains(lowerDef, "540") {
			quality = "540P"
		} else if maxDim >= 800 || minDim >= 450 || strings.Contains(lowerDef, "480") {
			quality = "480P"
		} else if strings.Contains(lowerDef, "360") {
			quality = "360P"
		}

		candidates = append(candidates, candidateStream{
			mainURL:    mainURL,
			backupURLs: backupURLs,
			codec:      normalizedCodec,
			height:     height,
			quality:    quality,
			keyHex:     keyHex,
			kid:        rawKid,
		})
	}

	if len(candidates) == 0 {
		return nil
	}

	// Filter out bytevc2 if other codecs are available
	var compatible []candidateStream
	for _, c := range candidates {
		if c.codec != "bytevc2" {
			compatible = append(compatible, c)
		}
	}
	if len(compatible) > 0 {
		candidates = compatible
	}

	streams := make(map[string]string)
	codecs := make(map[string]string)
	backupURLs := make(map[string][]string)
	contentKeyHex := ""

	for _, c := range candidates {
		if _, exists := streams[c.quality]; !exists {
			streams[c.quality] = c.mainURL
			codecs[c.quality] = c.codec
			if len(c.backupURLs) > 0 {
				backupURLs[c.quality] = c.backupURLs
			}
			if contentKeyHex == "" && c.keyHex != "" {
				contentKeyHex = c.keyHex
			}
		}
	}

	// 100% 对齐移动端兜底策略：若未显式标记 1080P，使用最高画质作为 1080P 兜底
	primaryQuality := "1080P"
	primaryURL := streams["1080P"]
	if primaryURL == "" {
		primaryURL = streams["720P"]
		primaryQuality = "720P"
	}
	if primaryURL == "" {
		primaryURL = streams["540P"]
		primaryQuality = "540P"
	}
	if primaryURL == "" {
		for k, u := range streams {
			primaryURL = u
			primaryQuality = k
			break
		}
	}
	if _, ok := streams["1080P"]; !ok && primaryURL != "" {
		streams["1080P"] = primaryURL
		if codecs["1080P"] == "" {
			codecs["1080P"] = codecs[primaryQuality]
		}
	}

	defaultQuality := "1080P"
	if _, ok := streams["1080P"]; !ok {
		if _, ok := streams["720P"]; ok {
			defaultQuality = "720P"
		} else {
			defaultQuality = "540P"
		}
	}

	return &StreamResult{
		SeriesID:       seriesID,
		Episode:        epNum,
		DefaultQuality: defaultQuality,
		Streams:        streams,
		Codecs:         codecs,
		BackupURLs:     backupURLs,
		ContentKeyHex:  contentKeyHex,
		ExpireAt:       time.Now().Add(2 * time.Hour),
		Cached:         false,
		Source:         "LocalMultiPipeline",
	}
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func getFlashMusicCompanionDataDir() string {
	if appData := os.Getenv("APPDATA"); appData != "" {
		return filepath.Join(appData, "FlashMusic", "companion-v5")
	}
	return filepath.Join(os.TempDir(), "flashmusic-companion-v5")
}

func findFlashMusicCompanion() (pythonPath string, scriptPath string, dataDir string) {
	// 1. Look in application installation directory next to executable
	if exePath, err := os.Executable(); err == nil {
		appDir := filepath.Dir(exePath)
		for _, sub := range []string{"companion", filepath.Join("resources", "windows-amd64", "companion")} {
			targetDir := filepath.Join(appDir, sub)
			pyw := filepath.Join(targetDir, "pythonw.exe")
			py := filepath.Join(targetDir, "python.exe")
			script := filepath.Join(targetDir, "flashmusic_stream_core.py")
			if (fileExists(pyw) || fileExists(py)) && fileExists(script) {
				p := pyw
				if !fileExists(p) {
					p = py
				}
				return p, script, getFlashMusicCompanionDataDir()
			}
		}
	}

	// 2. Look in current working directory (for go test / local dev)
	if cwd, err := os.Getwd(); err == nil {
		candidates := []string{
			filepath.Join(cwd, "resources", "windows-amd64", "companion"),
			filepath.Join(cwd, "..", "..", "resources", "windows-amd64", "companion"),
		}
		for _, targetDir := range candidates {
			pyw := filepath.Join(targetDir, "pythonw.exe")
			py := filepath.Join(targetDir, "python.exe")
			script := filepath.Join(targetDir, "flashmusic_stream_core.py")
			if (fileExists(pyw) || fileExists(py)) && fileExists(script) {
				p := pyw
				if !fileExists(p) {
					p = py
				}
				return p, script, getFlashMusicCompanionDataDir()
			}
		}
	}

	return "", "", ""
}

func findLocalHongguoPython() string {
	if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
		p := filepath.Join(localAppData, "红果免费短剧", "backend", "python", "python.exe")
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	if userProfile := os.Getenv("USERPROFILE"); userProfile != "" {
		p := filepath.Join(userProfile, "AppData", "Local", "红果免费短剧", "backend", "python", "python.exe")
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	fallback := `C:\Users\Administrator\AppData\Local\红果免费短剧\backend\python\python.exe`
	if info, err := os.Stat(fallback); err == nil && !info.IsDir() {
		return fallback
	}
	return ""
}

func findLocalHongguoDataDir() string {
	if appData := os.Getenv("APPDATA"); appData != "" {
		p := filepath.Join(appData, "cn.guoban.desktop-companion")
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			return p
		}
	}
	fallback := `C:\Users\Administrator\AppData\Roaming\cn.guoban.desktop-companion`
	if info, err := os.Stat(fallback); err == nil && info.IsDir() {
		return fallback
	}
	return ""
}

// Tier 0: 本地伴侣引擎 (Local Companion SDK V5) - 100% 端侧原生闭环，不依赖外部算力节点
func resolveTier0LocalCompanion(ctx context.Context, vid string, seriesID string, epNum int) (*StreamResult, error) {
	if vid == "" {
		return nil, fmt.Errorf("empty video id")
	}

	tCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	var cmd *exec.Cmd

	// 优先使用 FlashMusic 自带的独立内嵌伴侣 (随软件分发，用户无需安装任何 Python 或红果短剧)
	if py, script, dataDir := findFlashMusicCompanion(); py != "" && script != "" {
		cmd = exec.CommandContext(tCtx, py, script, "-vid", vid, "-dir", dataDir)
		cmd.Dir = filepath.Dir(py)
	} else {
		// 降级使用本机可能安装的红果官方伴侣环境
		pythonExe := findLocalHongguoPython()
		dataDir := findLocalHongguoDataDir()
		if pythonExe == "" || dataDir == "" {
			return nil, fmt.Errorf("local companion environment not available")
		}

		const inlineScript = `import sys, json, os
py_root = os.path.dirname(sys.executable)
backend_dir = os.path.dirname(py_root)
sys.path.insert(0, backend_dir)
sys.path.insert(0, os.path.join(backend_dir, 'phone-account-protocol'))
from desktop_sdk_player_v5 import Reader
d = sys.argv[1]
v = sys.argv[2]
r = Reader(d)
m = r.read_model(v)
print(json.dumps({'code': 0, 'video_list': m.get('video_list', [])}))`

		cmd = exec.CommandContext(tCtx, pythonExe, "-c", inlineScript, dataDir, vid)
	}

	hideConsoleWindow(cmd)

	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("tier0 companion execution failed: %w", err)
	}

	var resp struct {
		Code      int `json:"code"`
		VideoList []struct {
			MainURL   string `json:"main_url"`
			BackupURL string `json:"backup_url"`
			VideoMeta struct {
				Definition string `json:"definition"`
				CodecType  string `json:"codec_type"`
			} `json:"video_meta"`
			EncryptInfo struct {
				Encrypt bool   `json:"encrypt"`
				SpadeA  string `json:"spade_a"`
			} `json:"encrypt_info"`
		} `json:"video_list"`
	}

	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, fmt.Errorf("tier0 invalid json output: %w", err)
	}
	if resp.Code != 0 || len(resp.VideoList) == 0 {
		return nil, fmt.Errorf("tier0 returned 0 video items")
	}

	streams := make(map[string]string)
	backupURLs := make(map[string][]string)
	codecs := make(map[string]string)
	var contentKeyHex string

	for _, item := range resp.VideoList {
		defn := strings.ToLower(strings.TrimSpace(item.VideoMeta.Definition))
		if defn == "" {
			continue
		}
		if item.MainURL != "" {
			streams[defn] = item.MainURL
		}
		if item.BackupURL != "" {
			backupURLs[defn] = []string{item.BackupURL}
		}
		if item.VideoMeta.CodecType != "" {
			codecs[defn] = item.VideoMeta.CodecType
		}
		if contentKeyHex == "" && item.EncryptInfo.SpadeA != "" {
			contentKeyHex = DeriveContentKey(item.EncryptInfo.SpadeA)
		}
	}

	if len(streams) == 0 {
		return nil, fmt.Errorf("tier0 no valid stream URLs")
	}

	defaultQuality := "1080p"
	if _, ok := streams["1080p"]; !ok {
		if _, ok := streams["720p"]; ok {
			defaultQuality = "720p"
		} else if _, ok := streams["540p"]; ok {
			defaultQuality = "540p"
		} else {
			for q := range streams {
				defaultQuality = q
				break
			}
		}
	}

	return &StreamResult{
		SeriesID:       seriesID,
		Episode:        epNum,
		DefaultQuality: defaultQuality,
		Streams:        streams,
		Codecs:         codecs,
		BackupURLs:     backupURLs,
		ContentKeyHex:  contentKeyHex,
		ExpireAt:       time.Now().Add(2 * time.Hour),
		Cached:         false,
		Source:         "Tier0-LocalCompanion",
		ResolvedTier:   "L2_NATIVE_SO",
	}, nil
}

func buildV5DeviceParams(device *ClientDeviceIdentity) []v5KV {
	return buildV5DeviceParamsWithVersion(device, officialAppVersionCode, officialAppVersionName)
}

func buildV5DeviceParamsWithVersion(device *ClientDeviceIdentity, versionCode, versionName string) []v5KV {
	cdid := device.CDID
	if cdid == "" {
		cdid = randomUUIDv4()
	}
	return []v5KV{
		{K: "aid", V: "8662"},
		{K: "app_name", V: "novelread"},
		{K: "version_code", V: versionCode},
		{K: "version_name", V: versionName},
		{K: "update_version_code", V: versionCode},
		{K: "manifest_version_code", V: versionCode},
		{K: "os", V: "android"},
		{K: "ssmix", V: "a"},
		{K: "channel", V: "update_64"},
		{K: "device_platform", V: "android"},
		{K: "device_type", V: "25053RT47C"},
		{K: "device_brand", V: "Redmi"},
		{K: "os_version", V: "16"},
		{K: "os_api", V: "36"},
		{K: "ac", V: "wifi"},
		{K: "language", V: "zh"},
		{K: "host_abi", V: "arm64-v8a"},
		{K: "iid", V: device.IID},
		{K: "cdid", V: cdid},
		{K: "device_id", V: device.DeviceID},
	}
}

func gzipCompressJSON(payload interface{}) ([]byte, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(raw); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Tier 1A: 官方 7.4.5 preload/v1 路由 (POST + GZIP + 纯 Go V5 签名)
func resolveTier1PreloadV5(ctx context.Context, client *http.Client, device *ClientDeviceIdentity, vid string, seriesID string, epNum int) (*StreamResult, error) {
	payload := map[string]interface{}{
		"biz_param": map[string]interface{}{
			"detail_page_version":       0,
			"device_level":              4,
			"disable_digg_stat":         false,
			"disable_video_relate_book": false,
			"need_all_video_definition": true,
			"need_mp4_align":            false,
			"use_os_player":             false,
			"use_server_dns":            false,
			"video_platform":            1024,
		},
		"mixed_video_id_map": map[string]interface{}{
			"1004": []string{vid},
		},
		"dr_scene": "preload",
	}
	gzBytes, err := gzipCompressJSON(payload)
	if err != nil {
		return nil, err
	}
	signed, err := SignV5Playback(preloadModelURL, buildV5DeviceParams(device), gzBytes, time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", signed.URL, bytes.NewReader(gzBytes))
	if err != nil {
		return nil, err
	}
	md5Sum := md5.Sum(gzBytes)
	req.Header.Set("User-Agent", "okhttp/4.12.0")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("x-ss-stub", strings.ToUpper(hex.EncodeToString(md5Sum[:])))
	for k, v := range signed.Headers {
		if strings.EqualFold(k, "x-medusa") {
			continue
		}
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("preload_v5 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil || len(body) == 0 {
		return nil, fmt.Errorf("preload_v5 empty body")
	}
	var root map[string]interface{}
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, err
	}
	dataMap, _ := root["data"].(map[string]interface{})
	if dataMap == nil {
		return nil, fmt.Errorf("preload_v5 missing data")
	}
	bucket := dataMap
	if b1004, ok := dataMap["1004"].(map[string]interface{}); ok && b1004 != nil {
		bucket = b1004
	}
	entry, _ := bucket[vid].(map[string]interface{})
	if entry == nil {
		return nil, fmt.Errorf("preload_v5 missing entry for vid %s", vid)
	}
	var modelMap map[string]interface{}
	switch vm := entry["video_model"].(type) {
	case string:
		if strings.TrimSpace(vm) != "" {
			decoded := vm
			if dec, err := base64.StdEncoding.DecodeString(vm); err == nil && len(dec) > 0 {
				decoded = string(dec)
			}
			_ = json.Unmarshal([]byte(decoded), &modelMap)
		}
	case map[string]interface{}:
		modelMap = vm
	}
	if modelMap == nil && entry["video_list"] != nil {
		modelMap = entry
	}
	sr := parseVideoModelToStreamResult(modelMap, seriesID, epNum)
	if sr == nil || len(sr.Streams) == 0 {
		return nil, fmt.Errorf("preload_v5 no playable streams")
	}
	sr.Source = "Tier1-PreloadV5"
	sr.ResolvedTier = "L1_LOCAL_FAST_V5"
	return sr, nil
}

func hasCompatibleCodec(sr *StreamResult) bool {
	if sr == nil || len(sr.Codecs) == 0 {
		return false
	}
	for _, c := range sr.Codecs {
		if c != "" && c != "bytevc2" {
			return true
		}
	}
	return false
}

// Tier 1B: 官方 7.4.5 video_tab 路由 (GET + 纯 Go V5 签名，若全量仅返回 bytevc2/H.266 则自动降级 58032 取 hevc/h264)
func resolveTier1VideoTab(ctx context.Context, client *http.Client, device *ClientDeviceIdentity, vid string, seriesID string, epNum int) (*StreamResult, error) {
	sr, err := resolveTier1VideoTabWithVersion(ctx, client, device, vid, seriesID, epNum, officialAppVersionCode, officialAppVersionName)
	if err == nil && sr != nil && hasCompatibleCodec(sr) {
		return sr, nil
	}
	if sr != nil && !hasCompatibleCodec(sr) {
		log.Printf("⚠️ [LocalLadder] video_tab 74532 only returned bytevc2 (H.266) for vid=%s, downgrading version_code=58032 for hevc/h264", vid)
		if legacySR, legacyErr := resolveTier1VideoTabWithVersion(ctx, client, device, vid, seriesID, epNum, "58032", "5.8.0.32"); legacyErr == nil && legacySR != nil && hasCompatibleCodec(legacySR) {
			return legacySR, nil
		}
	}
	return sr, err
}

func resolveTier1VideoTabWithVersion(ctx context.Context, client *http.Client, device *ClientDeviceIdentity, vid string, seriesID string, epNum int, versionCode, versionName string) (*StreamResult, error) {
	params := append(buildV5DeviceParamsWithVersion(device, versionCode, versionName),
		v5KV{K: "video_id", V: vid},
		v5KV{K: "video_id_type", V: "0"},
		v5KV{K: "device_level", V: "1"},
		v5KV{K: "need_all_video_definition", V: "1"},
		v5KV{K: "need_mp4_align", V: "0"},
		v5KV{K: "use_os_player", V: "0"},
		v5KV{K: "video_platform", V: "1024"},
		v5KV{K: "source", V: "0"},
		v5KV{K: "from_video_id", V: ""},
	)
	var lastErr error
	for _, baseURL := range []string{tabModelURL, tabModelURLB, tabModelURLA} {
		signed, err := SignV5Playback(baseURL, params, []byte{}, time.Now().UnixMilli())
		if err != nil {
			lastErr = err
			continue
		}
		for _, includeMedusa := range []bool{false, true} {
			req, err := http.NewRequestWithContext(ctx, "GET", signed.URL, nil)
			if err != nil {
				lastErr = err
				continue
			}
			req.Header.Set("User-Agent", officialPlaybackUA)
			req.Header.Set("Accept", "application/json; charset=utf-8")
			req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
			for k, v := range signed.Headers {
				if strings.EqualFold(k, "x-ss-stub") || strings.EqualFold(k, "Content-Type") || strings.EqualFold(k, "Content-Encoding") {
					continue
				}
				if !includeMedusa && strings.EqualFold(k, "x-medusa") {
					continue
				}
				req.Header.Set(k, v)
			}

			resp, err := client.Do(req)
			if err != nil {
				lastErr = err
				continue
			}
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
			statusCode := resp.StatusCode
			resp.Body.Close()
			if statusCode != http.StatusOK {
				lastErr = fmt.Errorf("video_tab HTTP %d", statusCode)
				continue
			}
			if readErr != nil || len(body) == 0 {
				lastErr = fmt.Errorf("video_tab empty body")
				continue
			}
			var root map[string]interface{}
			if err := json.Unmarshal(body, &root); err != nil {
				lastErr = fmt.Errorf("video_tab json parse error: %w", err)
				continue
			}
			dataMap, _ := root["data"].(map[string]interface{})
			if dataMap == nil {
				lastErr = fmt.Errorf("video_tab missing data")
				continue
			}
			vmdMap, _ := dataMap["video_model_data"].(map[string]interface{})
			if vmdMap == nil {
				vmdMap = dataMap
			}
			entry, _ := vmdMap[vid].(map[string]interface{})
			if entry == nil {
				lastErr = fmt.Errorf("video_tab missing entry for vid %s", vid)
				continue
			}
			var modelMap map[string]interface{}
			switch vm := entry["video_model"].(type) {
			case string:
				if strings.TrimSpace(vm) != "" {
					decoded := vm
					if dec, err := base64.StdEncoding.DecodeString(vm); err == nil && len(dec) > 0 {
						decoded = string(dec)
					}
					_ = json.Unmarshal([]byte(decoded), &modelMap)
				}
			case map[string]interface{}:
				modelMap = vm
			}
			if modelMap == nil && entry["video_list"] != nil {
				modelMap = entry
			}
			sr := parseVideoModelToStreamResult(modelMap, seriesID, epNum)
			if sr == nil || len(sr.Streams) == 0 {
				lastErr = fmt.Errorf("video_tab no playable streams")
				continue
			}
			sr.Source = "Tier1-VideoTab"
			sr.ResolvedTier = "L1_LOCAL_FAST_V5"
			return sr, nil
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("video_tab unavailable")
	}
	return nil, lastErr
}

// Tier 2: 官方 multi_video_model/player/v1 路由 (POST + GZIP + 纯 Go V5 签名)
func resolveTier2MultiVideoModel(ctx context.Context, client *http.Client, device *ClientDeviceIdentity, vid string, seriesID string, epNum int) (*StreamResult, error) {
	payload := map[string]interface{}{
		"biz_param": map[string]interface{}{
			"detail_page_version":       0,
			"device_level":              1,
			"disable_digg_stat":         false,
			"disable_video_relate_book": false,
			"need_all_video_definition": true,
			"need_mp4_align":            false,
			"use_os_player":             false,
			"use_server_dns":            false,
			"video_platform":            1024,
		},
		"mixed_video_id_map": map[string]interface{}{
			"1004": []string{vid},
		},
		"dr_scene": "player",
	}

	gzBytes, err := gzipCompressJSON(payload)
	if err != nil {
		return nil, err
	}
	md5Sum := md5.Sum(gzBytes)
	md5Stub := strings.ToUpper(hex.EncodeToString(md5Sum[:]))

	for _, baseURL := range []string{playbackModelURLA, playbackModelURLB} {
		signed, err := SignV5Playback(baseURL, buildV5DeviceParams(device), gzBytes, time.Now().UnixMilli())
		if err != nil {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, "POST", signed.URL, bytes.NewReader(gzBytes))
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", officialPlaybackUA)
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		req.Header.Set("Content-Encoding", "gzip")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("x-ss-stub", md5Stub)
		for k, v := range signed.Headers {
			if strings.EqualFold(k, "x-medusa") {
				continue
			}
			req.Header.Set(k, v)
		}

		resp, err := client.Do(req)
		if err != nil {
			continue
		}

		body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
		resp.Body.Close()
		if err != nil || len(body) == 0 {
			continue
		}

		var root map[string]interface{}
		if err := json.Unmarshal(body, &root); err != nil {
			continue
		}

		dataMap, _ := root["data"].(map[string]interface{})
		if dataMap == nil {
			continue
		}

		bucket := dataMap
		if b1004, ok := dataMap["1004"].(map[string]interface{}); ok && b1004 != nil {
			bucket = b1004
		}
		entry, _ := bucket[vid].(map[string]interface{})
		if entry == nil {
			continue
		}

		var modelMap map[string]interface{}
		switch vm := entry["video_model"].(type) {
		case string:
			decoded := vm
			if dec, err := base64.StdEncoding.DecodeString(vm); err == nil && len(dec) > 0 {
				decoded = string(dec)
			}
			_ = json.Unmarshal([]byte(decoded), &modelMap)
		case map[string]interface{}:
			modelMap = vm
		}
		if modelMap == nil && entry["video_list"] != nil {
			modelMap = entry
		}

		sr := parseVideoModelToStreamResult(modelMap, seriesID, epNum)
		if sr != nil && len(sr.Streams) > 0 {
			sr.Source = "Tier2-MultiVideoModel"
			sr.ResolvedTier = "L1_LOCAL_FAST_V5"
			return sr, nil
		}
	}
	return nil, fmt.Errorf("multi_video_model unavailable")
}

// Tier 3: 官方 SDK video_model/v1 路由 (POST)
func resolveTier3SDKVideoModel(ctx context.Context, client *http.Client, device *ClientDeviceIdentity, vid string, seriesID string, epNum int) (*StreamResult, error) {
	q := url.Values{
		"aid":             {"1967"},
		"app_name":        {"novelapp"},
		"version_code":    {"72132"},
		"version_name":    {"7.2.1.32"},
		"channel":         {"update_64"},
		"device_platform": {"android"},
		"device_type":     {"Xiaomi"},
		"device_id":       {device.DeviceID},
		"iid":             {device.IID},
		"os_version":      {"13"},
		"_rticket":        {strconv.FormatInt(time.Now().UnixMilli(), 10)},
	}

	payload := map[string]interface{}{
		"video_id":     vid,
		"content_type": 1004,
		"biz_param": map[string]interface{}{
			"detail_page_version":       0,
			"device_level":              3,
			"disable_digg_stat":         false,
			"disable_video_relate_book": false,
			"from_video_id":             "",
			"need_all_video_definition": true,
			"need_mp4_align":            false,
			"source":                    4,
			"use_os_player":             false,
			"use_server_dns":            false,
			"video_platform":            3,
		},
	}
	payloadBytes, _ := json.Marshal(payload)

	reqURL := sdkShortplayModelURL + "?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, "POST", reqURL, bytes.NewReader(payloadBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "com.dragon.read")
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil || len(body) == 0 {
		return nil, fmt.Errorf("sdk video_model empty body")
	}

	var root map[string]interface{}
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, err
	}
	dataMap, _ := root["data"].(map[string]interface{})
	if dataMap == nil {
		return nil, fmt.Errorf("sdk video_model missing data")
	}

	var modelMap map[string]interface{}
	if vm, ok := dataMap["video_model"].(string); ok && vm != "" {
		decoded := vm
		if dec, err := base64.StdEncoding.DecodeString(vm); err == nil && len(dec) > 0 {
			decoded = string(dec)
		}
		_ = json.Unmarshal([]byte(decoded), &modelMap)
	} else if vm, ok := dataMap["video_model"].(map[string]interface{}); ok {
		modelMap = vm
	}
	if modelMap == nil && dataMap["video_list"] != nil {
		modelMap = dataMap
	}

	sr := parseVideoModelToStreamResult(modelMap, seriesID, epNum)
	if sr != nil && len(sr.Streams) > 0 {
		sr.Source = "Tier3-SDKVideoModel"
		sr.ResolvedTier = "L1_LOCAL_FAST_V5"
		return sr, nil
	}
	return nil, fmt.Errorf("sdk video_model no streams")
}

// Tier 4: 云端 Station / 边缘节点预热回退 (调用网关 play-intent，调度内部 Mac1/NK28/Mac2 算力网格)
func resolveTier4StationGateway(ctx context.Context, client *http.Client, dramaID int64, epNum int, vid string) (*StreamResult, error) {
	metaHost := GetStationEndpoint()
	if metaHost == "" {
		metaHost = "https://open.flashvcp.org"
	}
	metaHost = strings.TrimRight(metaHost, "/")

	operator := StationOperatorID()
	if operator == "" {
		operator = "op-admin-root"
	}

	cloudDramaID := fmt.Sprintf("drama-%d", dramaID)
	epID := fmt.Sprintf("ep-%d", epNum)
	seriesIDStr := fmt.Sprintf("%d", dramaID)
	if vid != "" && vid != seriesIDStr {
		epID = "ep-" + vid
	}
	reqURL := fmt.Sprintf("%s/api/v1/station/dramas/%s/episodes/%s/play-intent?operatorId=%s",
		metaHost, url.PathEscape(cloudDramaID), url.PathEscape(epID), url.QueryEscape(operator))

	payload := map[string]interface{}{
		"episodeNumber": epNum,
		"sourceVideoId": vid,
		"clientDevice": map[string]interface{}{
			"platform":       "windows_desktop",
			"supportsHevc":   true,
			"preferredCodec": "h264",
			"supportsCenc":   true,
		},
	}
	payloadBytes, _ := json.Marshal(payload)

	req, err := http.NewRequestWithContext(ctx, "POST", reqURL, bytes.NewReader(payloadBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "FlashMusic/1.0")
	req.Header.Set("X-VCP-Operator-ID", operator)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w: station gateway HTTP %d", ErrDramaUnavailable, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("station gateway HTTP %d", resp.StatusCode)
	}

	var envelope struct {
		Code int `json:"code"`
		Data struct {
			PlayURL      string            `json:"playUrl"`
			L1StreamURL  string            `json:"l1StreamUrl"`
			TTLSeconds   int64             `json:"ttlSeconds"`
			ContentKey   string            `json:"contentKeyHex"`
			SelectedCode string            `json:"selectedCodec"`
			Quality      string            `json:"quality"`
			CandidateURLs []string         `json:"candidateUrls"`
			L1Crypto     *struct {
				KeyHex string `json:"keyHex"`
			} `json:"l1Crypto"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return nil, err
	}
	if envelope.Code != 0 {
		return nil, fmt.Errorf("station gateway rejected with code %d", envelope.Code)
	}

	playURL := envelope.Data.PlayURL
	if playURL == "" {
		playURL = envelope.Data.L1StreamURL
	}
	if playURL == "" {
		return nil, fmt.Errorf("empty playable stream url from station gateway")
	}

	keyHex := envelope.Data.ContentKey
	if keyHex == "" && envelope.Data.L1Crypto != nil {
		keyHex = envelope.Data.L1Crypto.KeyHex
	}

	quality := envelope.Data.Quality
	if quality == "" {
		quality = "1080P"
	}

	streams := map[string]string{
		quality: playURL,
	}
	backupURLs := make(map[string][]string)
	if len(envelope.Data.CandidateURLs) > 1 {
		backupURLs[quality] = envelope.Data.CandidateURLs[1:]
	}

	ttl := time.Duration(envelope.Data.TTLSeconds) * time.Second
	if ttl <= 0 {
		ttl = 2 * time.Hour
	}

	return &StreamResult{
		SeriesID:       seriesIDStr,
		Episode:        epNum,
		DefaultQuality: quality,
		Streams:        streams,
		BackupURLs:     backupURLs,
		ContentKeyHex:  keyHex,
		ExpireAt:       time.Now().Add(ttl),
		Source:         "Tier4-ComputeGridGateway",
		ResolvedTier:   "L3_GATEWAY_GRID",
	}, nil
}

// ==============================================================================
// 闪影桌面端 (FlashMusic) 三层智能出流阶梯架构 (完全对齐 TV 端标准)
//
// 第 0 层：L0_MEMORY_TTL    - 内存 TTL 直出 (同剧集 2 小时有效，0ms 极速起播，0 网络请求)
// 第 1 层：L1_LOCAL_FAST_V5 - 桌面本地家庭宽带直接搞定 (纯算法快轨: video_tab / multi_video_model，1ms 纯内存运算，0 进程开销)
// 第 2 层：L2_NATIVE_SO     - 桌面本地 Native .SO 辅助搞定 (内置 companion 加载真实 libmetasec_ml.so 活体环境，抗官方风控)
// 第 3 层：L3_GATEWAY_GRID  - 闪播云端算力网格代算直链兜底 (调度香港网关 11 大算力节点 NK28 / Mac 1 / Mac 2 / Dell 等)
// ==============================================================================
func ResolveLocalDramaStreamWithFallback(ctx context.Context, dramaID int64, epNum int, vid string) (*StreamResult, error) {
	seriesIDStr := fmt.Sprintf("%d", dramaID)

	// 【第 0 步：超高速内存直出 (0ms)】
	if cached, ok := globalTTLCache.Get(seriesIDStr, epNum); ok && cached != nil {
		if cached.ResolvedTier == "" {
			cached.ResolvedTier = "L0_MEMORY_TTL"
		}
		return cached, nil
	}

	if vid == "" {
		vid = GetEpisodeVID(seriesIDStr, epNum)
	}

	httpClient := &http.Client{Timeout: 15 * time.Second}

	if vid != "" {
		device, err := GetOrCreateDeviceIdentity()
		if err != nil || device == nil {
			device = &ClientDeviceIdentity{
				DeviceID: "3427591118174731",
				IID:      "3427591118424587",
			}
		}

		// ----------------------------------------------------------------------
		// 【第 1 层：L1 本地纯算法快轨 (1ms 内存级纯 Go V5 签名，0 外部进程开销)】
		// ----------------------------------------------------------------------
		var l1Err error
		if sr, err := resolveTier1VideoTab(ctx, httpClient, device, vid, seriesIDStr, epNum); err == nil && sr != nil {
			sr.ResolvedTier = "L1_LOCAL_FAST_V5"
			globalTTLCache.SetWithTier(seriesIDStr, epNum, sr.Streams, sr.Codecs, sr.BackupURLs, sr.ContentKeyHex, "L1_LOCAL_FAST_V5", 2*time.Hour)
			log.Printf("⚡ [LocalLadder] L1_LOCAL_FAST_V5 (video_tab) resolved drama=%d ep=%d (streams=%d key=%t)", dramaID, epNum, len(sr.Streams), sr.ContentKeyHex != "")
			return sr, nil
		} else {
			l1Err = err
		}

		if sr, err := resolveTier1PreloadV5(ctx, httpClient, device, vid, seriesIDStr, epNum); err == nil && sr != nil {
			sr.ResolvedTier = "L1_LOCAL_FAST_V5"
			globalTTLCache.SetWithTier(seriesIDStr, epNum, sr.Streams, sr.Codecs, sr.BackupURLs, sr.ContentKeyHex, "L1_LOCAL_FAST_V5", 2*time.Hour)
			log.Printf("⚡ [LocalLadder] L1_LOCAL_FAST_V5 (preload) resolved drama=%d ep=%d (streams=%d key=%t)", dramaID, epNum, len(sr.Streams), sr.ContentKeyHex != "")
			return sr, nil
		} else if l1Err == nil {
			l1Err = err
		}

		if sr, err := resolveTier2MultiVideoModel(ctx, httpClient, device, vid, seriesIDStr, epNum); err == nil && sr != nil {
			sr.ResolvedTier = "L1_LOCAL_FAST_V5"
			globalTTLCache.SetWithTier(seriesIDStr, epNum, sr.Streams, sr.Codecs, sr.BackupURLs, sr.ContentKeyHex, "L1_LOCAL_FAST_V5", 2*time.Hour)
			log.Printf("⚡ [LocalLadder] L1_LOCAL_FAST_V5 (multi_video_model) resolved drama=%d ep=%d (streams=%d key=%t)", dramaID, epNum, len(sr.Streams), sr.ContentKeyHex != "")
			return sr, nil
		} else if l1Err == nil {
			l1Err = err
		}

		if sr, err := resolveTier3SDKVideoModel(ctx, httpClient, device, vid, seriesIDStr, epNum); err == nil && sr != nil {
			sr.ResolvedTier = "L1_LOCAL_FAST_V5"
			globalTTLCache.SetWithTier(seriesIDStr, epNum, sr.Streams, sr.Codecs, sr.BackupURLs, sr.ContentKeyHex, "L1_LOCAL_FAST_V5", 2*time.Hour)
			log.Printf("⚡ [LocalLadder] L1_LOCAL_FAST_V5 (sdk_video_model) resolved drama=%d ep=%d (streams=%d key=%t)", dramaID, epNum, len(sr.Streams), sr.ContentKeyHex != "")
			return sr, nil
		} else if l1Err == nil {
			l1Err = err
		}

		log.Printf("⚠️ [LocalLadder] L1 纯算法快轨未命中或遇阻 (err=%v)，降级至 L2 本地 Native .so 引擎...", l1Err)

		// ----------------------------------------------------------------------
		// 【第 2 层：L2 本地 Native .so 辅助搞定 (内置伴侣真实加载 libmetasec_ml.so 活体指纹)】
		// ----------------------------------------------------------------------
		if sr, err := resolveTier0LocalCompanion(ctx, vid, seriesIDStr, epNum); err == nil && sr != nil {
			sr.ResolvedTier = "L2_NATIVE_SO"
			globalTTLCache.SetWithTier(seriesIDStr, epNum, sr.Streams, sr.Codecs, sr.BackupURLs, sr.ContentKeyHex, "L2_NATIVE_SO", 2*time.Hour)
			log.Printf("🛡️ [LocalLadder] L2_NATIVE_SO (Local Companion) resolved drama=%d ep=%d (streams=%d key=%t)", dramaID, epNum, len(sr.Streams), sr.ContentKeyHex != "")
			return sr, nil
		} else {
			log.Printf("⚠️ [LocalLadder] L2 本地 Native .so 引擎未就绪或执行受阻 (err=%v)，降级至 L3 云端算力网格...", err)
		}
	}

	// --------------------------------------------------------------------------
	// 【第 3 层：L3 闪播云端算力网格代算直链兜底 (调度香港网关 11 大算力节点)】
	// --------------------------------------------------------------------------
	sr, t3Err := resolveTier4StationGateway(ctx, httpClient, dramaID, epNum, vid)
	if t3Err == nil && sr != nil {
		sr.ResolvedTier = "L3_GATEWAY_GRID"
		globalTTLCache.SetWithTier(seriesIDStr, epNum, sr.Streams, sr.Codecs, sr.BackupURLs, sr.ContentKeyHex, "L3_GATEWAY_GRID", 2*time.Hour)
		log.Printf("☁️ [LocalLadder] L3_GATEWAY_GRID (Station Gateway) resolved drama=%d ep=%d (streams=%d key=%t)", dramaID, epNum, len(sr.Streams), sr.ContentKeyHex != "")
		return sr, nil
	} else if t3Err != nil {
		log.Printf("⚠️ [LocalLadder] L3_GATEWAY_GRID failed drama=%d ep=%d vid=%q: %v", dramaID, epNum, vid, t3Err)
	}

	if t3Err != nil && errors.Is(t3Err, ErrDramaUnavailable) {
		return nil, fmt.Errorf("%w: %v", ErrDramaUnavailable, t3Err)
	}
	return nil, fmt.Errorf("all 3 ladder tiers (L1_FAST_V5 -> L2_NATIVE_SO -> L3_GATEWAY_GRID) exhausted for drama %d ep %d", dramaID, epNum)
}
