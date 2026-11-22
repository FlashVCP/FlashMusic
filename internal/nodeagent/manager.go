package nodeagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"flashvcp.local/node-agent-stdiohost"
)

var (
	ErrAgentNotConfigured = errors.New("NODE_AGENT_NOT_CONFIGURED")
	ErrAgentAlreadyActive = errors.New("NODE_AGENT_ALREADY_ACTIVE")
)

// Config 配置 FlashMusic 宿主参数
type Config struct {
	ExecutablePath    string // Agent 可执行文件绝对路径
	StateRootDir      string // Agent 状态根目录（绝对路径）
	HostVersion       string // FlashMusic 客户端版本（如 "0.1.0"）
	EcosystemSourceID string // 默认 "flashmusic"
	ChannelID         string // 默认 "desktop"
}

// Status 宿主观察到的 Agent 当前状态快照
type Status struct {
	Active        bool      `json:"active"`
	LastStartedAt time.Time `json:"lastStartedAt,omitempty"`
	ConnectedVia  string    `json:"connectedVia,omitempty"`
	LastState     string    `json:"lastState,omitempty"`
	LastError     string    `json:"lastError,omitempty"`
}

// Manager 负责 Node Agent 进程生命周期的受控启动与退出
type Manager struct {
	mu     sync.RWMutex
	cfg    Config
	status Status
	cancel context.CancelFunc
}

func NewManager(cfg Config) *Manager {
	if cfg.EcosystemSourceID == "" {
		cfg.EcosystemSourceID = "flashmusic"
	}
	if cfg.ChannelID == "" {
		cfg.ChannelID = "desktop"
	}
	if cfg.HostVersion == "" {
		cfg.HostVersion = "0.1.0"
	}
	return &Manager{
		cfg: cfg,
	}
}

// UpdateConfig 动态更新配置（在 Agent 未运行期间）
func (m *Manager) UpdateConfig(cfg Config) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status.Active {
		return ErrAgentAlreadyActive
	}
	if cfg.EcosystemSourceID == "" {
		cfg.EcosystemSourceID = "flashmusic"
	}
	if cfg.ChannelID == "" {
		cfg.ChannelID = "desktop"
	}
	if cfg.HostVersion == "" {
		cfg.HostVersion = "0.1.0"
	}
	m.cfg = cfg
	return nil
}

// GetStatus 返回当前运行状态快照
func (m *Manager) GetStatus() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status
}

// ProbeHandshake 执行一次受控的 stdio v2 握手探针
// 验证 Agent 可执行文件与环境完备性
func (m *Manager) ProbeHandshake(ctx context.Context) (stdiohost.HandshakeReceipt, error) {
	m.mu.Lock()
	if m.status.Active {
		m.mu.Unlock()
		return stdiohost.HandshakeReceipt{}, ErrAgentAlreadyActive
	}
	cfg := m.cfg
	if cfg.ExecutablePath == "" || !filepath.IsAbs(cfg.ExecutablePath) {
		m.mu.Unlock()
		return stdiohost.HandshakeReceipt{}, fmt.Errorf("%w: invalid executable path", ErrAgentNotConfigured)
	}
	if cfg.StateRootDir == "" || !filepath.IsAbs(cfg.StateRootDir) {
		m.mu.Unlock()
		return stdiohost.HandshakeReceipt{}, fmt.Errorf("%w: invalid state root", ErrAgentNotConfigured)
	}

	if err := os.MkdirAll(cfg.StateRootDir, 0o700); err != nil {
		m.mu.Unlock()
		return stdiohost.HandshakeReceipt{}, fmt.Errorf("failed to create state root: %w", err)
	}

	m.status.Active = true
	m.status.LastStartedAt = time.Now()
	m.status.LastError = ""
	probeCtx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.status.Active = false
		m.cancel = nil
		m.mu.Unlock()
	}()

	receipt, err := stdiohost.Run(probeCtx, cfg.ExecutablePath, cfg.StateRootDir, stdiohost.HostContext{
		HostAppID:         "flashmusic-desktop",
		HostVersion:       cfg.HostVersion,
		EcosystemSourceID: cfg.EcosystemSourceID,
		ChannelID:         cfg.ChannelID,
	})

	m.mu.Lock()
	if err != nil {
		m.status.LastError = err.Error()
	} else {
		m.status.ConnectedVia = receipt.ConnectedVia
		m.status.LastState = receipt.InitializeReply.Snapshot.State
	}
	m.mu.Unlock()

	return receipt, err
}

// Shutdown 安全终止正在进行的握手或运行
func (m *Manager) Shutdown() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.status.Active = false
}
