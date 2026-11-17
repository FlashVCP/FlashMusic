package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/nodesession"
)

// RunNodeCenter opens only the local node controls. Starting the music shell
// would also initialize its player, catalogue, updater and online services.
func RunNodeCenter() error {
	a := &app{}
	mygo.App.WhenReady(func() {
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title: "FlashMusic · 节点服务", Width: 760, Height: 620,
			MinWidth: 530, MinHeight: 460, Content: ui.View(a.nodeCenterWindowView),
		})
		_ = a.win.SetIcon(brandIconPNG)
	})
	mygo.App.OnWindowAllClosed(mygo.App.Quit)
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { a.closeNodeService() })
	return mygo.App.Run()
}

type nodeServicePanel struct {
	exe, root          string
	username, password string
	agentExe, agentDir string
	controller         *nodesession.Controller
	ctx                context.Context
	cancel             context.CancelFunc
	busy, message      string
}

func (a *app) showingNodeService() bool {
	switch a.route.page {
	case pageNodeBoard, pageNodeStorage, pageNodeEarnings:
		return a.nodeTab == 0 && !a.nowPlaying
	}
	return false
}

func (a *app) getNodeService() *nodeServicePanel {
	if a.nodeService == nil {
		root := os.Getenv("FLASHMUSIC_NODE_STATE_ROOT")
		if root == "" {
			if dir, err := os.UserConfigDir(); err == nil {
				root = filepath.Join(dir, "FlashMusic", "node")
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		a.nodeService = &nodeServicePanel{
			exe: os.Getenv("FLASHMUSIC_NODE_AGENT_EXE"), root: root, ctx: ctx, cancel: cancel,
		}
	}
	return a.nodeService
}

func (a *app) closeNodeService() {
	p := a.nodeService
	if p == nil {
		return
	}
	a.nodeService = nil
	p.password = ""
	p.cancel()
	if p.controller != nil {
		p.controller.Close()
	}
}

func (a *app) nodeCenterWindowView(c *ui.Context) {
	a.pal = paletteFor(c.Theme())
	ui.Scroll(c.Key("node-window")).Fill().Background(a.pal.bg).Padding(24).Children(func() {
		a.nodeServiceView(c)
	})
}

func (a *app) nodeServiceView(c *ui.Context) {
	p := a.getNodeService()
	status := nodesession.Status{Stage: "IDLE"}
	if p.controller != nil && p.agentExe == strings.TrimSpace(p.exe) && p.agentDir == strings.TrimSpace(p.root) {
		status = p.controller.Status()
		if status.Stage == "SHARING" || status.Error == "NODE_RUNTIME_OBSERVATION_EXPIRED" || p.busy != "" {
			// Host exit, revocation and lease renewal happen off the UI thread.
			c.After(time.Second)
		}
	}
	a.drawNodeService(c, p, status)
}

func (a *app) drawNodeService(c *ui.Context, p *nodeServicePanel, status nodesession.Status) {
	pal := a.pal
	sharing := status.Stage == "SHARING"
	submitted := nodeApplicationSubmitted(status)
	disabled := p.busy != "" || !nodesession.Available
	ui.Column(c.Key("node-service")).Gap(14).Children(func() {
		ui.Column(c).Gap(5).Children(func() {
			ui.Text(c, "节点服务").FontSize(24).FontWeight(700).TextColor(pal.text)
			ui.Text(c, "首次使用请预检并提交申请，等待云端管理员审核。已有绑定可直接检查审核并启动。").FontSize(13).TextColor(pal.muted)
		})
		ui.Column(c.Key("node-config")).Padding(16).Gap(8).Radius(12).Background(pal.card).Border(1, pal.hairline).Children(func() {
			field := func(caption, label, placeholder string, value *string, password, disabled bool) {
				ui.Row(c.Key(label)).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Text(c, caption).Width(78).FontSize(13).TextColor(pal.text)
					input := ui.TextInput(c.Key("input"), value).Grow(1).MinWidth(0).Height(33).
						Label(label).Placeholder(placeholder).Disabled(disabled)
					if password {
						input.Password()
					}
					input.OnChange(func() { p.message = "" })
				})
			}
			field("Agent 程序", "Agent 可执行文件", "FlashMateNodeAgent.exe 的绝对路径", &p.exe, false, disabled || sharing)
			field("状态目录", "节点状态目录", "保存节点绑定的绝对路径", &p.root, false, disabled || sharing)
			field("账号", "节点账号", "首次申请使用的节点账号", &p.username, false, disabled || submitted)
			field("密码", "节点密码", "节点账号密码", &p.password, true, disabled || submitted)
			ui.Row(c.Key("actions")).Wrap().Gap(8).Margin(6, 0, 0, 0).Children(func() {
				ui.Button(c.Key("apply"), "预检并提交").Disabled(disabled || submitted).
					OnClick(func() { a.runNodeAction("apply") })
				ui.PrimaryButton(c.Key("start"), "检查审核并启动").Disabled(disabled || sharing).
					OnClick(func() { a.runNodeAction("start") })
				ui.Button(c.Key("stop"), "停止节点").Disabled(disabled || !sharing).
					OnClick(func() { a.runNodeAction("stop") })
			})
		})
		ui.Column(c.Key("node-result")).Padding(16).Gap(5).Radius(12).Border(1, pal.hairline).Children(func() {
			ui.Text(c, "节点状态").FontSize(15).FontWeight(700).TextColor(pal.text)
			ui.Text(c, nodeStageText(status)).FontSize(14).FontWeight(600).TextColor(pal.text)
			for _, item := range []struct{ label, value string }{
				{"节点 ID", status.NodeID}, {"申请 ID", status.ApplicationID},
				{"会话 ID", status.SessionID}, {"租约 ID", status.LeaseID},
			} {
				if item.value != "" {
					ui.Text(c, item.label+"  "+item.value).FontSize(12).TextColor(pal.muted).Selectable()
				}
			}
			message := p.busy
			if message == "" {
				message = p.message
				if message == "" {
					message = status.Error
				}
			}
			if message != "" {
				ui.Text(c, message).TextColor(pal.text).FontSize(13).Selectable()
			}
			if !nodesession.Available {
				ui.Text(c, "本构建未启用节点 SDK。节点操作需要启用该 SDK 的 Windows x64 本地构建。").TextColor(pal.muted).FontSize(12)
			}
		})
	})
}

func nodeApplicationSubmitted(s nodesession.Status) bool {
	switch s.Stage {
	case "SUBMITTED", "PROBING", "QUALIFIED", "WAITLIST", "PENDING_REVIEW", "APPROVED", "SHARING":
		return true
	}
	return false
}

func nodeStageText(s nodesession.Status) string {
	switch s.Stage {
	case "", "IDLE":
		return "尚未连接 Agent"
	case "DRAFT":
		return "申请草稿"
	case "SUBMITTED", "PENDING_REVIEW", "UNDER_REVIEW":
		return "已提交，等待云端审核 · " + s.Stage
	case "APPROVED":
		return "审核已通过 · APPROVED"
	case "SHARING":
		if s.SessionID == "" || s.LeaseID == "" {
			return "未确认共享会话与租约"
		}
		return "正在共享 · SHARING"
	case "DISCONNECTED":
		return "连接已断开 · DISCONNECTED"
	case "ERROR":
		return "节点操作失败 · ERROR"
	default:
		return s.Stage
	}
}

func (a *app) runNodeAction(action string) {
	p := a.getNodeService()
	if p.busy != "" {
		return
	}
	exe, root := strings.TrimSpace(p.exe), strings.TrimSpace(p.root)
	switch {
	case !filepath.IsAbs(exe):
		p.message = "请填写 Agent 可执行文件的绝对路径。"
		return
	case !filepath.IsAbs(root):
		p.message = "请填写绝对路径的节点状态目录。"
		return
	case action == "apply" && (strings.TrimSpace(p.username) == "" || p.password == ""):
		p.message = "请填写节点账号和密码。"
		return
	}
	var previous *nodesession.Controller
	if p.controller == nil || exe != p.agentExe || root != p.agentDir {
		previous = p.controller
		p.controller = nodesession.New(exe, root)
		p.agentExe, p.agentDir = exe, root
	}
	ctrl := p.controller
	p.message = ""
	var run func(context.Context) error
	switch action {
	case "apply":
		username, password := strings.TrimSpace(p.username), p.password
		p.busy = "正在预检并提交申请…"
		run = func(ctx context.Context) error { return ctrl.Apply(ctx, username, password) }
	case "start":
		p.busy = "正在读取云端审核结果并尝试启动…"
		run = ctrl.Start
	case "stop":
		p.busy = "正在停止节点…"
		run = ctrl.Stop
	}
	p.password = ""
	go func() {
		if previous != nil {
			previous.Close()
		}
		err := run(p.ctx)
		a.post(func() {
			if a.nodeService != p {
				return
			}
			p.busy = ""
			if err != nil {
				p.message = err.Error()
			}
		})
	}()
}
