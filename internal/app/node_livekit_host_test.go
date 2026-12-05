package app

import (
	"strings"
	"testing"
)

func TestRenderDesktopLiveKitYAML_DynamicStunAndNoTurn(t *testing.T) {
	yaml := renderDesktopLiveKitYAML(localLiveKitConfig{
		APIKey:      "fvcp_desk_test",
		APISecret:   "secret123",
		STUNServers: []string{"stun:stun.hjth09.com:3478", "turn:1.2.3.4:3478", "stun-hk.flashvcp.com:3478"},
	})
	if !strings.Contains(yaml, "    - stun.hjth09.com:3478") || !strings.Contains(yaml, "    - stun-hk.flashvcp.com:3478") {
		t.Fatalf("expected dynamic STUN servers in YAML, got:\n%s", yaml)
	}
	if strings.Contains(yaml, "turn:") || strings.Contains(yaml, "1.2.3.4") {
		t.Fatalf("TURN must never be emitted in livekit.yaml, got:\n%s", yaml)
	}
}
