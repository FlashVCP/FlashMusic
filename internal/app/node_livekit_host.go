package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
)

type localLiveKitConfig struct {
	Port        int
	TCPPort     int
	UDPStart    int
	UDPEnd      int
	APIKey      string
	APISecret   string
	STUNServers []string
}

func generateDesktopLiveKitCredentials() (string, string) {
	b1 := make([]byte, 8)
	b2 := make([]byte, 24)
	_, _ = rand.Read(b1)
	_, _ = rand.Read(b2)
	return "fvcp_desk_" + hex.EncodeToString(b1), hex.EncodeToString(b2)
}

func renderDesktopLiveKitYAML(cfg localLiveKitConfig) string {
	port := cfg.Port
	if port <= 0 {
		port = 18950
	}
	tcpPort := cfg.TCPPort
	if tcpPort <= 0 {
		tcpPort = 18951
	}
	udpStart := cfg.UDPStart
	if udpStart <= 0 {
		udpStart = 50200
	}
	udpEnd := cfg.UDPEnd
	if udpEnd < udpStart {
		udpEnd = 50299
	}

	var stuns []string
	for _, s := range cfg.STUNServers {
		clean := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(s, "stun:"), "STUN:"))
		if clean == "" || strings.HasPrefix(strings.ToLower(clean), "turn:") || strings.HasPrefix(strings.ToLower(clean), "turns:") {
			continue
		}
		stuns = append(stuns, clean)
	}
	if len(stuns) == 0 {
		stuns = append([]string(nil), fallbackSTUNServers...)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "port: %d\n", port)
	b.WriteString("rtc:\n")
	fmt.Fprintf(&b, "  tcp_port: %d\n", tcpPort)
	fmt.Fprintf(&b, "  port_range_start: %d\n", udpStart)
	fmt.Fprintf(&b, "  port_range_end: %d\n", udpEnd)
	b.WriteString("  use_external_ip: true\n")
	b.WriteString("  enable_loopback_candidate: false\n")
	b.WriteString("  stun_servers:\n")
	for _, s := range stuns {
		fmt.Fprintf(&b, "    - %s\n", s)
	}
	b.WriteString("keys:\n")
	fmt.Fprintf(&b, "  %s: %s\n", cfg.APIKey, cfg.APISecret)
	b.WriteString("logging:\n")
	b.WriteString("  level: info\n")
	return b.String()
}

func resolveLiveKitBinaryPath() string {
	if envBin := strings.TrimSpace(os.Getenv("FLASHMUSIC_LIVEKIT_BIN")); envBin != "" {
		if st, err := os.Stat(envBin); err == nil && !st.IsDir() {
			return envBin
		}
	}
	binName := "livekit-server"
	if runtime.GOOS == "windows" {
		binName = "livekit-server.exe"
	}
	if resDir, err := mygo.App.Path(mygo.PathResources); err == nil && resDir != "" {
		for _, c := range []string{
			filepath.Join(resDir, "livekit", binName),
			filepath.Join(resDir, binName),
			filepath.Join(resDir, runtime.GOOS+"-"+runtime.GOARCH, "livekit", binName),
		} {
			if st, sErr := os.Stat(c); sErr == nil && !st.IsDir() {
				return c
			}
		}
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates := []string{
			filepath.Join(exeDir, binName),
			filepath.Join(exeDir, "livekit", binName),
			filepath.Join(exeDir, "resources", "livekit", binName),
			filepath.Join(exeDir, "resources", runtime.GOOS+"-"+runtime.GOARCH, "livekit", binName),
		}
		for _, c := range candidates {
			if st, sErr := os.Stat(c); sErr == nil && !st.IsDir() {
				return c
			}
		}
	}
	if lp, err := exec.LookPath(binName); err == nil {
		return lp
	}
	return ""
}

// maybeStartDesktopLiveKit 如果本机存在 livekit-server 二进制，则动态生成无 TURN 配置并受控启动。
func maybeStartDesktopLiveKit(ctx context.Context, stateDir string, stunServers []string) (apiKey, apiSecret string, port int, started bool) {
	bin := resolveLiveKitBinaryPath()
	if bin == "" {
		return "", "", 0, false
	}
	if stateDir == "" {
		stateDir = filepath.Join(os.TempDir(), "flashmusic-livekit")
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return "", "", 0, false
	}

	apiKey, apiSecret = generateDesktopLiveKitCredentials()
	port = 18950
	yamlContent := renderDesktopLiveKitYAML(localLiveKitConfig{
		Port:        port,
		TCPPort:     18951,
		UDPStart:    50200,
		UDPEnd:      50299,
		APIKey:      apiKey,
		APISecret:   apiSecret,
		STUNServers: stunServers,
	})
	cfgPath := filepath.Join(stateDir, "livekit.yaml")
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0o600); err != nil {
		return "", "", 0, false
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(bin, 0o755)
	}

	cmd := exec.CommandContext(ctx, bin, "--config", cfgPath)
	hideSubprocessWindow(cmd)
	if err := cmd.Start(); err != nil {
		return "", "", 0, false
	}
	go func() {
		_ = cmd.Wait()
	}()
	return apiKey, apiSecret, port, true
}
