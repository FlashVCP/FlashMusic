package vcp

import (
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Embedded default factory rule engine (shipped inside binary)
//
//go:embed embedded_rules.js
var defaultFactoryRules []byte

var embeddedVersionRegex = regexp.MustCompile(`(?m)^\s*\*?\s*Version:\s*([0-9]+(?:\.[0-9]+)*)`)

func extractRuleVersion(script []byte) string {
	m := embeddedVersionRegex.FindSubmatch(script)
	if len(m) >= 2 {
		return strings.TrimSpace(string(m[1]))
	}
	return "factory"
}

func isNewerRuleVersion(candidate, current string) bool {
	if candidate == "" {
		return false
	}
	if current == "" || current == "factory" {
		return true
	}
	cParts := strings.Split(candidate, ".")
	curParts := strings.Split(current, ".")
	maxLen := len(cParts)
	if len(curParts) > maxLen {
		maxLen = len(curParts)
	}
	for i := 0; i < maxLen; i++ {
		var cv, curv int
		if i < len(cParts) {
			cv, _ = strconv.Atoi(cParts[i])
		}
		if i < len(curParts) {
			curv, _ = strconv.Atoi(curParts[i])
		}
		if cv > curv {
			return true
		}
		if cv < curv {
			return false
		}
	}
	return false
}

// RuleVersionInfo models the version.json manifest.
type RuleVersionInfo struct {
	Version      string `json:"version"`
	SHA256       string `json:"sha256"`
	SignatureHex string `json:"signature_hex"`
	PublicKeyHex string `json:"public_key_hex"`
	ByteLength   int    `json:"byte_length"`
	UpdatedAt    string `json:"updated_at"`
}

type RuleManager struct {
	mu           sync.RWMutex
	activeScript []byte
	version      string
	rulesDir     string
}

var globalRuleManager *RuleManager
var ruleManagerOnce sync.Once

// GetRuleManager returns the singleton rule manager.
func GetRuleManager() *RuleManager {
	ruleManagerOnce.Do(func() {
		cfgDir, err := os.UserConfigDir()
		if err != nil {
			cfgDir = "."
		}
		rulesDir := filepath.Join(cfgDir, "FlashMusic", "rules")
		_ = os.MkdirAll(rulesDir, 0755)

		factoryVer := extractRuleVersion(defaultFactoryRules)
		rm := &RuleManager{
			rulesDir:     rulesDir,
			activeScript: defaultFactoryRules,
			version:      factoryVer,
		}

		// Try loading local cached rule only if newer than embedded factory version
		rm.loadPersistedRule()
		globalRuleManager = rm

		// Start background rule update check
		go rm.CheckAndUpdateRules()
	})
	return globalRuleManager
}

func (rm *RuleManager) loadPersistedRule() {
	scriptPath := filepath.Join(rm.rulesDir, "engine-rules.js")
	verPath := filepath.Join(rm.rulesDir, "version.json")

	scriptData, err := os.ReadFile(scriptPath)
	if err != nil || len(scriptData) == 0 {
		return
	}
	verData, err := os.ReadFile(verPath)
	if err != nil {
		return
	}

	var ver RuleVersionInfo
	if err := json.Unmarshal(verData, &ver); err != nil {
		return
	}

	rm.mu.RLock()
	currentVer := rm.version
	rm.mu.RUnlock()

	if !isNewerRuleVersion(ver.Version, currentVer) {
		log.Printf("⚡ [RuleEngine] Ignoring older/equal local cache %s (embedded=%s)", ver.Version, currentVer)
		return
	}

	if rm.verifyRule(scriptData, ver.SignatureHex) {
		rm.mu.Lock()
		rm.activeScript = scriptData
		rm.version = ver.Version
		rm.mu.Unlock()
		log.Printf("⚡ [RuleEngine] Loaded verified local rule version: %s (%d bytes)", ver.Version, len(scriptData))
	}
}

func (rm *RuleManager) verifyRule(data []byte, sigHex string) bool {
	pubBytes, err := hex.DecodeString(RuleEnginePublicKeyHex)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		return false
	}
	sigBytes, err := hex.DecodeString(sigHex)
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(pubBytes, data, sigBytes)
}

// GetActiveScript returns the current verified rule script content.
func (rm *RuleManager) GetActiveScript() []byte {
	rm.mu.RLock()
	defer rm.mu.RUnlock()
	return rm.activeScript
}

// GetVersion returns the current active rule version string.
func (rm *RuleManager) GetVersion() string {
	rm.mu.RLock()
	defer rm.mu.RUnlock()
	return rm.version
}

// CheckAndUpdateRules queries static Cloudflare / origin endpoint for rule updates.
func (rm *RuleManager) CheckAndUpdateRules() {
	client := &http.Client{Timeout: 6 * time.Second}
	verURL := "https://origin.flashvcp.org/rules/version.json"
	resp, err := client.Get(verURL)
	if err != nil || resp.StatusCode != http.StatusOK {
		return
	}
	defer resp.Body.Close()

	var remoteVer RuleVersionInfo
	if err := json.NewDecoder(resp.Body).Decode(&remoteVer); err != nil {
		return
	}

	if remoteVer.Version == "" || remoteVer.SignatureHex == "" {
		return
	}

	rm.mu.RLock()
	currentVer := rm.version
	rm.mu.RUnlock()

	if !isNewerRuleVersion(remoteVer.Version, currentVer) {
		return // Already at latest or newer
	}

	// Fetch new rule script
	scriptURL := "https://origin.flashvcp.org/rules/engine-rules.js"
	sResp, err := client.Get(scriptURL)
	if err != nil || sResp.StatusCode != http.StatusOK {
		return
	}
	defer sResp.Body.Close()

	scriptBytes, err := io.ReadAll(sResp.Body)
	if err != nil || len(scriptBytes) == 0 {
		return
	}

	// SHA256 check
	h := sha256.Sum256(scriptBytes)
	hHex := hex.EncodeToString(h[:])
	if remoteVer.SHA256 != "" && !strings.EqualFold(hHex, remoteVer.SHA256) {
		log.Printf("⚠️ [RuleEngine] SHA256 mismatch for remote rules, discarding")
		return
	}

	// Ed25519 signature check
	if !rm.verifyRule(scriptBytes, remoteVer.SignatureHex) {
		log.Printf("⚠️ [RuleEngine] Ed25519 signature verification failed! Possible tampering, rejecting update")
		return
	}

	// Persist
	_ = os.WriteFile(filepath.Join(rm.rulesDir, "engine-rules.js"), scriptBytes, 0644)
	if verBytes, err := json.MarshalIndent(remoteVer, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(rm.rulesDir, "version.json"), verBytes, 0644)
	}

	rm.mu.Lock()
	rm.activeScript = scriptBytes
	rm.version = remoteVer.Version
	rm.mu.Unlock()
	log.Printf("✅ [RuleEngine] Hot-updated dynamic rule to version %s (%d bytes)", remoteVer.Version, len(scriptBytes))
}
