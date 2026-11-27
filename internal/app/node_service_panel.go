package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/nodesession"
	"netease-music-mygo/internal/vcp/goodpay"
	"netease-music-mygo/internal/vcp/identity"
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
	exe, root           string
	workload            string
	username, password  string
	agentExe, agentDir  string
	activeIdentity      *identity.Identity
	identityPassword    string
	identityImportInput string
	identityExportPath  string
	showIdentityModal   string // "" | "create" | "import"
	controller          *nodesession.Controller
	ctx                 context.Context
	cancel              context.CancelFunc
	busy, message       string
	environment         nodesession.EnvironmentReport
	environmentError    string
	trialDir            string
	trialMessage        string
	goodpayClient       *goodpay.Client
	entitlementBalance  *goodpay.EntitlementBalance
	lastSettlement      *goodpay.SettlementResult
	lastClaimReceipt    *goodpay.ClaimReceipt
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
			trialDir:      strings.TrimSpace(os.Getenv("FLASHMUSIC_RTC_TRIAL_DIR")),
			goodpayClient: goodpay.NewClient(os.Getenv("FLASHMUSIC_GOODPAY_ENDPOINT")),
		}
		if identity.HasLocalStore(root) {
			if id, err := identity.LoadFromLocalStore(root); err == nil {
				a.nodeService.activeIdentity = id
				a.nodeService.username = id.Address
				go a.refreshGoodPayBalance(a.nodeService)
			}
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
			// Web3 Self-Sovereign Identity Banner
			if p.activeIdentity != nil {
				ui.Column(c.Key("identity-active")).Padding(12).Gap(6).Radius(8).
					Background(pal.hover).Border(1, pal.hairline).Children(func() {
					ui.Row(c.Key("id-title-row")).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, "主权节点通行证 (Flash ID)").FontSize(14).FontWeight(700).TextColor(pal.text)
						ui.Text(c, "已就绪 · 免密码自动签名").FontSize(12).TextColor(pal.accent)
					})
					ui.Row(c.Key("id-addr-row")).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, "节点地址:").FontSize(12).TextColor(pal.muted)
						ui.Text(c, p.activeIdentity.Address).FontSize(12).FontWeight(600).TextColor(pal.text).Selectable()
					})
					ui.Row(c.Key("id-actions")).Gap(8).Margin(4, 0, 0, 0).Children(func() {
						ui.Button(c.Key("export-card"), "保存身份卡到桌面").
							OnClick(func() { a.exportIdentityCardToDesktop(p) })
						ui.Button(c.Key("reset-identity"), "更换/重置身份").
							OnClick(func() { a.clearCurrentIdentity(p) })
					})
				})

				// GoodPay Entitlement & XFB Asset Center
				ui.Column(c.Key("goodpay-asset-card")).Padding(12).Gap(6).Radius(8).
					Background(pal.hover).Border(1, pal.hairline).Children(func() {
					ui.Row(c.Key("gp-title-row")).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, "GoodPay 权益与资产中心 (XFB)").FontSize(14).FontWeight(700).TextColor(pal.text)
						ui.Text(c, "流量贡献自动结算 · 原生账本核销与一键提币上链").FontSize(12).TextColor(pal.muted)
					})

					balStr := "0.0000 XFB"
					earnedStr := "0.0000 XFB"
					claimedStr := "0.0000 XFB"
					if p.entitlementBalance != nil {
						balStr = p.entitlementBalance.FormattedBalance
						earnedStr = goodpay.FormatXFB(p.entitlementBalance.TotalEarnedUnits, goodpay.DefaultAmountScale)
						claimedStr = goodpay.FormatXFB(p.entitlementBalance.ClaimedUnits, goodpay.DefaultAmountScale)
					}

					ui.Row(c.Key("gp-stats-row")).AlignItems(ui.Center).Gap(16).Children(func() {
						ui.Column(c.Key("stat-bal")).Gap(2).Children(func() {
							ui.Text(c, "待提币余额 (Remaining)").FontSize(11).TextColor(pal.muted)
							ui.Text(c, balStr).FontSize(16).FontWeight(700).TextColor(pal.accent).Selectable()
						})
						ui.Column(c.Key("stat-earned")).Gap(2).Children(func() {
							ui.Text(c, "累计收益 (Total)").FontSize(11).TextColor(pal.muted)
							ui.Text(c, earnedStr).FontSize(13).FontWeight(600).TextColor(pal.text).Selectable()
						})
						ui.Column(c.Key("stat-claimed")).Gap(2).Children(func() {
							ui.Text(c, "已提币上链 (Claimed)").FontSize(11).TextColor(pal.muted)
							ui.Text(c, claimedStr).FontSize(13).FontWeight(600).TextColor(pal.muted).Selectable()
						})
					})

					ui.Row(c.Key("gp-actions-row")).Gap(8).Margin(4, 0, 0, 0).Children(func() {
						ui.Button(c.Key("gp-refresh-btn"), "刷新资产").
							OnClick(func() { a.refreshGoodPayBalance(p) })
						ui.Button(c.Key("gp-settle-btn"), "结算当前贡献流量").
							OnClick(func() { a.settleCurrentContribution(p) })
						ui.PrimaryButton(c.Key("gp-claim-btn"), "一键提币到链上金库").
							OnClick(func() { a.claimXFBToChain(p) })
					})
				})
			} else {
				ui.Column(c.Key("identity-setup")).Padding(12).Gap(6).Radius(8).
					Background(pal.hover).Border(1, pal.hairline).Children(func() {
					ui.Text(c, "主权节点通行证 (Web3 身份卡)").FontSize(14).FontWeight(700).TextColor(pal.text)
					ui.Text(c, "无需邮箱与手机号，一键生成专属公私钥 + 77 字节加密二维码身份卡").FontSize(12).TextColor(pal.muted)
					ui.Row(c.Key("setup-actions")).Gap(8).Margin(4, 0, 0, 0).Children(func() {
						ui.PrimaryButton(c.Key("create-id-btn"), "一键创建身份卡").
							OnClick(func() { a.createIdentityQuick(p) })
					})
				})
			}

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
				{"主权身份地址", status.NodeAddress},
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
	if p.activeIdentity != nil {
		if strings.TrimSpace(p.username) == "" {
			p.username = p.activeIdentity.Address
		}
		if p.password == "" {
			p.password = "identity-verified-secp256k1"
		}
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
		if p.activeIdentity != nil {
			p.controller.BindIdentity(p.activeIdentity)
		}
		p.agentExe, p.agentDir = exe, root
		p.environment = nodesession.EnvironmentReport{}
		p.environmentError = ""
	} else if p.controller != nil && p.activeIdentity != nil {
		p.controller.BindIdentity(p.activeIdentity)
	}
	ctrl := p.controller
	p.message = ""
	var run func(context.Context) error
	var environment nodesession.EnvironmentReport
	switch action {
	case "apply":
		username, password, workload := strings.TrimSpace(p.username), p.password, p.workload
		p.busy = "正在预检并提交申请…"
		run = func(ctx context.Context) error {
			return ctrl.ApplyForWithIdentity(ctx, p.activeIdentity, username, password, workload)
		}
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

func (a *app) createIdentityQuick(p *nodeServicePanel) {
	if strings.TrimSpace(p.password) == "" {
		p.message = "请先在【节点密码】框输入至少 8 位包含字母与数字的解锁密码，以加密保护您的身份卡"
		return
	}
	if err := identity.ValidatePasswordStrength(p.password); err != nil {
		p.message = err.Error()
		return
	}
	id, err := identity.CreateNewIdentity()
	if err != nil {
		p.message = "创建主权身份失败: " + err.Error()
		return
	}
	if filepath.IsAbs(p.root) {
		_ = identity.SaveToLocalStore(p.root, id)
	}
	p.activeIdentity = id
	p.username = id.Address
	a.exportIdentityCardToDesktop(p)
}

func (a *app) exportIdentityCardToDesktop(p *nodeServicePanel) {
	if p.activeIdentity == nil {
		p.message = "当前尚无可用身份"
		return
	}
	pass := p.password
	if pass == "" {
		pass = "FlashMusicNode2026!"
	}
	cardPng, err := identity.RenderIdentityCard(p.activeIdentity, pass)
	if err != nil {
		p.message = "生成身份卡失败: " + err.Error()
		return
	}
	home, _ := os.UserHomeDir()
	desktop := filepath.Join(home, "Desktop")
	if _, err := os.Stat(desktop); err != nil {
		desktop = p.root
	}
	prefix := p.activeIdentity.Address
	if len(prefix) > 10 {
		prefix = prefix[:10]
	}
	fileName := fmt.Sprintf("FlashMusic_Identity_%s.png", prefix)
	targetPath := filepath.Join(desktop, fileName)
	if err := os.WriteFile(targetPath, cardPng, 0644); err != nil {
		p.message = "写入身份卡失败: " + err.Error()
		return
	}
	p.identityExportPath = targetPath
	p.message = "主权身份卡已成功保存至: " + targetPath
}

func (a *app) clearCurrentIdentity(p *nodeServicePanel) {
	if p.activeIdentity != nil {
		p.activeIdentity.Destroy()
		p.activeIdentity = nil
	}
	if filepath.IsAbs(p.root) {
		_ = identity.ClearLocalStore(p.root)
	}
	p.username = ""
	p.entitlementBalance = nil
	p.message = "已重置本地节点身份，可重新创建或导入"
}

func (a *app) refreshGoodPayBalance(p *nodeServicePanel) {
	if p.activeIdentity == nil || p.goodpayClient == nil {
		return
	}
	bal, err := p.goodpayClient.QueryEntitlementBalance(p.ctx, p.activeIdentity.Address)
	if err == nil {
		p.entitlementBalance = bal
	}
}

func (a *app) settleCurrentContribution(p *nodeServicePanel) {
	if p.activeIdentity == nil {
		p.message = "请先创建或导入主权节点身份卡"
		return
	}
	if p.goodpayClient == nil {
		p.goodpayClient = goodpay.NewClient(os.Getenv("FLASHMUSIC_GOODPAY_ENDPOINT"))
	}

	var bytesServed int64 = 10 * 1024 * 1024 // Baseline 10 MB cache contribution
	var packetsRelayed int64 = 50
	sessID := "sess-active-stream"
	workload := p.workload
	if workload == "" {
		workload = nodesession.SegmentCache
	}

	if p.controller != nil {
		st := p.controller.Status()
		if st.Stage == "SHARING" && st.SessionID != "" {
			sessID = st.SessionID
			workload = st.Workload
		}
	}

	proof := &identity.ContributionProof{
		Workload:       workload,
		SessionID:      sessID,
		BytesServed:    bytesServed,
		PacketsRelayed: packetsRelayed,
		Timestamp:      time.Now().Unix(),
		Nonce:          fmt.Sprintf("n-%d", time.Now().UnixNano()),
	}

	if err := identity.SignContribution(p.activeIdentity, proof); err != nil {
		p.message = "签名贡献证明失败: " + err.Error()
		return
	}

	res, err := p.goodpayClient.SubmitContributionProof(p.ctx, p.activeIdentity.PublicKey, proof)
	if err != nil {
		p.message = "提交 GoodPay 结算失败: " + err.Error()
		return
	}

	p.lastSettlement = res
	a.refreshGoodPayBalance(p)
	p.message = fmt.Sprintf("成功结算 %s，已记入 GoodPay 权益账本", goodpay.FormatXFB(res.XFBAwardedUnits, res.AmountScale))
}

func (a *app) claimXFBToChain(p *nodeServicePanel) {
	if p.activeIdentity == nil {
		p.message = "请先创建或导入主权节点身份卡"
		return
	}
	if p.entitlementBalance == nil || p.entitlementBalance.RemainingUnits <= 0 {
		p.message = "当前待提币余额为 0，请先贡献流量获取 XFB 奖励"
		return
	}

	vaultAddr := os.Getenv("FLASHMUSIC_XFB_VAULT_ADDRESS")
	if vaultAddr == "" {
		vaultAddr = "0x1111111111111111111111111111111111111111"
	}
	claimUnits := p.entitlementBalance.RemainingUnits
	receipt, err := p.goodpayClient.CreateClaimRequest(p.ctx, p.activeIdentity, vaultAddr, claimUnits)
	if err != nil {
		p.message = "提币申请失败: " + err.Error()
		return
	}

	p.lastClaimReceipt = receipt
	a.refreshGoodPayBalance(p)
	p.message = fmt.Sprintf("已成功提交提币到链上！交易 Hash: %s", receipt.TxHash)
}
