package app

import (
	"path/filepath"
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
