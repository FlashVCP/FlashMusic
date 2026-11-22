package nodeagent

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestManagerConfiguration(t *testing.T) {
	mgr := NewManager(Config{})
	st := mgr.GetStatus()
	if st.Active {
		t.Fatalf("expected inactive manager on init")
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	_, err := mgr.ProbeHandshake(ctx)
	if err == nil {
		t.Fatalf("expected error when executable path is not configured")
	}

	tmpDir := t.TempDir()
	absPath := filepath.Join(tmpDir, "fake-agent.exe")

	err = mgr.UpdateConfig(Config{
		ExecutablePath: absPath,
		StateRootDir:   tmpDir,
		HostVersion:    "0.1.0",
	})
	if err != nil {
		t.Fatalf("unexpected error updating config: %v", err)
	}

	cfg := mgr.cfg
	if cfg.HostVersion != "0.1.0" || cfg.EcosystemSourceID != "flashmusic" || cfg.ChannelID != "desktop" {
		t.Fatalf("config defaults not applied: %+v", cfg)
	}
}

func TestManagerShutdown(t *testing.T) {
	mgr := NewManager(Config{})
	mgr.Shutdown() // 幂等验证
}
