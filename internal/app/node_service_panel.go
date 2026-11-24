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
	a := &app{settings: loadSettings()}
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
	workload           string
	username, password string
	agentExe, agentDir string
	controller         *nodesession.Controller
	ctx                context.Context
	cancel             context.CancelFunc
	busy, message      string
	environment        nodesession.EnvironmentReport
	environmentError   string
	trialDir           string
	trialMessage       string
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
		exe := strings.TrimSpace(os.Getenv("FLASHMUSIC_NODE_AGENT_EXE"))
		if exe == "" {
			exe = strings.TrimSpace(a.settings.EdgeNodeCustomPath)
		}
		a.nodeService = &nodeServicePanel{
			exe: exe, root: root, workload: nodesession.SegmentCache, ctx: ctx, cancel: cancel,
			trialDir: strings.TrimSpace(os.Getenv("FLASHMUSIC_RTC_TRIAL_DIR")),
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
	ui.Scroll(c.Key("node-window")).Fill().Background(a.pal.bg).Padding(24).Gap(14).Children(func() {
		a.nodeCenterContent(c, true)
	})
}

func (a *app) nodeServiceView(c *ui.Context) {
	p := a.getNodeService()
	status := nodesession.Status{Stage: "IDLE"}
	if p.controller != nil && p.agentExe == strings.TrimSpace(p.exe) && p.agentDir == strings.TrimSpace(p.root) {
		status = p.controller.Status()
		if status.Stage == "SHARING" || status.Eligibility == "ELIGIBLE" || status.Eligibility == "INELIGIBLE" || p.busy != "" {
			// Host exit, revocation and lease renewal happen off the UI thread.
			c.After(time.Second)
		}
	}
	a.drawNodeService(c, p, status)
}

func (a *app) drawNodeService(c *ui.Context, p *nodeServicePanel, status nodesession.Status) {
	pal := a.pal
	sharing := status.Stage == "SHARING"
	media := p.workload == nodesession.LiveKit
	submitted := nodeApplicationSubmitted(status)
	disabled := p.busy != "" || !nodesession.Available
	ui.Column(c.Key("node-service")).Gap(14).Children(func() {
		ui.Column(c).Gap(5).Children(func() {
			ui.Text(c, "节点服务").FontSize(24).FontWeight(700).TextColor(pal.text)
			ui.Text(c, "首次使用请选择业务并提交申请。已有绑定请使用原状态目录，读取云端审核结果。").FontSize(13).TextColor(pal.muted)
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
			ui.Row(c.Key("workload")).Wrap().AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Text(c, "申请业务").Width(78).FontSize(13).TextColor(pal.text)
				for _, choice := range []struct{ id, label string }{{nodesession.SegmentCache, "分片缓存"}, {nodesession.LiveKit, "实时媒体"}} {
					if ui.Radio(c.Key(choice.id), &p.workload, choice.id, choice.label).Disabled(disabled || sharing).Changed() {
						p.message = ""
					}
				}
			})
			if media {
				ui.Text(c, "读取云端判定会请求 ICE_P2P / UDP_ICE 探测；审核通过后可点击「检查审核并启动」加入节点池。").FontSize(12).TextColor(pal.muted)
			}
			field("账号", "节点账号", "首次申请使用的节点账号", &p.username, false, disabled || submitted)
			field("密码", "节点密码", "节点账号密码", &p.password, true, disabled || submitted)
			ui.Row(c.Key("actions")).Wrap().Gap(8).Margin(6, 0, 0, 0).Children(func() {
				ui.Button(c.Key("apply"), "预检并提交").Disabled(disabled || submitted).
					OnClick(func() { a.runNodeAction("apply") })
				if media {
					ui.PrimaryButton(c.Key("media-check"), "读取云端判定").Disabled(disabled).
						OnClick(func() { a.runNodeAction("media-check") })
				}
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
				{"本次请求业务", status.Workload}, {"云端申请业务", status.Capabilities}, {"该申请的云端准入状态", status.AdmissionState},
				{"节点 ID", status.NodeID}, {"申请 ID", status.ApplicationID},
				{"连通模式", status.Mode}, {"传输", status.Transport}, {"连通证据 ID", status.ProofID}, {"能力档案 ID", status.ProfileID},
				{"会话 ID", status.SessionID}, {"租约 ID", status.LeaseID},
			} {
				if item.value != "" {
					ui.Text(c, item.label+"  "+item.value).FontSize(12).TextColor(pal.muted).Selectable()
				}
			}
			switch status.Eligibility {
			case "INELIGIBLE":
				ui.Text(c, "最近一次云端判定：实时媒体能力未达标").FontSize(13).TextColor(pal.text)
			case "ELIGIBLE":
				ui.Text(c, "最近一次云端判定：实时媒体能力达标，尚无房间租约").FontSize(13).TextColor(pal.text)
			case "EXPIRED":
				ui.Text(c, "上次云端能力判定已过期，请重新读取。").FontSize(13).TextColor(pal.muted)
			}
			if status.Reasons != "" {
				ui.Text(c, "云端原因  "+status.Reasons).FontSize(12).TextColor(pal.muted).Selectable()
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
	case "WORKLOAD_MISMATCH":
		return "当前绑定与所选业务不一致"
	case "SHARING":
		if s.SessionID == "" || s.LeaseID == "" {
			return "未确认共享会话与租约"
		}
		switch s.RuntimeState {
		case "WAITING":
			return "待接单 · WAITING"
		case "RUNNING":
			return "正在执行 · RUNNING"
		}
		return "共享会话已确认 · SHARING"
	case "DISCONNECTED":
		switch s.Error {
		case "NODE_RUNTIME_LEASE_EXPIRED":
			return "共享租约已过期"
		case "NODE_RUNTIME_OBSERVATION_EXPIRED":
			return "节点运行状态已过期"
		}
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
	reject := func(message string) {
		if action == "environment" {
			p.environmentError = message
		} else {
			p.message = message
		}
	}
	switch {
	case !filepath.IsAbs(exe):
		reject("请填写 Agent 可执行文件的绝对路径。")
		return
	case !filepath.IsAbs(root):
		reject("请填写绝对路径的节点状态目录。")
		return
	case action == "apply" && (strings.TrimSpace(p.username) == "" || p.password == ""):
		reject("请填写节点账号和密码。")
		return
	}
	var previous *nodesession.Controller
	if p.controller == nil || exe != p.agentExe || root != p.agentDir {
		previous = p.controller
		p.controller = nodesession.New(exe, root)
		p.agentExe, p.agentDir = exe, root
		p.environment = nodesession.EnvironmentReport{}
		p.environmentError = ""
	}
	ctrl := p.controller
	p.message = ""
	var run func(context.Context) error
	var environment nodesession.EnvironmentReport
	switch action {
	case "apply":
		username, password, workload := strings.TrimSpace(p.username), p.password, p.workload
		p.busy = "正在预检并提交申请…"
		run = func(ctx context.Context) error { return ctrl.ApplyFor(ctx, username, password, workload) }
	case "media-check":
		p.busy = "正在读取云端实时媒体判定…"
		run = ctrl.CheckLiveKit
	case "start":
		workload := p.workload
		p.busy = "正在读取云端审核结果并尝试启动…"
		run = func(ctx context.Context) error { return ctrl.StartFor(ctx, workload) }
	case "stop":
		p.busy = "正在停止节点…"
		run = ctrl.Stop
	case "environment":
		p.busy = "正在读取 Agent 环境检测…"
		p.environmentError = ""
		run = func(ctx context.Context) error {
			var err error
			environment, err = ctrl.InspectEnvironment(ctx)
			return err
		}
	}
	if action != "environment" {
		p.password = ""
	}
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
			if action == "environment" {
				p.environment = environment
				if err != nil {
					p.environmentError = err.Error()
				}
				return
			}
			if err != nil {
				p.message = err.Error()
			}
		})
	}()
}
