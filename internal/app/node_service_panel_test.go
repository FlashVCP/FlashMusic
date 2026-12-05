package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/nodesession"
)

// Selecting real-time media allows both Cloud decision checks and LiveKit sharing startup.
func TestNodeServiceMediaSelection(t *testing.T) {
	if !nodesession.Available {
		t.Skip("node operations require the local SDK")
	}
	a := newTestApp()
	t.Setenv("FLASHMUSIC_NODE_AGENT_EXE", "")
	defer a.closeNodeService()
	a.getNodeService().showAdvancedConfig = true
	view := ui.NewTester(a.nodeCenterWindowView, 760, 620)
	if err := view.Click("实时媒体"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("检查审核并启动"); err != nil {
		t.Fatal(err)
	}
	if a.nodeService.message == "" {
		t.Fatal("media selection did not dispatch startup validation")
	}
	a.nodeService.message = ""
	if err := view.Click("读取云端判定"); err != nil {
		t.Fatal(err)
	}
	if a.nodeService.message == "" {
		t.Fatal("media decision check was disabled")
	}
}

// An ordinary build exposes the SDK availability notice and cannot dispatch an agent operation.
func TestNodeServiceUnavailableBuild(t *testing.T) {
	if nodesession.Available {
		t.Skip("local SDK build")
	}
	a := newTestApp()
	root := t.TempDir()
	t.Setenv("FLASHMUSIC_NODE_AGENT_EXE", filepath.Join(root, "FlashMateNodeAgent.exe"))
	t.Setenv("FLASHMUSIC_NODE_STATE_ROOT", root)
	defer a.closeNodeService()
	view := ui.NewTester(a.nodeCenterWindowView, 760, 620)
	if err := view.Click("高级诊断 ▾"); err != nil {
		t.Fatalf("failed to open advanced diagnostics: %v", err)
	}
	view.Frame()
	if err := view.Click("检查审核并启动"); err != nil {
		t.Fatal(err)
	}
	if a.nodeService.controller != nil || !view.HasText("本构建未启用节点 SDK") {
		t.Fatal("ordinary build allowed a node action or omitted the SDK notice")
	}
}

// An identity-verified operator can retry submission, but a submitted application ignores the same click.
func TestNodeServiceCanResubmitVerifiedIdentity(t *testing.T) {
	if !nodesession.Available {
		t.Skip("node operations require the local SDK")
	}
	a := newTestApp()
	t.Setenv("FLASHMUSIC_NODE_AGENT_EXE", "")
	p := a.getNodeService()
	defer a.closeNodeService()
	s := nodesession.Status{ApplicationID: "selected-application", Stage: "IDENTITY_VERIFIED"}
	view := ui.NewTester(func(c *ui.Context) { a.drawNodeService(c, p, s) }, 760, 620)
	if err := view.Click("高级诊断 ▾"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if err := view.Click("预检并提交"); err != nil {
		t.Fatal(err)
	}
	if p.message == "" {
		t.Fatal("could not retry an identity-verified application")
	}
	p.message = ""
	s.Stage = "SUBMITTED"
	view.Frame()
	if err := view.Click("预检并提交"); err != nil {
		t.Fatal(err)
	}
	if p.message != "" {
		t.Fatal("the same application could be submitted twice")
	}
}

// The normal sidebar route must expose the same guarded start operation as the standalone window.
func TestNodeServiceSidebarStartRequiresAgent(t *testing.T) {
	if !nodesession.Available {
		t.Skip("node operations require the local SDK")
	}
	a := newTestApp()
	t.Setenv("FLASHMUSIC_NODE_AGENT_EXE", "")
	a.route = route{page: pageNodeBoard}
	view := ui.NewTester(a.view, 1280, 760)
	if err := view.Click("高级诊断 ▾"); err != nil {
		t.Fatalf("failed to open advanced diagnostics: %v", err)
	}
	view.Frame()
	if err := view.Click("检查审核并启动"); err != nil {
		t.Fatal(err)
	}
	if a.nodeService.controller != nil || !view.HasText("请填写 Agent 可执行文件的绝对路径。") {
		t.Fatal("sidebar bypassed node service configuration")
	}
}

// Submitting an account cannot start an agent with a relative state directory.
func TestNodeServiceRejectsRelativeStateDirectory(t *testing.T) {
	if !nodesession.Available {
		t.Skip("node operations require the local SDK")
	}
	a := newTestApp()
	t.Setenv("FLASHMUSIC_NODE_AGENT_EXE", filepath.Join(t.TempDir(), "agent.exe"))
	t.Setenv("FLASHMUSIC_NODE_STATE_ROOT", "relative-state")
	a.getNodeService().showAdvancedConfig = true
	view := ui.NewTester(a.nodeCenterWindowView, 760, 620)
	for _, field := range []struct{ label, value string }{
		{"节点账号", "node-user"}, {"节点密码", "private-test-input"},
	} {
		if err := view.Click(field.label); err != nil {
			t.Fatal(err)
		}
		view.Type(field.value)
	}
	if err := view.Click("预检并提交"); err != nil {
		t.Fatal(err)
	}
	if a.nodeService.controller != nil || !view.HasText("请填写绝对路径的节点状态目录。") {
		t.Fatal("relative path was not rejected before opening an agent")
	}
}

// Recovering a binding tries the configured agent without asking for account credentials.
func TestNodeServiceColdStartReportsAgentFailure(t *testing.T) {
	if !nodesession.Available {
		t.Skip("node operations require the local SDK")
	}
	a := newTestApp()
	root := t.TempDir()
	t.Setenv("FLASHMUSIC_NODE_AGENT_EXE", filepath.Join(root, "missing-agent.exe"))
	t.Setenv("FLASHMUSIC_NODE_STATE_ROOT", root)
	result := make(chan func(), 1)
	a.postUI = func(f func()) { result <- f }
	defer a.closeNodeService()
	view := ui.NewTester(a.nodeCenterWindowView, 760, 620)
	if err := view.Click("高级诊断 ▾"); err != nil {
		t.Fatalf("failed to open advanced diagnostics: %v", err)
	}
	view.Frame()
	if err := view.Click("检查审核并启动"); err != nil {
		t.Fatal(err)
	}
	select {
	case finish := <-result:
		finish()
	case <-time.After(5 * time.Second):
		t.Fatal("agent start did not return")
	}
	view.Frame()
	panel := a.nodeService
	if panel.busy != "" || panel.message == "" || !view.HasText(panel.message) {
		t.Fatal("agent failure did not reach the operator")
	}
	if s := panel.controller.Status(); s.SessionID != "" || s.LeaseID != "" {
		t.Fatal("missing agent produced a sharing session")
	}
}


// TestNodeServiceIdentityFlow verifies creation, DPAPI persistence and reset of self-sovereign identity on panel.
func TestNodeServiceIdentityFlow(t *testing.T) {
	a := newTestApp()
	root := t.TempDir()
	t.Setenv("FLASHMUSIC_NODE_STATE_ROOT", root)
	p := a.getNodeService()
	defer a.closeNodeService()

	if p.activeIdentity != nil {
		t.Fatalf("activeIdentity should initially be nil")
	}

	// 1. Weak password rejection
	p.password = "123456"
	a.createIdentityQuick(p)
	if p.activeIdentity != nil || p.message == "" {
		t.Fatalf("Weak password should be rejected")
	}

	// 2. Strong password creation
	p.password = "FlashMusic2026Node!"
	a.createIdentityQuick(p)
	if p.activeIdentity == nil {
		t.Fatalf("Identity should be created with strong password")
	}
	if !strings.HasPrefix(p.activeIdentity.Address, "0x") {
		t.Errorf("Invalid address format: %s", p.activeIdentity.Address)
	}
	if p.username != p.activeIdentity.Address {
		t.Errorf("Username not auto-populated with address: %s", p.username)
	}

	// 3. Clear identity
	a.clearCurrentIdentity(p)
	if p.activeIdentity != nil {
		t.Errorf("Identity not cleared")
	}
	if p.username != "" {
		t.Errorf("Username not cleared")
	}
}

// TestNodeServiceGoodPaySettlementAndClaimUIFlow verifies end-to-end contribution settlement and on-chain claim.
func TestNodeServiceGoodPaySettlementAndClaimUIFlow(t *testing.T) {
	a := newTestApp()
	root := t.TempDir()
	t.Setenv("FLASHMUSIC_NODE_STATE_ROOT", root)
	p := a.getNodeService()
	defer a.closeNodeService()

	// 1. Create Identity
	p.password = "FlashMusic2026Node!"
	a.createIdentityQuick(p)
	if p.activeIdentity == nil {
		t.Fatalf("identity creation failed")
	}

	// 2. Settle contribution
	a.settleCurrentContribution(p)
	if p.lastSettlement == nil || p.lastSettlement.XFBAwardedUnits <= 0 {
		t.Fatalf("contribution settlement failed: %s", p.message)
	}
	if p.entitlementBalance == nil || p.entitlementBalance.RemainingUnits <= 0 {
		t.Fatalf("balance not updated after settlement: %+v", p.entitlementBalance)
	}
	initialRemaining := p.entitlementBalance.RemainingUnits

	// 3. Claim / Withdraw to chain
	a.claimXFBToChain(p)
	if p.lastClaimReceipt == nil || p.lastClaimReceipt.Status != "CONFIRMED" || !strings.HasPrefix(p.lastClaimReceipt.TxHash, "0x") {
		t.Fatalf("claim to chain failed: %s", p.message)
	}

	// 4. Verify post-claim balance
	if p.entitlementBalance.RemainingUnits != 0 {
		t.Errorf("expected remaining units 0 after full claim, got %d", p.entitlementBalance.RemainingUnits)
	}
	if p.entitlementBalance.ClaimedUnits != initialRemaining {
		t.Errorf("expected claimed units %d, got %d", initialRemaining, p.entitlementBalance.ClaimedUnits)
	}
}

// TestNodeServiceIdentityWizardModalFlow verifies the step-by-step card modal UX for 0-barrier identity creation.
func TestNodeServiceIdentityWizardModalFlow(t *testing.T) {
	a := newTestApp()
	root := t.TempDir()
	t.Setenv("FLASHMUSIC_NODE_STATE_ROOT", root)
	p := a.getNodeService()
	defer a.closeNodeService()

	view := ui.NewTester(a.nodeCenterWindowView, 760, 620)

	// 1. Initial State: identity is nil, modal is closed
	if p.identityModalOpen {
		t.Fatal("modal should initially be closed")
	}

	// 2. Click "一键创建身份卡" -> Modal opens at Step 0
	if err := view.Click("一键创建身份卡"); err != nil {
		t.Fatalf("failed to click create identity button: %v", err)
	}
	view.Frame()
	if !p.identityModalOpen || p.identityModalStep != 0 {
		t.Fatalf("modal did not open at Step 0: open=%v step=%d", p.identityModalOpen, p.identityModalStep)
	}
	if !view.HasText("创建主权身份卡 (Web3 DePIN)") {
		t.Fatal("modal title not found in view tree")
	}

	// 3. Password mismatch validation
	p.modalPassword = "Password123"
	p.modalConfirmPass = "MismatchPassword"
	a.submitModalCreateIdentity(p)
	if p.modalError != "两次输入的密码不一致，请仔细核对" || p.activeIdentity != nil {
		t.Fatalf("password mismatch should be blocked, got err: %s", p.modalError)
	}

	// 4. Weak password validation
	p.modalPassword = "weak"
	p.modalConfirmPass = "weak"
	a.submitModalCreateIdentity(p)
	if p.modalError == "" || p.activeIdentity != nil {
		t.Fatal("weak password should be blocked")
	}

	// 5. Successful submission with strong password -> Transitions to Step 1
	p.modalPassword = "StrongNodePassword2026!"
	p.modalConfirmPass = "StrongNodePassword2026!"
	a.submitModalCreateIdentity(p)
	view.Frame()

	if p.activeIdentity == nil {
		t.Fatal("active identity was not created")
	}
	if p.identityModalStep != 1 {
		t.Fatalf("expected modal step 1, got %d", p.identityModalStep)
	}
	if !view.HasText("主权身份卡创建成功！") {
		t.Fatal("step 1 success view not rendered")
	}
	if !view.HasText(p.activeIdentity.Address) {
		t.Fatal("created identity address not shown in success modal")
	}

	// 6. Click "完成，开始使用" -> Modal closes and active identity is retained
	if err := view.Click("完成，开始使用"); err != nil {
		t.Fatalf("failed to click finish button: %v", err)
	}
	view.Frame()
	if p.identityModalOpen {
		t.Fatal("modal should be closed after finishing")
	}
	if !view.HasText("主权节点通行证 (Flash ID)") {
		t.Fatal("main panel should now display active identity card")
	}

	// 7. Verify file reveal, save as and anti-lost warning buttons exist
	if !view.HasText("📁 在文件夹打开") || !view.HasText("💾 另存为...") {
		t.Fatal("reveal in folder or save as buttons not rendered")
	}
	if !view.HasText("⚠️ 桌面文件容易被系统清理误删") {
		t.Fatal("anti-lost warning not rendered")
	}
}

// TestNodeServiceBackupPrivateKeyModalFlow verifies password verification and private key / mnemonic export.
func TestNodeServiceBackupPrivateKeyModalFlow(t *testing.T) {
	a := newTestApp()
	root := t.TempDir()
	t.Setenv("FLASHMUSIC_NODE_STATE_ROOT", root)
	p := a.getNodeService()
	defer a.closeNodeService()

	// 1. Create Identity with password
	p.password = "StrongPass2026!"
	a.createIdentityQuick(p)
	if p.activeIdentity == nil {
		t.Fatal("identity creation failed")
	}

	view := ui.NewTester(a.nodeCenterWindowView, 760, 620)

	// 2. Open Backup Modal
	if err := view.Click("🔑 备份私钥 / 助记词"); err != nil {
		t.Fatalf("failed to click backup button: %v", err)
	}
	view.Frame()
	if !p.backupModalOpen {
		t.Fatal("backup modal should be open")
	}

	// 3. Wrong password verification
	p.backupVerifyPass = "WrongPass"
	if err := view.Click("验证并查看私钥"); err != nil {
		t.Fatalf("failed to click verify: %v", err)
	}
	view.Frame()
	if p.backupVerified || p.backupError == "" {
		t.Fatal("wrong password should not verify")
	}

	// 4. Correct password verification
	p.backupVerifyPass = "StrongPass2026!"
	if err := view.Click("验证并查看私钥"); err != nil {
		t.Fatalf("failed to click verify with correct pass: %v", err)
	}
	view.Frame()
	if !p.backupVerified {
		t.Fatal("correct password should verify")
	}
	if !view.HasText("以太坊标准私钥") || !view.HasText("12 位主权助记词") {
		t.Fatal("private key or mnemonic view not rendered after verification")
	}
	if !view.HasText(p.activeIdentity.PrivateKeyHex()) {
		t.Fatal("raw private key hex not displayed")
	}
}

// TestNodeServiceWeb3NodeStartStopFlow verifies that possessing a Web3 identity allows instant node sharing without external SDK blockers.
func TestNodeServiceWeb3NodeStartStopFlow(t *testing.T) {
	a := newTestApp()
	root := t.TempDir()
	t.Setenv("FLASHMUSIC_NODE_STATE_ROOT", root)
	p := a.getNodeService()
	defer a.closeNodeService()

	// 1. Create Identity & inject admitted NAT probe
	p.password = "StrongPass2026!"
	p.natProbeFn = func(string) STUNProbeResult {
		return STUNProbeResult{
			NATType:             "CONE",
			Admitted:            true,
			RealtimeCapable:     true,
			SegmentCacheCapable: true,
			AvailableDiskBytes:  50 * 1024 * 1024 * 1024,
			Capabilities:        []string{"rtc_bandwidth", "edge_storage"},
		}
	}
	a.createIdentityQuick(p)

	view := ui.NewTester(a.nodeCenterWindowView, 760, 620)

	// 2. Start Node directly with Web3 identity
	if err := view.Click("一键开启共享"); err != nil {
		t.Fatalf("failed to click start: %v", err)
	}
	view.Frame()

	if !p.web3NodeSharing || p.web3NodeSessionID == "" {
		t.Fatal("node should be in web3 sharing mode")
	}
	if !view.HasText("🟢 已接入加速网络 · 待命中（穿透端口已就绪）") {
		t.Fatal("sharing status badge not shown")
	}

	// 3. Settle during web3 sharing
	a.settleCurrentContribution(p)
	if p.lastSettlement == nil || p.lastSettlement.XFBAwardedUnits <= 0 {
		t.Fatal("settlement should succeed during web3 sharing")
	}

	// 4. Stop Node
	if err := view.Click("停止共享"); err != nil {
		t.Fatalf("failed to click stop: %v", err)
	}
	view.Frame()
	if p.web3NodeSharing {
		t.Fatal("node should no longer be sharing after stop")
	}
}

func TestNodeServiceWeb3NodeBlockedBySymmetricNAT(t *testing.T) {
	a := newTestApp()
	root := t.TempDir()
	t.Setenv("FLASHMUSIC_NODE_STATE_ROOT", root)
	p := a.getNodeService()
	defer a.closeNodeService()

	p.password = "StrongPass2026!"
	p.natProbeFn = func(string) STUNProbeResult {
		return STUNProbeResult{
			NATType:         "SYMMETRIC",
			Admitted:        false,
			RejectionReason: "SYMMETRIC_NAT_BLOCKED",
		}
	}
	a.createIdentityQuick(p)

	view := ui.NewTester(a.nodeCenterWindowView, 760, 620)
	if err := view.Click("一键开启共享"); err != nil {
		t.Fatalf("failed to click start: %v", err)
	}
	view.Frame()

	if p.web3NodeSharing {
		t.Fatal("symmetric NAT node without IPv6 must be blocked from starting")
	}
	if !view.HasText("🔴 路由器限制了直连，暂不可开启") {
		t.Fatalf("expected user-friendly router guidance text, got message %q", p.message)
	}
}


