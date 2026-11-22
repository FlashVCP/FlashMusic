package vcp

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	registerSaltBytes, _ = hex.DecodeString("4dd4c2e6b83162090e52b3c7a6733ba41cb2462b829ab58a196b39db57177524f49baf7f08e8d68d26a72e37c1a95a2f1f05a51892aef2949732b62a38aadd58")
	registerMagicPrefix  = []byte{0x74, 0x63, 0x05, 0x10, 0x00, 0x00}
	nativeRegisterMu     sync.Mutex
	startupRegisterOnce  sync.Once
)

func randomHex(byteLen int) string {
	b := make([]byte, byteLen)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randomUUIDv4() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func pkcs7Padding(data []byte, blockSize int) []byte {
	padLen := blockSize - (len(data) % blockSize)
	if padLen == 0 {
		padLen = blockSize
	}
	pad := bytes.Repeat([]byte{byte(padLen)}, padLen)
	return append(data, pad...)
}

// BuildNativeRegisterPacket crafts the official device registration packet with standard AES-CBC and SHA-512 KDF.
func BuildNativeRegisterPacket(nowMs int64) (packet []byte, cdid string, openudid string, err error) {
	if nowMs <= 0 {
		nowMs = time.Now().UnixNano() / int64(time.Millisecond)
	}
	cdid = randomUUIDv4()
	openudid = randomHex(8)

	header := map[string]interface{}{
		"display_name":           "红果免费短剧",
		"update_version_code":    73932,
		"manifest_version_code":  73932,
		"app_version_minor":      "7.3.9.32",
		"aid":                    8662,
		"channel":                "update_64",
		"package":                "com.phoenix.read",
		"app_version":            "7.3.9.32",
		"version_code":           73932,
		"sdk_version":            "3.7.0-rc.34-fanqie-xiaoshuo",
		"sdk_target_version":     29,
		"git_hash":               "3a88f4e",
		"os":                     "Android",
		"os_version":             "16",
		"os_api":                 36,
		"device_model":           "25053RT47C",
		"device_brand":           "Redmi",
		"device_manufacturer":    "Redmi",
		"cpu_abi":                "arm64-v8a",
		"release_build":          "b5e187f",
		"density_dpi":            520,
		"display_density":        "mdpi",
		"resolution":             "1280x2772",
		"language":               "zh",
		"timezone":               8,
		"access":                 "wifi",
		"not_request_sender":     0,
		"carrier":                "CHINA MOBILE",
		"mcc_mnc":                "46000",
		"rom":                    "eng.root.20231116.160340",
		"rom_version":            "W528JS release-keys",
		"cdid":                   cdid,
		"sig_hash":               "56a962410c494bbaf0b58dba20cae56f",
		"openudid":               openudid,
		"clientudid":             randomUUIDv4(),
		"ipv6_list":              []string{},
		"region":                 "CN",
		"tz_name":                "Asia/Shanghai",
		"tz_offset":              28800,
		"sim_region":             "cn",
		"sim_serial_number":      []string{},
		"oaid_may_support":       false,
		"req_id":                 randomUUIDv4(),
		"device_platform":        "android",
		"custom": map[string]interface{}{
			"account_region_src": "fallback",
			"account_region":     "cn",
			"host_bit":           64,
			"dragon_device_type": "phone",
		},
		"pre_installed_channel":  "",
		"apk_first_install_time": nowMs,
		"is_system_app":          0,
		"sdk_flavor":             "china",
		"guest_mode":             0,
	}

	rawJSON, err := json.Marshal(map[string]interface{}{
		"magic_tag": "ss_app_log",
		"header":    header,
		"_gen_time": nowMs,
	})
	if err != nil {
		return nil, "", "", err
	}

	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	if _, err := gw.Write(rawJSON); err != nil {
		return nil, "", "", err
	}
	if err := gw.Close(); err != nil {
		return nil, "", "", err
	}
	compressed := gzBuf.Bytes()

	randomBytes := make([]byte, 32)
	if _, err := rand.Read(randomBytes); err != nil {
		return nil, "", "", err
	}

	// derived = sha512(concat([sha512(random), KDF_SALT]))
	rHash := sha512.Sum512(randomBytes)
	derived := sha512.Sum512(append(rHash[:], registerSaltBytes...))

	// plaintext = concat([sha512(compressed), compressed])
	cHash := sha512.Sum512(compressed)
	plaintext := append(cHash[:], compressed...)

	block, err := aes.NewCipher(derived[:16])
	if err != nil {
		return nil, "", "", err
	}
	padded := pkcs7Padding(plaintext, aes.BlockSize)
	encrypted := make([]byte, len(padded))
	mode := cipher.NewCBCEncrypter(block, derived[16:32])
	mode.CryptBlocks(encrypted, padded)

	packet = make([]byte, 0, len(registerMagicPrefix)+len(randomBytes)+len(encrypted))
	packet = append(packet, registerMagicPrefix...)
	packet = append(packet, randomBytes...)
	packet = append(packet, encrypted...)
	return packet, cdid, openudid, nil
}

// RegisterDeviceNative ensures an official device profile is registered (single-flight, mutex-guarded).
func RegisterDeviceNative(ctx context.Context) (*ClientDeviceIdentity, error) {
	return EnsureRegisteredDevice(ctx, false)
}

// EnsureRegisteredDevice is the single source of truth for device registration across the entire client.
// Concurrent callers wait on nativeRegisterMu and share the same persisted identity without duplicate requests.
func EnsureRegisteredDevice(ctx context.Context, forceNew bool) (*ClientDeviceIdentity, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !forceNew {
		if existing := GetRegisteredDeviceIdentity(); existing != nil {
			return existing, nil
		}
	}

	nativeRegisterMu.Lock()
	defer nativeRegisterMu.Unlock()

	if forceNew {
		ClearRegisteredDeviceIdentity()
	} else if existing := GetRegisteredDeviceIdentity(); existing != nil {
		return existing, nil
	}

	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
		identity, err := registerDeviceOnce(ctx)
		if err == nil && identity != nil {
			return identity, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func registerDeviceOnce(ctx context.Context) (*ClientDeviceIdentity, error) {
	nowMs := time.Now().UnixNano() / int64(time.Millisecond)
	packet, cdid, openudid, err := BuildNativeRegisterPacket(nowMs)
	if err != nil {
		return nil, fmt.Errorf("build register packet failed: %w", err)
	}

	stubHash := md5.Sum(packet)
	stubHex := strings.ToUpper(hex.EncodeToString(stubHash[:]))

	endpoint := "https://log5-applog-lf.fqnovel.com/service/2/device_register/?tt_data=a&cronet_version=8d40f833_2026-03-03&ttnet_version=4.2.243.31-douyin&use_store_region_cookie=1"
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(packet))
	if err != nil {
		return nil, err
	}

	req.Header.Set("User-Agent", "com.phoenix.read/72232 (Linux; U; Android 16; zh_CN; 25053RT47C; Build/BP2A.250605.031.A3)")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/octet-stream;tt-data=a")
	req.Header.Set("log-encode-type", "gzip")
	req.Header.Set("x-ss-dp", "8662")
	req.Header.Set("x-ss-req-ticket", strconv.FormatInt(nowMs, 10))
	req.Header.Set("x-vc-bdturing-sdk-version", "4.0.3.cn")
	req.Header.Set("lc", "101")
	req.Header.Set("sdk-version", "2")
	req.Header.Set("passport-sdk-version", "5051452")
	req.Header.Set("x-neptune", "-8|50:51:59:30:40:47:49:39")
	req.Header.Set("x-ss-stub", stubHex)

	resp, err := directApiClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("device register request failed: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read register response failed: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("device register HTTP status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	var resMap map[string]interface{}
	if err := json.Unmarshal(bodyBytes, &resMap); err != nil {
		return nil, fmt.Errorf("parse register response JSON failed: %w", err)
	}

	extractStr := func(field string) string {
		if v, ok := resMap[field+"_str"]; ok && v != nil {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		if v, ok := resMap[field]; ok && v != nil {
			switch val := v.(type) {
			case string:
				return strings.TrimSpace(val)
			case float64:
				return fmt.Sprintf("%.0f", val)
			case int64:
				return strconv.FormatInt(val, 10)
			}
		}
		return ""
	}

	deviceID := extractStr("device_id")
	iid := extractStr("install_id")
	if deviceID == "" || iid == "" {
		return nil, fmt.Errorf("register response missing device_id or install_id: %s", string(bodyBytes))
	}

	identity := &ClientDeviceIdentity{
		DeviceID:   deviceID,
		IID:        iid,
		CDID:       cdid,
		OpenUDID:   openudid,
		SavedAt:    time.Now().UTC().Format(time.RFC3339),
		Registered: true,
	}

	if err := SaveRegisteredDeviceIdentity(identity); err != nil {
		return nil, fmt.Errorf("save registered device identity failed: %w", err)
	}

	return identity, nil
}

// EnsureRegisteredDeviceNativeBackground kicks off single-flight native device registration once at startup.
func EnsureRegisteredDeviceNativeBackground() {
	startupRegisterOnce.Do(func() {
		if id := GetRegisteredDeviceIdentity(); id != nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = EnsureRegisteredDevice(ctx, false)
		}()
	})
}
