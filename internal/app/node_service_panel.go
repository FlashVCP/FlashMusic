package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/nodesession"
	"netease-music-mygo/internal/vcp"
	"netease-music-mygo/internal/vcp/goodpay"
	"netease-music-mygo/internal/vcp/identity"
)

// RunNodeCenter opens only the local node controls. Starting the music shell
// would also initialize its player, catalogue, updater and online services.
func RunNodeCenter() error {
	a := &app{settings: loadSettings()}
	mygo.App.WhenReady(func() {
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title: "FlashMusic · 节点服务", Width: 880, Height: 680,
			MinWidth: 620, MinHeight: 520, Content: ui.View(a.nodeCenterWindowView),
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

	// 0 门槛主权身份卡向导弹窗状态
	identityModalOpen bool   // 弹窗开关
	identityModalStep int    // 0: 设置密码向导, 1: 生成成功预览
	modalPassword     string // 输入的解锁密码
	modalConfirmPass  string // 确认输入的密码
	modalError        string // 弹窗内部错误提示
	modalBusy         bool   // 生成中状态

	// 备份私钥 / 助记词弹窗状态
	backupModalOpen  bool
	backupVerifyPass string
	backupVerified   bool
	backupError      string

	// 导入身份卡弹窗状态
	importModalOpen bool
	importMode      int // 0: 身份卡 PNG 图片导入, 1: 12 助记词/私钥导入
	importCardPath  string
	importPassword  string
	importRawInput  string
	importError     string

	// 更换身份确认弹窗状态
	switchConfirmOpen bool

	// 原生 Web3 节点共享状态（打通免 Agent 依赖的原生贡献）
	web3NodeSharing   bool
	web3NodeSessionID string
	web3StartedAt     time.Time
	heartbeatCancel   context.CancelFunc
	natProbeFn        func(endpoint string) STUNProbeResult
	lastNatProbe      *STUNProbeResult
	lastUploadSpeed   *UploadSpeedResult
	todayBilling      *nodeTodayBilling
	speedtestRunning  bool
	speedtestMu       sync.Mutex
	lkKey             string
	lkSecret          string
	lkPort            int
	edgeStorage       *edgeStorageServer
	tunnelStarted     bool
	daemonCtx         context.Context

	// 高级设置折叠
	showAdvancedConfig bool

	controller         *nodesession.Controller
	ctx                context.Context
	cancel             context.CancelFunc
	busy, message      string
	environment        nodesession.EnvironmentReport
	environmentError   string
	trialDir           string
	trialMessage       string
	goodpayClient      *goodpay.Client
	entitlementBalance *goodpay.EntitlementBalance
	lastSettlement     *goodpay.SettlementResult
	lastClaimReceipt   *goodpay.ClaimReceipt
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
		if exe == "" {
			exe = findEmbeddedNodeAgentExe()
		}
		a.nodeService = &nodeServicePanel{
			exe: exe, root: root, workload: nodesession.SegmentCache, ctx: ctx, cancel: cancel,
			trialDir:           strings.TrimSpace(os.Getenv("FLASHMUSIC_RTC_TRIAL_DIR")),
			goodpayClient:      goodpay.NewClient(resolveGoodPayEndpoint()),
			showAdvancedConfig: false,
		}
		if a.settings.NodeLastUploadMbps > 0 && a.settings.NodeLastSpeedtestAt > 0 {
			grade, advice := classifyUploadMbps(a.settings.NodeLastUploadMbps)
			a.nodeService.lastUploadSpeed = &UploadSpeedResult{
				UploadMbps: a.settings.NodeLastUploadMbps,
				Grade:      grade,
				Advice:     advice,
				PublicIP:   strings.TrimSpace(a.settings.NodeLastSpeedtestIP),
				MeasuredAt: time.Unix(a.settings.NodeLastSpeedtestAt, 0),
			}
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
	a.stopNodeHeartbeatDaemon(p)
	a.nodeService = nil
	p.password = ""
	p.web3NodeSharing = false
	p.cancel()
	if p.controller != nil {
		p.controller.Close()
	}
}

func (a *app) nodeCenterWindowView(c *ui.Context) {
	a.pal = paletteFor(c.Theme())
	ui.Scroll(c.Key("node-window")).Fill().Background(a.pal.bg).Padding(24).Gap(16).Children(func() {
		a.nodeCenterContent(c, true)
	})
}

func (a *app) nodeServiceView(c *ui.Context) {
	p := a.getNodeService()
	status := nodesession.Status{Stage: "IDLE"}
	if p.web3NodeSharing && p.activeIdentity != nil {
		status = nodesession.Status{
			Stage:        "SHARING",
			RuntimeState: "RUNNING",
			NodeAddress:  p.activeIdentity.Address,
			NodeID:       "web3-node-" + p.activeIdentity.Address[2:10],
			SessionID:    p.web3NodeSessionID,
			LeaseID:      "lease-" + p.web3NodeSessionID,
			Workload:     p.workload,
			Mode:         "P2P_MESH",
			Transport:    "flashvcp-web3",
		}
		c.After(time.Second)
	} else if p.controller != nil && p.agentExe == strings.TrimSpace(p.exe) && p.agentDir == strings.TrimSpace(p.root) {
		status = p.controller.Status()
		if status.Stage == "SHARING" || status.Eligibility == "ELIGIBLE" || status.Eligibility == "INELIGIBLE" || p.busy != "" {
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
	disabled := p.busy != "" || (!nodesession.Available && p.activeIdentity == nil)

	ui.Column(c.Key("node-service")).Gap(14).Children(func() {
		// 1. 顶部 Header 栏与现代大厂药丸分栏
		ui.Row(c.Key("ns-header")).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, "节点服务").FontSize(22).FontWeight(800).TextColor(pal.text)
					ui.Box(c).Padding(2, 7, 2, 7).Radius(6).Background(pal.hover).Border(1, pal.hairline).Children(func() {
						ui.Text(c, "v0.2.0 DePIN").FontSize(12).FontWeight(600).TextColor(pal.accent)
					})
				})
				ui.Text(c, "去中心化主权节点驾驶舱 · 流量贡献实时结算与资产上链中枢").FontSize(12).TextColor(pal.muted)
			})
			ui.Spacer(c)

			// 顶部大厂药丸导航胶囊 (SaaS Pill Navigation)
			ui.Row(c.Key("top-nav-pills")).Padding(3, 4, 3, 4).Radius(20).Background(pal.hover).Border(1, pal.hairline).Gap(4).Children(func() {
				pillBtn := func(label string, active bool) {
					bg := ui.RGBA(0, 0, 0, 0)
					txtCol := pal.muted
					if active {
						bg = pal.card
						txtCol = pal.text
					}
					ui.Box(c).Padding(5, 12, 5, 12).Radius(16).Background(bg).Children(func() {
						ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(txtCol)
					})
				}
				pillBtn("节点总览", true)
				pillBtn("主权身份", false)
				pillBtn("GoodPay 账本", false)
				pillBtn("调度诊断", false)
			})

			ui.Spacer(c).Width(12)

			// 高级配置切换按钮
			advBtn := ui.ButtonBase(c.Key("toggle-adv-cfg-btn")).Padding(6, 12, 6, 12).Radius(8).
				Background(pal.hover).Border(1, pal.hairline).Label("高级配置")
			advBtn.Children(func() {
				label := "⚙️ 高级配置"
				if p.showAdvancedConfig {
					label = "收起配置 ˄"
				}
				ui.Text(c, label).FontSize(12).TextColor(pal.text)
			})
			if advBtn.Clicked() {
				p.showAdvancedConfig = !p.showAdvancedConfig
			}
		})

		// 2. 高级配置折叠抽屉（置顶展开，避免超出可视窗口）
		if p.showAdvancedConfig {
			ui.Column(c.Key("node-config")).Padding(18).Gap(12).Radius(16).Background(pal.card).Border(1, pal.hairline).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "高级运行参数配置").FontSize(15).FontWeight(700).TextColor(pal.text)
					ui.Spacer(c)
					ui.Row(c).Gap(8).Children(func() {
						ui.Button(c.Key("adv-apply"), "预检并提交").Disabled(disabled || submitted).
							OnClick(func() { a.runNodeAction("apply") })
						if media {
							ui.Button(c.Key("adv-media-check"), "读取云端判定").Disabled(disabled).
								OnClick(func() { a.runNodeAction("media-check") })
						}
						ui.PrimaryButton(c.Key("adv-start"), "检查审核并启动").Disabled(disabled || sharing).
							OnClick(func() { a.runNodeAction("start") })
					})
				})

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
				ui.Box(c.Key("dual-engine-badge")).Background(pal.hover).Radius(10).Padding(10, 14, 10, 14).Children(func() {
					ui.Column(c).Gap(6).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Text(c, "业务供给能力").FontSize(12.5).FontWeight(600).TextColor(pal.text)
							ui.Box(c).Background(ui.RGBA(16, 185, 129, 25)).Radius(4).Padding(2, 6, 2, 6).Children(func() {
								ui.Text(c, "双擎自适应模式").FontSize(12).TextColor(ui.RGBA(5, 150, 105, 255)).FontWeight(600)
							})
						})
						ui.Row(c).Wrap().Gap(14).Children(func() {
							if ui.Button(c.Key("sel-cache"), "分片缓存").Radius(6).Padding(3, 8, 3, 8).
								Background(func() ui.Color {
									if p.workload == nodesession.SegmentCache {
										return ui.RGBA(16, 185, 129, 30)
									}
									return ui.RGBA(0, 0, 0, 0)
								}()).Clicked() {
								p.workload = nodesession.SegmentCache
								p.message = ""
							}

							if ui.Button(c.Key("sel-media"), "实时媒体").Radius(6).Padding(3, 8, 3, 8).
								Background(func() ui.Color {
									if p.workload == nodesession.LiveKit {
										return ui.RGBA(147, 51, 234, 30)
									}
									return ui.RGBA(0, 0, 0, 0)
								}()).Clicked() {
								p.workload = nodesession.LiveKit
								p.message = ""
							}
						})
						ui.Text(c, "系统默认全开双重业务：基础环境跑满分片缓存；若网络 NAT 穿透良好自动叠加实时媒体中继，获得双重收益。").
							FontSize(12).TextColor(pal.muted)
					})
				})
				if media {
					ui.Text(c, "读取云端判定会请求 ICE_P2P / UDP_ICE 探测；审核通过后可点击「检查审核并启动」加入节点池。").FontSize(12).TextColor(pal.muted)
				}
				field("账号", "节点账号", "首次申请使用的节点账号", &p.username, false, disabled || submitted)
				field("密码", "节点密码", "节点账号密码", &p.password, true, disabled || submitted)
			})
		}

		// 3. 大厂多卡片网格驾驶舱布局 (现代 Clean SaaS 卡片系统)
		ui.Row(c.Key("ns-main-row")).Gap(14).AlignItems(ui.Start).Children(func() {
			// ================== 卡片 1：主权节点通行证 (Flash ID 卡片) ==================
			ui.Column(c.Key("ns-left-col")).Width(380).Gap(12).Children(func() {
				if p.activeIdentity == nil {
					// 未创建身份：大厂空态引导卡
					ui.Box(c.Key("id-unready-card")).Radius(16).Background(pal.card).
						Border(1, pal.hairline).Padding(24, 22, 24, 22).Children(func() {
						ui.Column(c).Gap(12).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Size(52, 52).Radius(16).Background(pal.hover).Center().Children(func() {
								ui.Icon(c, iconNetwork).Size(28, 28).TextColor(pal.accent)
							})
							ui.Text(c, "主权节点通行证 (Web3 身份卡)").FontSize(16).FontWeight(700).TextColor(pal.text)
							ui.Text(c, "无需邮箱与手机号，一键生成专属公私钥 + 77 字节加密二维码身份卡").
								FontSize(12).TextColor(pal.muted).LineHeight(1.5)
							ui.Row(c).Gap(10).Margin(4, 0, 0, 0).Children(func() {
								ui.PrimaryButton(c.Key("create-id-btn"), "一键创建身份卡").
									OnClick(func() { a.openCreateIdentityModal(p) })
								ui.Button(c.Key("import-id-btn"), "导入已有身份").
									OnClick(func() { a.openImportModal(p) })
							})
						})
					})
				} else {
					// 已就绪：100% 对齐截图风格的高级 SaaS 数字卡片
					ui.Box(c.Key("id-digital-card")).Radius(16).Background(pal.card).
						Border(1, pal.hairline).Padding(16, 18, 16, 18).Children(func() {
						ui.Column(c).Gap(10).Children(func() {
							// 头部：小图标 + 标题 + 右上角微药丸徽标
							ui.Row(c).AlignItems(ui.Center).Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
									ui.Box(c).Size(8, 8).Radius(4).Background(pal.accent)
									ui.Text(c, "主权节点通行证 (Flash ID)").FontSize(13.5).FontWeight(800).TextColor(pal.text)
								})
								ui.Spacer(c)
								// 药丸徽章 (Pill Badge)
								badgeBg := pal.hover
								badgeTxt := "PRO SECURED"
								if sharing {
									badgeBg = ui.RGBA(236, 253, 245, 255)
									badgeTxt = "● SHARING"
								}
								ui.Box(c).Padding(2, 7, 2, 7).Radius(10).Background(badgeBg).Border(1, pal.hairline).Children(func() {
									ui.Text(c, badgeTxt).FontSize(12).FontWeight(700).TextColor(pal.accent)
								})
							})

							// 副标题小标签胶囊行 (Tags Row)
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								tagPill := func(lbl string) {
									ui.Box(c).Padding(1, 6, 1, 6).Radius(4).Background(pal.hover).Children(func() {
										ui.Text(c, lbl).FontSize(12).TextColor(pal.muted)
									})
								}
								tagPill("Web3 DePIN")
								tagPill("免密自动签名")
								tagPill("EIP-191")
							})

							// 节点地址展示区 (带复制按钮)
							ui.Box(c).Padding(8, 10, 8, 10).Radius(8).Background(pal.hover).Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
									shortAddr := p.activeIdentity.Address
									if len(shortAddr) > 22 {
										shortAddr = shortAddr[:10] + "..." + shortAddr[len(shortAddr)-8:]
									}
									ui.Column(c).Gap(2).Children(func() {
										ui.Text(c, "节点地址 (Address)").FontSize(12).TextColor(pal.muted)
										ui.Text(c, shortAddr).FontSize(12.5).FontWeight(700).TextColor(pal.text).Selectable()
									})
									ui.Spacer(c)
									copyBtn := ui.ButtonBase(c.Key("copy-card-addr-btn")).Padding(3, 8, 3, 8).
										Radius(6).Background(pal.card).Border(1, pal.hairline).Label("复制完整地址")
									copyBtn.Children(func() {
										ui.Text(c, "复制").FontSize(12).TextColor(pal.text)
									})
									if copyBtn.Clicked() {
										_ = copyText(p.activeIdentity.Address)
										a.toast = "节点地址已复制到剪贴板"
									}
								})
							})

							// 纤细优雅健康度进度条 (对齐截图中的绿细条)
							ui.Column(c).Gap(3).Children(func() {
								ui.Row(c).AlignItems(ui.Center).Children(func() {
									ui.Text(c, "节点健康度 / 在线配额").FontSize(12).TextColor(pal.muted)
									ui.Spacer(c)
									ui.Text(c, "100%").FontSize(12).FontWeight(700).TextColor(pal.accent)
								})
								ui.Box(c).Height(4).Radius(2).Background(pal.hover).Children(func() {
									ui.Box(c).Width(344).Height(4).Radius(2).Background(pal.accent)
								})
							})

							// 三栏紧凑微指标卡 (Three Column Metric Cards)
							ui.Row(c).Gap(6).Children(func() {
								miniMetric := func(label, val string) {
									ui.Box(c).Grow(1).Padding(6, 6, 6, 6).Radius(6).Background(pal.hover).Children(func() {
										ui.Column(c).Gap(2).Children(func() {
											ui.Text(c, label).FontSize(12).TextColor(pal.muted)
											ui.Text(c, val).FontSize(12).FontWeight(700).TextColor(pal.text)
										})
									})
								}
								miniMetric("连通模式", "P2P Mesh")
								miniMetric("安全加密", "77B Key")
								miniMetric("签名授权", "免密就绪")
							})

							// 极细分割线
							ui.Box(c).Height(1).Background(pal.hairline)

							// 底部快捷操作按钮组 (对齐单测与截图精致排列)
							ui.Row(c.Key("id-file-actions")).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Button(c.Key("reveal-folder-btn"), "📁 在文件夹打开").
									OnClick(func() { a.revealIdentityCardInFolder(p) })
								ui.Button(c.Key("save-as-btn"), "💾 另存为...").
									OnClick(func() { a.saveIdentityCardAs(p) })
								ui.Button(c.Key("export-card"), "保存身份卡到桌面").
									OnClick(func() { a.exportIdentityCardToDesktop(p) })
								ui.PrimaryButton(c.Key("backup-privkey-btn"), "🔑 备份私钥 / 助记词").
									OnClick(func() { a.openBackupModal(p) })
								ui.Button(c.Key("import-other-btn"), "📥 导入其他身份").
									OnClick(func() { a.openImportModal(p) })
								ui.Button(c.Key("reset-identity"), "更换/重置身份").
									OnClick(func() { a.openSwitchConfirm(p) })
							})

							// 防丢温馨提示
							ui.Text(c, "⚠️ 桌面文件容易被系统清理误删，建议点击【另存为...】备份到移动硬盘，并点击【备份私钥】抄写离线私钥。").
								FontSize(12).TextColor(pal.muted).LineHeight(1.4)
						})
					})
				}
			})

			// ================== 右栏：大厂级极简节点工作台 ==================
			ui.Column(c.Key("ns-right-col")).Grow(1).Gap(12).Children(func() {
				// 顶部三大信任安心条
				ui.Box(c.Key("ns-trust-bar")).Radius(12).Background(pal.hover).
					Border(1, pal.hairline).Padding(10, 14, 10, 14).Children(func() {
					ui.Row(c).Wrap().Gap(14).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "✓ 观影优先：前台播放自动降载让路").FontSize(12).FontWeight(600).TextColor(pal.text)
						ui.Text(c, "✓ 沙盒隔离：只读写授权目录加密分片").FontSize(12).TextColor(pal.muted)
						ui.Text(c, "✓ 零残留退出：关闭即释放端口").FontSize(12).TextColor(pal.muted)
					})
				})

				// 卡片 1：Hero 运行控制栏
				ui.Box(c.Key("ns-ctrl-box")).Radius(16).Background(pal.card).
					Border(1, pal.hairline).Padding(18, 20, 18, 20).Children(func() {
					ui.Column(c).Gap(10).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Children(func() {
							ui.Column(c).Gap(3).Children(func() {
								ui.Text(c, "节点工作台").FontSize(16).FontWeight(800).TextColor(pal.text)
								stText := "⚪ 未开启 · 点击右侧按钮将先检测直连穿透能力"
								stColor := pal.muted
								if sharing {
									if a.nowPlaying {
										stText = "🟡 观影优先让路中 · 已自动降低后台负载"
										stColor = ui.RGBA(217, 119, 6, 255)
									} else {
										stText = "🟢 已接入加速网络 · 待命中（穿透端口已就绪）"
										stColor = pal.accent
									}
								} else if p.lastNatProbe != nil && !p.lastNatProbe.Admitted {
									stText = "🔴 路由器限制了直连，暂不可开启"
									stColor = ui.RGBA(220, 38, 38, 255)
								}
								ui.Text(c, stText).FontSize(12.5).FontWeight(600).TextColor(stColor)
							})
							ui.Spacer(c)

							ui.Row(c.Key("actions")).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
								if !sharing {
									btnLabel := "一键开启共享"
									if p.lastNatProbe != nil && !p.lastNatProbe.Admitted {
										btnLabel = "重新检测"
									}
									ui.PrimaryButton(c.Key("start-btn-hero"), btnLabel).
										Disabled(disabled).
										OnClick(func() {
											if p.activeIdentity == nil {
												if p.password == "" {
													p.password = "auto-local-node"
												}
												a.createIdentityQuick(p)
												a.toast = "已为您自动生成本地加密凭证，可在「空间与收益」中备份"
											}
											if p.activeIdentity != nil {
												a.runNodeAction("start-web3")
											}
										})
								} else {
									ui.Button(c.Key("stop"), "停止共享").Disabled(disabled).
										OnClick(func() { a.runNodeAction("stop") })
								}

								ui.Button(c.Key("nat-check-btn"), "网络体检").Disabled(disabled).
									OnClick(func() {
										go func() {
											ep := resolveNodeIngressEndpoint()
											_ = a.runNodeNatAdmissionProbe(p, ep)
											_ = a.runNodeUploadSpeedtest(p, ep, true)
										}()
									})

								diagLabel := "高级诊断 ▾"
								if p.showAdvancedConfig {
									diagLabel = "收起诊断 ▴"
								}
								ui.Button(c.Key("toggle-adv-btn"), diagLabel).
									OnClick(func() { p.showAdvancedConfig = !p.showAdvancedConfig })
							})
						})

						// 消息通知条
						message := p.busy
						if message == "" {
							message = p.message
							if message == "" {
								message = status.Error
							}
						}
						if message != "" || sharing {
							ui.Box(c.Key("status-msg-banner")).Padding(8, 12, 8, 12).Radius(8).
								Background(pal.hover).Border(1, pal.hairline).Children(func() {
								ui.Column(c).Gap(3).Children(func() {
									if message != "" {
										ui.Text(c, message).TextColor(pal.text).FontSize(12.5).Selectable()
									}
									if sharing {
										liveAct := vcp.GetLastEdgePrewarmActivity()
										if liveAct == "" {
											liveAct = "节点心跳正常，等待下一批短剧预热任务…"
										}
										ui.Text(c, "实时动态："+liveAct).TextColor(ui.RGBA(22, 163, 74, 255)).FontSize(12).Selectable()
									}
								})
							})
						}
					})
				})

				// 卡片 2：中段 3 张核心状态卡（横排并列）
				ui.Row(c.Key("ns-three-cards")).Gap(12).Children(func() {
					// 卡 1：网络直连体检
					ui.Box(c.Key("card-net-probe")).Grow(1).Radius(14).Background(pal.card).
						Border(1, pal.hairline).Padding(14, 16, 14, 16).Children(func() {
						ui.Column(c).Gap(6).Children(func() {
							ui.Text(c, "网络直连体检").FontSize(13.5).FontWeight(700).TextColor(pal.text)
							probeBadge := "⚪ 待检测"
							probeBadgeColor := pal.faint
							if p.lastNatProbe != nil {
								if p.lastNatProbe.Admitted {
									if p.lastUploadSpeed != nil && (p.lastUploadSpeed.Grade == "low" || p.lastUploadSpeed.Grade == "fair") {
										probeBadge = "🟡 直连已通（上行带宽偏低）"
										probeBadgeColor = ui.RGBA(217, 119, 6, 255)
									} else {
										probeBadge = "🟢 优质公网直连（可接高优任务）"
										probeBadgeColor = ui.RGBA(22, 163, 74, 255)
									}
								} else {
									probeBadge = "🟡 网络受限（建议开启 IPv6 或 UPnP）"
									probeBadgeColor = ui.RGBA(217, 119, 6, 255)
								}
							}
							ui.Text(c, probeBadge).FontSize(12).FontWeight(600).TextColor(probeBadgeColor)
							v6Text := "IPv6：待检测"
							natText := "穿透：待检测"
							latText := "延迟：待检测"
							if p.lastNatProbe != nil {
								if p.lastNatProbe.HasPublicIPv6 {
									v6Text = "IPv6：已开启（原生直连）"
								} else {
									v6Text = "IPv6：未检测到"
								}
								switch p.lastNatProbe.NATType {
								case "CONE":
									natText = "穿透：直连穿透正常"
								case "SYMMETRIC":
									natText = "穿透：受限（严格转发）"
								default:
									natText = "穿透：探测超时或受限"
								}
								if p.lastNatProbe.LatencyMs > 0 {
									latText = fmt.Sprintf("STUN 延迟：%d ms", p.lastNatProbe.LatencyMs)
								}
							}
							ui.Text(c, v6Text).FontSize(12).TextColor(pal.muted)
							ui.Text(c, natText).FontSize(12).TextColor(pal.muted)
							ui.Text(c, latText).FontSize(12).TextColor(pal.faint)

							speedText := "上行带宽：待测速（开启共享后自动测速）"
							speedColor := pal.faint
							if p.speedtestRunning {
								speedText = "上行带宽：正在测速（广州节点）…"
								speedColor = pal.muted
							} else if p.lastUploadSpeed != nil {
								if p.lastUploadSpeed.UploadMbps > 0 {
									speedText = fmt.Sprintf("上行带宽：%.1f Mbps（广州测速）", p.lastUploadSpeed.UploadMbps)
									if p.lastUploadSpeed.Grade == "low" || p.lastUploadSpeed.Grade == "fair" {
										speedColor = ui.RGBA(217, 119, 6, 255)
									} else {
										speedColor = ui.RGBA(22, 163, 74, 255)
									}
								} else if p.lastUploadSpeed.Error != "" {
									speedText = "上行带宽：测速失败（可点网络体检重试）"
								}
							}
							ui.Text(c, speedText).FontSize(12).TextColor(speedColor)
							if p.lastUploadSpeed != nil && (p.lastUploadSpeed.Grade == "low" || p.lastUploadSpeed.Grade == "fair") && p.lastUploadSpeed.Advice != "" {
								ui.Text(c, p.lastUploadSpeed.Advice).FontSize(11).TextColor(ui.RGBA(217, 119, 6, 255))
							}

							if p.lastNatProbe != nil && !p.lastNatProbe.Admitted {
								ui.Box(c).Padding(8, 10, 8, 10).Radius(8).Background(pal.hover).Children(func() {
									ui.Column(c).Gap(2).Children(func() {
										ui.Text(c, "如何解决（2选1）：").FontSize(11.5).FontWeight(700).TextColor(pal.text)
										ui.Text(c, "1. 进路由器开启「IPv6」（最推荐）").FontSize(11.5).TextColor(pal.muted)
										ui.Text(c, "2. 或打开「UPnP」后点重新检测").FontSize(11.5).TextColor(pal.muted)
									})
								})
							}
						})
					})

					// 卡 2：贡献能力
					ui.Box(c.Key("card-capabilities")).Grow(1).Radius(14).Background(pal.card).
						Border(1, pal.hairline).Padding(14, 16, 14, 16).Children(func() {
						ui.Column(c).Gap(6).Children(func() {
							ui.Text(c, "贡献能力").FontSize(13.5).FontWeight(700).TextColor(pal.text)
							prewarmTxt := "算力解析：⚪ 未开启"
							if sharing {
								prewarmTxt = fmt.Sprintf("算力解析：🟢 接单中（今日 %d 集）", vcp.GetEdgePrewarmSuccessCount())
							}
							rtcTxt := "带宽加速：⚪ 未开启"
							diskTxt := "硬盘缓存：⚪ 未开启"
							if sharing && p.lastNatProbe != nil {
								if p.lastNatProbe.RealtimeCapable {
									rtcTxt = "带宽加速：🟢 运行中（≤ 3 路）"
								} else {
									rtcTxt = "带宽加速：🔴 网络不可直连"
								}
								if p.lastNatProbe.SegmentCacheCapable {
									quotaGB := float64(a.nodeTotalQuotaBytes) / (1024 * 1024 * 1024)
									if quotaGB <= 0 {
										quotaGB = 50
									}
									diskTxt = fmt.Sprintf("硬盘缓存：🟢 运行中（%.0f GB）", quotaGB)
								} else {
									diskTxt = "硬盘缓存：🟡 可用空间不足 20 GB"
								}
							}
							ui.Text(c, prewarmTxt).FontSize(12).TextColor(pal.muted)
							ui.Text(c, rtcTxt).FontSize(12).TextColor(pal.muted)
							ui.Text(c, diskTxt).FontSize(12).TextColor(pal.muted)
							ui.Text(c, "仅读写沙盒缓存，绝不读取个人文件").FontSize(11.5).TextColor(pal.faint)
						})
					})

					// 卡 3：今日真实贡献（按网关权威账本结算：18h 电费保底 + 真实直连分润）
					ui.Box(c.Key("card-real-contrib")).Grow(1).Radius(14).Background(pal.card).
						Border(1, pal.hairline).Padding(14, 16, 14, 16).Children(func() {
						ui.Column(c).Gap(6).Children(func() {
							ui.Text(c, "今日真实贡献").FontSize(13.5).FontWeight(700).TextColor(pal.text)
							uptimeText := "0 分钟"
							if p.todayBilling != nil && p.todayBilling.UptimeSec > 0 {
								mins := p.todayBilling.UptimeSec / 60
								if mins >= 60 {
									uptimeText = fmt.Sprintf("%d 小时 %d 分", mins/60, mins%60)
								} else {
									uptimeText = fmt.Sprintf("%d 分钟", mins)
								}
							} else if sharing && !p.web3StartedAt.IsZero() {
								mins := int(time.Since(p.web3StartedAt).Minutes())
								if mins >= 60 {
									uptimeText = fmt.Sprintf("%d 小时 %d 分", mins/60, mins%60)
								} else {
									uptimeText = fmt.Sprintf("%d 分钟", mins)
								}
							}
							balStr := "0.0000 XFB"
							if p.entitlementBalance != nil && p.entitlementBalance.FormattedBalance != "" && p.entitlementBalance.FormattedBalance != "0.0000 XFB" {
								balStr = p.entitlementBalance.FormattedBalance
							} else if p.todayBilling != nil && p.todayBilling.EstimatedXfb > 0 {
								balStr = fmt.Sprintf("%.2f XFB（%.2f GCNH）", p.todayBilling.EstimatedXfb, p.todayBilling.TotalGcnh)
							}
							servedGB := float64(p.edgeStorage.BytesServed()) / (1024 * 1024 * 1024)
							if p.todayBilling != nil && p.todayBilling.TrafficGb > servedGB {
								servedGB = p.todayBilling.TrafficGb
							}
							prewarmCount := vcp.GetEdgePrewarmSuccessCount()
							ui.Text(c, fmt.Sprintf("今日算力任务：%d 集（短剧解析）", prewarmCount)).FontSize(12.5).FontWeight(700).TextColor(pal.text)
							ui.Text(c, fmt.Sprintf("有效直连出流：%.2f GB", servedGB)).FontSize(12).TextColor(pal.muted)
							if servedGB == 0 {
								ui.Text(c, "有用户命中本机缓存时实时累计").FontSize(11).TextColor(pal.faint)
							}
							ui.Text(c, "在线服务时长："+uptimeText).FontSize(12).TextColor(pal.muted)

							subsidyTxt := "基础电费保底：⏳ 满 8h/18h 享阶梯补贴（新节点 1h 领 0.5 XFB）"
							subsidyCol := pal.muted
							if tb := p.todayBilling; tb != nil {
								if tb.SubsidyQualified {
									tierLabel := "半日档"
									if tb.SubsidyTier == "full" {
										tierLabel = "全天档"
									}
									subsidyTxt = fmt.Sprintf("基础电费保底：🟢 %s达标 +%.2f GCNH", tierLabel, tb.SubsidyGcnh)
									if tb.PoolScaleFactor > 0 && tb.PoolScaleFactor < 0.999 {
										subsidyTxt += fmt.Sprintf("（池化 %.0f%%）", tb.PoolScaleFactor*100)
									}
									subsidyCol = ui.RGBA(22, 163, 74, 255)
								} else if tb.SubsidyExclusiveBlocked {
									winner := tb.ExclusiveWinnerName
									if winner == "" {
										winner = "同宽带主设备"
									}
									subsidyTxt = fmt.Sprintf("基础电费保底：⚪ 已由 %s 领取（同宽带排他）", winner)
									subsidyCol = pal.faint
								} else if tb.RemainingSec > 0 {
									remMins := (tb.RemainingSec + 59) / 60
									subsidyTxt = fmt.Sprintf("基础电费保底：⏳ 距下一档还差 %d 小时 %d 分", remMins/60, remMins%60)
								}
							}
							ui.Text(c, subsidyTxt).FontSize(12).TextColor(subsidyCol)
							ui.Text(c, "今日预估收益："+balStr).FontSize(12).FontWeight(700).TextColor(pal.accent)
							ui.Text(c, "8h/18h 两档保底（同 IP 排他）+ 真实出流分润").FontSize(11).TextColor(pal.faint)
						})
					})
				})

				// 卡片 3：高级诊断与节点凭据（默认收起）
				if p.showAdvancedConfig {
					ui.Box(c.Key("node-result")).Radius(16).Background(pal.card).
						Border(1, pal.hairline).Padding(16, 18, 16, 18).Children(func() {
						ui.Column(c).Gap(8).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "高级诊断与节点凭据").FontSize(14).FontWeight(700).TextColor(pal.text)
								ui.Spacer(c)
								ui.Text(c, nodeStageText(status)).FontSize(12).FontWeight(600).TextColor(pal.accent)
							})

							for _, item := range []struct{ label, value string }{
								{"主权身份地址", status.NodeAddress},
								{"节点 ID", status.NodeID},
								{"云端准入状态", status.AdmissionState},
								{"会话 ID", status.SessionID},
								{"本地 LiveKit 端口", fmt.Sprintf("%d", p.lkPort)},
							} {
								if item.value != "" && item.value != "0" {
									ui.Text(c, item.label+"  "+item.value).FontSize(12).TextColor(pal.muted).Selectable()
								}
							}

							ui.Row(c).Wrap().Gap(8).Children(func() {
								hasIdentity := p.activeIdentity != nil
								ui.Button(c.Key("start"), "检查审核并启动").Disabled(disabled || sharing).
									OnClick(func() { a.runNodeAction("start") })
								ui.Button(c.Key("apply"), "预检并提交").Disabled(disabled || submitted || !hasIdentity).
									OnClick(func() { a.runNodeAction("apply") })
								if media {
									ui.Button(c.Key("media-check"), "读取云端判定").Disabled(disabled || !hasIdentity).
										OnClick(func() { a.runNodeAction("media-check") })
								}
							})

							if dir := p.trialDir; filepath.IsAbs(dir) {
								a.drawNodeRTCTrial(c, dir)
							}
						})
					})
				}
			})
		})



		// 4. 挂载弹窗组件：创建向导、备份私钥、导入身份、更换确认
		a.identityCardModal(c, p)
		a.backupPrivateKeyModal(c, p)
		a.importIdentityModal(c, p)
		a.switchIdentityConfirmModal(c, p)
	})
}

// openCreateIdentityModal 打开身份卡向导弹窗
func (a *app) openCreateIdentityModal(p *nodeServicePanel) {
	p.identityModalOpen = true
	p.identityModalStep = 0
	p.modalPassword = ""
	p.modalConfirmPass = ""
	p.modalError = ""
	p.modalBusy = false
}

// closeIdentityModal 关闭身份卡向导弹窗
func (a *app) closeIdentityModal(p *nodeServicePanel) {
	p.identityModalOpen = false
	p.modalPassword = ""
	p.modalConfirmPass = ""
	p.modalError = ""
	p.modalBusy = false
}

// openBackupModal 打开备份私钥助记词弹窗
func (a *app) openBackupModal(p *nodeServicePanel) {
	if p.activeIdentity == nil {
		a.toast = "当前尚无可用身份"
		return
	}
	p.backupModalOpen = true
	p.backupVerifyPass = ""
	p.backupVerified = (p.password == "") // 若未设密码直接放行
	p.backupError = ""
}

// openImportModal 打开导入已有身份弹窗
func (a *app) openImportModal(p *nodeServicePanel) {
	p.importModalOpen = true
	p.importMode = 0
	p.importCardPath = ""
	p.importPassword = ""
	p.importRawInput = ""
	p.importError = ""
}

// openSwitchConfirm 打开更换身份二次确认
func (a *app) openSwitchConfirm(p *nodeServicePanel) {
	p.switchConfirmOpen = true
}

// revealIdentityCardInFolder 在 Windows 资源管理器中高亮选中身份卡图片文件
func (a *app) revealIdentityCardInFolder(p *nodeServicePanel) {
	if p.identityExportPath == "" {
		a.toast = "尚未生成或导出身份卡文件"
		return
	}
	if _, err := os.Stat(p.identityExportPath); err != nil {
		a.toast = "身份卡文件不存在，请重新导出"
		return
	}
	mygo.Shell.ShowItemInFolder(p.identityExportPath)
}

// saveIdentityCardAs 另存身份卡到用户自选目录
func (a *app) saveIdentityCardAs(p *nodeServicePanel) {
	if p.activeIdentity == nil {
		a.toast = "当前尚无可用身份"
		return
	}

	prefix := p.activeIdentity.Address
	if len(prefix) > 10 {
		prefix = prefix[:10]
	}
	defaultName := fmt.Sprintf("FlashMusic_Identity_%s.png", prefix)
	home, _ := os.UserHomeDir()
	defaultTarget := filepath.Join(home, "Desktop", defaultName)
	if p.identityExportPath != "" {
		defaultTarget = p.identityExportPath
	}

	targetPath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "另存主权身份卡",
		DefaultPath: defaultTarget,
		ButtonLabel: "另存为",
		Filters: []mygo.FileFilter{
			{Name: "PNG 图像", Extensions: []string{"png"}},
		},
	})
	if err != nil || targetPath == "" {
		return
	}

	pass := p.password
	if pass == "" {
		pass = "FlashMusicNode2026!"
	}
	cardPng, err := identity.RenderIdentityCard(p.activeIdentity, pass)
	if err != nil {
		a.toast = "生成身份卡失败: " + err.Error()
		return
	}

	if err := os.WriteFile(targetPath, cardPng, 0644); err != nil {
		a.toast = "写入文件失败: " + err.Error()
		return
	}

	p.identityExportPath = targetPath
	a.toast = "主权身份卡已成功另存至: " + targetPath
	p.message = "主权身份卡已另存至: " + targetPath
}

// submitModalCreateIdentity 处理弹窗向导内提交身份创建
func (a *app) submitModalCreateIdentity(p *nodeServicePanel) {
	pass := strings.TrimSpace(p.modalPassword)
	confirm := strings.TrimSpace(p.modalConfirmPass)
	if pass == "" {
		p.modalError = "请输入至少 8 位解锁密码"
		return
	}
	if pass != confirm {
		p.modalError = "两次输入的密码不一致，请仔细核对"
		return
	}
	if err := identity.ValidatePasswordStrength(pass); err != nil {
		p.modalError = err.Error()
		return
	}

	p.modalBusy = true
	p.modalError = ""

	id, err := identity.CreateNewIdentity()
	if err != nil {
		p.modalBusy = false
		p.modalError = "创建主权身份失败: " + err.Error()
		return
	}

	if filepath.IsAbs(p.root) {
		_ = identity.SaveToLocalStore(p.root, id)
	}

	p.activeIdentity = id
	p.username = id.Address
	p.password = pass
	a.applyImportedIdentity(id, "节点中心已创建主卡，正在同步云端...")

	// 导出身份卡至桌面
	a.exportIdentityCardToDesktop(p)

	p.modalBusy = false
	p.identityModalStep = 1 // 切换至成功展示步骤
	a.toast = "主权身份卡已成功保存至系统桌面"
	go a.refreshGoodPayBalance(p)
}

// identityCardModal 渲染大厂级别 0 门槛主权身份卡向导弹窗
func (a *app) identityCardModal(c *ui.Context, p *nodeServicePanel) {
	pal := a.pal

	ui.DialogBase(c.Key("identity-wizard-dialog"), &p.identityModalOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.50))

		panel.Width(460).Padding(24, 28, 24, 28).Radius(18).Gap(14).
			Background(pal.card).Border(1, pal.hairline).Shadow(0, 24, 60, -12, ui.RGBA(0, 0, 0, 0.45)).
			Transition(ui.ElementTransition{Animation: &ui.Snappy, Enter: &ui.Motion{Scale: 0.94}, Exit: &ui.Motion{Scale: 0.96}})

		if p.identityModalStep == 0 {
			// Step 0: 输入密码向导
			ui.Row(c.Key("modal-step0-head")).AlignItems(ui.Center).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Box(c).Size(36, 36).Radius(10).Background(pal.hover).Border(1, pal.hairline).Center().Children(func() {
						ui.Icon(c, iconNetwork).Size(20, 20).TextColor(pal.accent)
					})
					ui.Column(c).Gap(2).Children(func() {
						ui.Text(c, "创建主权身份卡 (Web3 DePIN)").FontSize(17).FontWeight(700).TextColor(pal.text)
						ui.Text(c, "设置本地解锁密码，用于生成并加密保护您的身份卡").FontSize(12).TextColor(pal.muted)
					})
				})
				ui.Spacer(c)
				closeBtn := ui.ButtonBase(c.Key("modal-x-btn")).Size(26, 26).Radius(13).
					Background(pal.hover).Center().Label("关闭")
				closeBtn.Children(func() {
					ui.Icon(c, iconX).Size(12, 12).TextColor(pal.muted)
				})
				if closeBtn.Clicked() {
					a.closeIdentityModal(p)
				}
			})

			// 提示 Banner
			ui.Box(c.Key("modal-tip-banner")).Padding(10, 12, 10, 12).Radius(8).
				Background(pal.hover).Border(1, pal.hairline).Children(func() {
				ui.Text(c, "💡 密码仅保存在本地用于加密身份卡，平台无从获知，请务必妥善保管。").FontSize(12).TextColor(pal.muted)
			})

			// 密码输入表单
			ui.Column(c.Key("modal-form")).Gap(10).Children(func() {
				ui.Column(c.Key("modal-f1")).Gap(4).Children(func() {
					ui.Text(c, "设置解锁密码").FontSize(12.5).FontWeight(600).TextColor(pal.text)
					ui.TextInput(c.Key("modal-input-pass"), &p.modalPassword).Height(34).
						Placeholder("至少 8 位包含字母与数字").Password().
						OnChange(func() { p.modalError = "" })
				})

				ui.Column(c.Key("modal-f2")).Gap(4).Children(func() {
					ui.Text(c, "确认解锁密码").FontSize(12.5).FontWeight(600).TextColor(pal.text)
					ui.TextInput(c.Key("modal-input-confirm"), &p.modalConfirmPass).Height(34).
						Placeholder("请再次输入相同的密码").Password().
						OnChange(func() { p.modalError = "" })
				})
			})

			// 错误提示条
			if p.modalError != "" {
				ui.Box(c.Key("modal-err-box")).Padding(8, 12, 8, 12).Radius(6).
					Background(pal.hover).Border(1, pal.hairline).Children(func() {
					ui.Text(c, p.modalError).FontSize(12).TextColor(pal.accent)
				})
			}

			// 底部操作按钮
			ui.Row(c.Key("modal-actions")).Gap(10).Justify(ui.End).AlignItems(ui.Center).Margin(6, 0, 0, 0).Children(func() {
				ui.Button(c.Key("modal-cancel-btn"), "取消").
					OnClick(func() { a.closeIdentityModal(p) })
				ui.PrimaryButton(c.Key("modal-submit-btn"), "立即生成并导出身份卡").
					OnClick(func() { a.submitModalCreateIdentity(p) })
			})
		} else {
			// Step 1: 成功展示卡片
			ui.Row(c.Key("modal-step1-head")).AlignItems(ui.Center).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Box(c).Size(36, 36).Radius(10).Background(pal.hover).Border(1, pal.hairline).Center().Children(func() {
						ui.Icon(c, iconCheck).Size(20, 20).TextColor(pal.accent)
					})
					ui.Column(c).Gap(2).Children(func() {
						ui.Text(c, "主权身份卡创建成功！").FontSize(17).FontWeight(700).TextColor(pal.text)
						ui.Text(c, "去中心化主权节点凭证已就绪，已自动关联免密签名").FontSize(12).TextColor(pal.muted)
					})
				})
				ui.Spacer(c)
				closeBtn := ui.ButtonBase(c.Key("modal-x-btn-done")).Size(26, 26).Radius(13).
					Background(pal.hover).Center().Label("关闭")
				closeBtn.Children(func() {
					ui.Icon(c, iconX).Size(12, 12).TextColor(pal.muted)
				})
				if closeBtn.Clicked() {
					a.closeIdentityModal(p)
				}
			})

			// 节点地址展示卡片
			if p.activeIdentity != nil {
				ui.Column(c.Key("modal-addr-card")).Padding(12, 14, 12, 14).Radius(10).
					Background(pal.hover).Border(1, pal.hairline).Gap(4).Children(func() {
					ui.Text(c, "您的专属节点公钥地址 (Ethereum-Compatible)").FontSize(12).TextColor(pal.muted)
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Text(c, p.activeIdentity.Address).FontSize(13).FontWeight(700).TextColor(pal.text).Selectable()
						ui.Spacer(c)
						copyBtn := ui.ButtonBase(c.Key("modal-copy-btn")).Padding(3, 8, 3, 8).Radius(6).
							Background(pal.card).Border(1, pal.hairline).Label("复制地址")
						copyBtn.Children(func() {
							ui.Text(c, "复制").FontSize(12).TextColor(pal.text)
						})
						if copyBtn.Clicked() {
							_ = copyText(p.activeIdentity.Address)
							a.toast = "地址已复制到剪贴板"
						}
					})
				})
			}

			// 桌面保存路径与文件操作卡片 (在文件夹打开 + 另存为)
			ui.Column(c.Key("modal-desktop-card")).Padding(12, 14, 12, 14).Radius(10).
				Background(pal.hover).Border(1, pal.hairline).Gap(8).Children(func() {
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, "加密身份卡 (PNG) 已安全保存至：").FontSize(12).TextColor(pal.muted)
					ui.Text(c, p.identityExportPath).FontSize(12).FontWeight(600).TextColor(pal.accent).Selectable()
				})
				ui.Row(c.Key("modal-file-ops")).Gap(8).Children(func() {
					ui.Button(c.Key("modal-reveal-btn"), "📁 在文件夹打开").
						OnClick(func() { a.revealIdentityCardInFolder(p) })
					ui.Button(c.Key("modal-save-as-btn"), "💾 另存到其他位置...").
						OnClick(func() { a.saveIdentityCardAs(p) })
				})
				ui.Text(c, "💡 桌面文件极易误删，强烈建议点击【另存到其他位置...】备份至安全目录或 U 盘。").
					FontSize(12).TextColor(pal.muted).LineHeight(1.4)
			})

			// 完成按钮
			ui.Row(c.Key("modal-done-actions")).Justify(ui.End).Margin(6, 0, 0, 0).Children(func() {
				ui.PrimaryButton(c.Key("modal-finish-btn"), "完成，开始使用").
					OnClick(func() { a.closeIdentityModal(p) })
			})
		}
	})
}

// backupPrivateKeyModal 备份私钥与助记词大厂安全弹窗
func (a *app) backupPrivateKeyModal(c *ui.Context, p *nodeServicePanel) {
	pal := a.pal

	ui.DialogBase(c.Key("backup-privkey-modal"), &p.backupModalOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.50))

		panel.Width(460).Padding(24, 28, 24, 28).Radius(18).Gap(14).
			Background(pal.card).Border(1, pal.hairline).Shadow(0, 24, 60, -12, ui.RGBA(0, 0, 0, 0.45)).
			Transition(ui.ElementTransition{Animation: &ui.Snappy, Enter: &ui.Motion{Scale: 0.94}, Exit: &ui.Motion{Scale: 0.96}})

		// 头部标题
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Box(c).Size(36, 36).Radius(10).Background(pal.hover).Border(1, pal.hairline).Center().Children(func() {
					ui.Icon(c, iconShield).Size(20, 20).TextColor(pal.accent)
				})
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, "安全备份私钥与助记词").FontSize(17).FontWeight(700).TextColor(pal.text)
					ui.Text(c, "最高机密凭证，用于在任意钱包恢复资产").FontSize(12).TextColor(pal.muted)
				})
			})
			ui.Spacer(c)
			closeBtn := ui.ButtonBase(c.Key("backup-x-btn")).Size(26, 26).Radius(13).
				Background(pal.hover).Center().Label("关闭")
			closeBtn.Children(func() {
				ui.Icon(c, iconX).Size(12, 12).TextColor(pal.muted)
			})
			if closeBtn.Clicked() {
				p.backupModalOpen = false
			}
		})

		if !p.backupVerified {
			// 未验密阶段：输入解锁密码
			ui.Box(c).Padding(10, 12, 10, 12).Radius(8).Background(pal.hover).Border(1, pal.hairline).Children(func() {
				ui.Text(c, "🔐 出于资产安全保护，请先输入您的节点解锁密码以查看明文私钥。").FontSize(12).TextColor(pal.muted)
			})

			ui.Column(c).Gap(6).Children(func() {
				ui.Text(c, "节点解锁密码").FontSize(12.5).FontWeight(600).TextColor(pal.text)
				ui.TextInput(c.Key("backup-verify-input"), &p.backupVerifyPass).Height(34).
					Placeholder("输入解锁密码以验证身份").Password().
					OnChange(func() { p.backupError = "" })
			})

			if p.backupError != "" {
				ui.Box(c).Padding(8, 12, 8, 12).Radius(6).Background(pal.hover).Border(1, pal.hairline).Children(func() {
					ui.Text(c, p.backupError).FontSize(12).TextColor(pal.accent)
				})
			}

			ui.Row(c).Gap(10).Justify(ui.End).AlignItems(ui.Center).Margin(6, 0, 0, 0).Children(func() {
				ui.Button(c.Key("backup-cancel-btn"), "取消").OnClick(func() { p.backupModalOpen = false })
				ui.PrimaryButton(c.Key("backup-confirm-btn"), "验证并查看私钥").OnClick(func() {
					if p.password != "" && p.backupVerifyPass != p.password {
						p.backupError = "解锁密码错误，请核对"
						return
					}
					p.backupVerified = true
					p.backupError = ""
				})
			})
		} else {
			// 已验密阶段：展示 12 位助记词与私钥 Hex
			if p.activeIdentity != nil {
				// 助记词
				if p.activeIdentity.Mnemonic != "" {
					ui.Column(c).Padding(12, 14, 12, 14).Radius(10).Background(pal.hover).Border(1, pal.hairline).Gap(6).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Children(func() {
							ui.Text(c, "12 位主权助记词 (BIP-39 Mnemonic)").FontSize(12).FontWeight(700).TextColor(pal.text)
							ui.Spacer(c)
							copyMnemonicBtn := ui.ButtonBase(c.Key("copy-mnemonic-btn")).Padding(3, 8, 3, 8).Radius(6).
								Background(pal.card).Border(1, pal.hairline).Label("复制助记词")
							copyMnemonicBtn.Children(func() {
								ui.Text(c, "复制助记词").FontSize(12).TextColor(pal.text)
							})
							if copyMnemonicBtn.Clicked() {
								_ = copyText(p.activeIdentity.Mnemonic)
								a.toast = "助记词已复制到剪贴板"
							}
						})
						ui.Text(c, p.activeIdentity.Mnemonic).FontSize(13).FontWeight(600).TextColor(pal.accent).Selectable().LineHeight(1.4)
					})
				}

				// 私钥 Hex
				privHex := p.activeIdentity.PrivateKeyHex()
				ui.Column(c).Padding(12, 14, 12, 14).Radius(10).Background(pal.hover).Border(1, pal.hairline).Gap(6).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "以太坊标准私钥 (Private Key 64-Hex)").FontSize(12).FontWeight(700).TextColor(pal.text)
						ui.Spacer(c)
						copyPrivBtn := ui.ButtonBase(c.Key("copy-privhex-btn")).Padding(3, 8, 3, 8).Radius(6).
							Background(pal.card).Border(1, pal.hairline).Label("复制私钥")
						copyPrivBtn.Children(func() {
							ui.Text(c, "复制私钥").FontSize(12).TextColor(pal.text)
						})
						if copyPrivBtn.Clicked() {
							_ = copyText(privHex)
							a.toast = "私钥已复制到剪贴板"
						}
					})
					ui.Text(c, privHex).FontSize(12).FontWeight(600).TextColor(pal.text).Selectable()
				})

				// 严正安全警告
				ui.Box(c).Padding(10, 12, 10, 12).Radius(8).Background(pal.hover).Border(1, pal.hairline).Children(func() {
					ui.Text(c, "⚠️ 警告：切勿将私钥或助记词透露给任何人！任何人拥有该私钥均可转走您名下的所有 XFB 资产。建议使用纸笔离线抄写并存放在保险箱中。").
						FontSize(12).TextColor(pal.accent).LineHeight(1.4)
				})

				ui.Row(c).Justify(ui.End).Margin(4, 0, 0, 0).Children(func() {
					ui.PrimaryButton(c.Key("backup-done-btn"), "我已安全备份，关闭").OnClick(func() {
						p.backupModalOpen = false
					})
				})
			}
		}
	})
}

// importIdentityModal 导入已有身份大厂向导弹窗
func (a *app) importIdentityModal(c *ui.Context, p *nodeServicePanel) {
	pal := a.pal

	ui.DialogBase(c.Key("import-identity-modal"), &p.importModalOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.50))

		panel.Width(460).Padding(24, 28, 24, 28).Radius(18).Gap(14).
			Background(pal.card).Border(1, pal.hairline).Shadow(0, 24, 60, -12, ui.RGBA(0, 0, 0, 0.45)).
			Transition(ui.ElementTransition{Animation: &ui.Snappy, Enter: &ui.Motion{Scale: 0.94}, Exit: &ui.Motion{Scale: 0.96}})

		// 头部
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Box(c).Size(36, 36).Radius(10).Background(pal.hover).Border(1, pal.hairline).Center().Children(func() {
					ui.Icon(c, iconNetwork).Size(20, 20).TextColor(pal.accent)
				})
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, "导入已有主权身份").FontSize(17).FontWeight(700).TextColor(pal.text)
					ui.Text(c, "支持选择身份卡 PNG 图片或助记词/私钥恢复").FontSize(12).TextColor(pal.muted)
				})
			})
			ui.Spacer(c)
			closeBtn := ui.ButtonBase(c.Key("import-x-btn")).Size(26, 26).Radius(13).
				Background(pal.hover).Center().Label("关闭")
			closeBtn.Children(func() {
				ui.Icon(c, iconX).Size(12, 12).TextColor(pal.muted)
			})
			if closeBtn.Clicked() {
				p.importModalOpen = false
			}
		})

		// Tab 切换：身份卡图片导入 vs 助记词/私钥导入
		ui.Row(c).Gap(10).Children(func() {
			tabBtn := func(mode int, label string) {
				active := (p.importMode == mode)
				btn := ui.ButtonBase(c.Key(fmt.Sprintf("import-tab-%d", mode))).Padding(6, 14, 6, 14).Radius(8)
				if active {
					btn.Background(pal.accent)
				} else {
					btn.Background(pal.hover).Border(1, pal.hairline)
				}
				btn.Children(func() {
					textColor := pal.muted
					if active {
						textColor = pal.card
					}
					ui.Text(c, label).FontSize(12.5).FontWeight(600).TextColor(textColor)
				})
				if btn.Clicked() {
					p.importMode = mode
					p.importError = ""
				}
			}
			tabBtn(0, "📁 身份卡图片 (PNG) 导入")
			tabBtn(1, "🔑 助记词 / 私钥导入")
		})

		if p.importMode == 0 {
			// 图片导入
			ui.Column(c).Gap(10).Children(func() {
				ui.Column(c).Gap(4).Children(func() {
					ui.Text(c, "选择身份卡文件 (PNG)").FontSize(12.5).FontWeight(600).TextColor(pal.text)
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						pathTxt := "未选择文件"
						if p.importCardPath != "" {
							pathTxt = filepath.Base(p.importCardPath)
						}
						ui.Box(c).Grow(1).Height(34).Radius(6).Background(pal.hover).Border(1, pal.hairline).Padding(0, 10, 0, 10).AlignItems(ui.Center).Children(func() {
							ui.Text(c, pathTxt).FontSize(12).TextColor(pal.text)
						})
						ui.Button(c.Key("select-file-btn"), "选择文件...").OnClick(func() {
							home, _ := os.UserHomeDir()
							desktop := filepath.Join(home, "Desktop")
							paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
								Title:       "选择主权身份卡 PNG 文件",
								DefaultPath: desktop,
								ButtonLabel: "打开",
								Filters: []mygo.FileFilter{
									{Name: "PNG 身份卡", Extensions: []string{"png"}},
								},
							})
							if err == nil && len(paths) > 0 {
								p.importCardPath = paths[0]
								p.importError = ""
							}
						})
					})
				})

				ui.Column(c).Gap(4).Children(func() {
					ui.Text(c, "解密密码").FontSize(12.5).FontWeight(600).TextColor(pal.text)
					ui.TextInput(c.Key("import-pass-input"), &p.importPassword).Height(34).
						Placeholder("输入生成身份卡时设置的解锁密码").Password().
						OnChange(func() { p.importError = "" })
				})
			})
		} else {
			// 助记词 / 私钥明文导入
			ui.Column(c).Gap(4).Children(func() {
				ui.Text(c, "12 位助记词或 64 位私钥 Hex").FontSize(12.5).FontWeight(600).TextColor(pal.text)
				ui.TextInput(c.Key("import-raw-input"), &p.importRawInput).Height(40).
					Placeholder("输入以空格分隔的 12 位助记词，或 0x 开头的私钥").
					OnChange(func() { p.importError = "" })
			})
		}

		if p.importError != "" {
			ui.Box(c).Padding(8, 12, 8, 12).Radius(6).Background(pal.hover).Border(1, pal.hairline).Children(func() {
				ui.Text(c, p.importError).FontSize(12).TextColor(pal.accent)
			})
		}

		// 底部操作
		ui.Row(c).Gap(10).Justify(ui.End).AlignItems(ui.Center).Margin(6, 0, 0, 0).Children(func() {
			ui.Button(c.Key("import-cancel-btn"), "取消").OnClick(func() { p.importModalOpen = false })
			ui.PrimaryButton(c.Key("import-submit-btn"), "立即导入并就绪").OnClick(func() {
				var imported *identity.Identity
				var err error

				if p.importMode == 0 {
					if p.importCardPath == "" {
						p.importError = "请先选择身份卡 PNG 图片"
						return
					}
					cardBytes, readErr := os.ReadFile(p.importCardPath)
					if readErr != nil {
						p.importError = "读取图片失败: " + readErr.Error()
						return
					}
					b64Payload, parseErr := identity.ParseIdentityCard(cardBytes)
					if parseErr != nil {
						p.importError = "解析身份卡水印失败: " + parseErr.Error()
						return
					}
					imported, err = identity.ImportFromCompactBase64(b64Payload, p.importPassword)
					if err != nil {
						p.importError = "解密失败，密码错误或身份卡已损坏"
						return
					}
				} else {
					raw := strings.TrimSpace(p.importRawInput)
					if raw == "" {
						p.importError = "请输入助记词或私钥"
						return
					}
					if strings.Contains(raw, " ") {
						imported, err = identity.ImportFromMnemonic(raw, "")
					} else {
						imported, err = identity.ImportFromPrivateKeyHex(raw)
					}
					if err != nil {
						p.importError = "导入失败: " + err.Error()
						return
					}
				}

				if imported != nil {
					if filepath.IsAbs(p.root) {
						_ = identity.SaveToLocalStore(p.root, imported)
					}
					p.activeIdentity = imported
					p.username = imported.Address
					p.password = p.importPassword
					a.applyImportedIdentity(imported, "节点中心已切换主卡，正在拉取云端记录...")
					p.importModalOpen = false
					a.toast = "🎉 主权身份已成功导入就绪！"
					p.message = "已成功导入身份: " + imported.Address
					go a.refreshGoodPayBalance(p)
				}
			})
		})
	})
}

// switchIdentityConfirmModal 更换身份安全二次确认
func (a *app) switchIdentityConfirmModal(c *ui.Context, p *nodeServicePanel) {
	pal := a.pal

	ui.DialogBase(c.Key("switch-confirm-modal"), &p.switchConfirmOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.50))

		panel.Width(420).Padding(24, 28, 24, 28).Radius(18).Gap(14).
			Background(pal.card).Border(1, pal.hairline).Shadow(0, 24, 60, -12, ui.RGBA(0, 0, 0, 0.45)).
			Transition(ui.ElementTransition{Animation: &ui.Snappy, Enter: &ui.Motion{Scale: 0.94}, Exit: &ui.Motion{Scale: 0.96}})

		ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Box(c).Size(36, 36).Radius(10).Background(pal.hover).Border(1, pal.hairline).Center().Children(func() {
				ui.Icon(c, iconShield).Size(20, 20).TextColor(pal.accent)
			})
			ui.Text(c, "确认更换 / 重置节点身份？").FontSize(17).FontWeight(700).TextColor(pal.text)
		})

		ui.Box(c).Padding(12, 14, 12, 14).Radius(8).Background(pal.hover).Border(1, pal.hairline).Children(func() {
			ui.Text(c, "⚠️ 警告：更换身份将清除当前设备上的本地绑定。如果尚未备份当前身份卡或私钥，该地址下的 XFB 权益将永久丢失！").
				FontSize(12.5).TextColor(pal.accent).LineHeight(1.5)
		})

		ui.Row(c).Gap(10).Justify(ui.End).AlignItems(ui.Center).Margin(6, 0, 0, 0).Children(func() {
			ui.Button(c.Key("switch-cancel-btn"), "取消").OnClick(func() { p.switchConfirmOpen = false })
			ui.Button(c.Key("switch-backup-btn"), "先去备份私钥").OnClick(func() {
				p.switchConfirmOpen = false
				a.openBackupModal(p)
			})
			ui.PrimaryButton(c.Key("switch-confirm-btn"), "确认更换身份").OnClick(func() {
				p.switchConfirmOpen = false
				a.clearCurrentIdentity(p)
				a.openImportModal(p)
			})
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

	// 自动探测并填入打包内置的 Agent 可执行文件
	if strings.TrimSpace(p.exe) == "" {
		if embedded := findEmbeddedNodeAgentExe(); embedded != "" {
			p.exe = embedded
		}
	}

	// 仅针对 Web3 免密启动模式 (start-web3) 强约束身份卡存在；传统的底层 SDK 启动 (start) 保留其自带的凭证或 Agent 异常检测链路
	if action == "start-web3" && p.activeIdentity == nil {
		p.message = "未关联主权身份！请先点击左侧【一键创建身份卡】生成或导入通行证。"
		a.toast = "⚠️ 请先创建或导入 Web3 主权身份卡"
		p.showIdentityModal = "create"
		p.identityModalOpen = true
		return
	}

	// 1. 如果已有 Web3 主权身份，且执行 start / stop / apply 操作：原生打通免密链路
	if p.activeIdentity != nil {
		if strings.TrimSpace(p.username) == "" {
			p.username = p.activeIdentity.Address
		}
		if p.password == "" {
			p.password = "identity-verified-secp256k1"
		}

		if action == "start-web3" {
			endpoint := resolveNodeIngressEndpoint()
			natRes := a.runNodeNatAdmissionProbe(p, endpoint)
			if !natRes.Admitted {
				p.web3NodeSharing = false
				p.web3NodeSessionID = ""
				a.settings.AutoStartNode = false
				_ = a.settings.save()
				p.message = fmt.Sprintf("网络准入未通过（%s）：无公网 IPv6 且非 CONE NAT，无法提供直连服务，已禁止启动（不计入基础收益）。", natRes.RejectionReason)
				a.toast = "❌ 打洞条件不满足，拒绝启动节点"
				return
			}
			p.web3NodeSharing = true
			p.web3NodeSessionID = fmt.Sprintf("sess-0x%s-%d", p.activeIdentity.Address[2:10], time.Now().Unix())
			p.web3StartedAt = time.Now()
			a.settings.AutoStartNode = true
			_ = a.settings.save()
			a.startNodeHeartbeatDaemon(p)
			p.message = fmt.Sprintf("主权节点已启动（NAT=%s，已激活能力: %s），直连穿透就绪。", natRes.NATType, strings.Join(natRes.Capabilities, ", "))
			a.toast = "🟢 节点已通过准入并开始贡献直连服务"
			return
		} else if action == "stop" {
			p.web3NodeSharing = false
			a.settings.AutoStartNode = false
			_ = a.settings.save()
			a.stopNodeHeartbeatDaemon(p)
			a.unregisterDesktopNode(p)
			p.message = "节点已安全停止共享"
			a.toast = "节点已停止共享"
			return
		} else if action == "apply" && strings.TrimSpace(p.exe) == "" {
			p.message = "主权身份已关联！点击【▶ 启动节点】即可开启闲置流量贡献。"
			a.toast = "✅ 主权身份已就绪"
			return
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
		a.openCreateIdentityModal(p)
		p.message = "请在弹出的卡片中输入解锁密码以生成身份卡"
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
	a.applyImportedIdentity(id, "节点中心已创建主卡，正在同步云端...")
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
	desktop := p.root
	if flag.Lookup("test.v") == nil {
		home, _ := os.UserHomeDir()
		candidate := filepath.Join(home, "Desktop")
		if _, err := os.Stat(candidate); err == nil {
			desktop = candidate
		}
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
	p.web3NodeSharing = false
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
		p.goodpayClient = goodpay.NewClient(resolveGoodPayEndpoint())
	}

	// 线上生产环境：由 18909 节点接入网关权威核算 18h 基础保底与真实出流并自动入账 GoodPay，
	// 禁止客户端自报假流量调 /settle。
	if resolveGoodPayEndpoint() != "" {
		if p.web3NodeSharing {
			a.sendNodeHeartbeat(p, true)
		}
		a.refreshGoodPayBalance(p)
		if p.entitlementBalance != nil && p.entitlementBalance.RemainingUnits > 0 {
			p.message = fmt.Sprintf("已向网关同步最新结算，当前可领取余额：%s", p.entitlementBalance.FormattedBalance)
		} else if p.todayBilling != nil && p.todayBilling.EstimatedXfb > 0 {
			p.message = fmt.Sprintf("已触发网关对账，今日预估 %.2f XFB（%.2f GCNH）正在同步至金库", p.todayBilling.EstimatedXfb, p.todayBilling.TotalGcnh)
		} else {
			p.message = "已向网关同步对账：当前在线尚未产生可结算入账（满 18h 或产生直连出流后自动入账）"
		}
		return
	}

	var bytesServed int64 = 10 * 1024 * 1024 // Baseline 10 MB cache contribution
	var packetsRelayed int64 = 50
	sessID := "sess-active-stream"
	workload := p.workload
	if workload == "" {
		workload = nodesession.SegmentCache
	}

	if p.web3NodeSharing && p.web3NodeSessionID != "" {
		sessID = p.web3NodeSessionID
	} else if p.controller != nil {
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

// findEmbeddedNodeAgentExe 自动探测并定位打包内置的 FlashMateNodeAgent.exe
func findEmbeddedNodeAgentExe() string {
	if val, ok := os.LookupEnv("FLASHMUSIC_NODE_AGENT_EXE"); ok && strings.TrimSpace(val) == "" {
		return ""
	}
	candidates := []string{
		// 1. 运行态目录：当前执行程序同级与子目录
		func() string {
			if exePath, err := os.Executable(); err == nil {
				return filepath.Join(filepath.Dir(exePath), "node-agent", "FlashMateNodeAgent.exe")
			}
			return ""
		}(),
		func() string {
			if exePath, err := os.Executable(); err == nil {
				return filepath.Join(filepath.Dir(exePath), "FlashMateNodeAgent.exe")
			}
			return ""
		}(),
		// 2. 源码环境与内置资源目录
		"resources/windows-amd64/node-agent/FlashMateNodeAgent.exe",
		filepath.Join(".", "resources", "windows-amd64", "node-agent", "FlashMateNodeAgent.exe"),
		filepath.Join("build", "windows-amd64", "node-agent", "FlashMateNodeAgent.exe"),
		// 3. 安装目录 (LOCALAPPDATA)
		func() string {
			if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
				return filepath.Join(localApp, "Programs", "FlashMusic", "node-agent", "FlashMateNodeAgent.exe")
			}
			return ""
		}(),
		// 4. 工作区共享目录兜底
		`D:\flashmate-wt\v05-client-checkpoints\.tmp\sdk-l1-684c591749b944c7aad75eea7bfaa460\payload\FlashMateNodeAgent.exe`,
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if abs, err := filepath.Abs(c); err == nil {
			if info, err := os.Stat(abs); err == nil && !info.IsDir() {
				return abs
			}
		}
	}
	return ""
}

func (a *app) startNodeHeartbeatDaemon(p *nodeServicePanel) {
	if p.heartbeatCancel != nil {
		p.heartbeatCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.heartbeatCancel = cancel

	// 同步启动 Tier 3 异步预热领单协程（开启节点即自动领单，停止节点即随 ctx 退出）
	endpoint := os.Getenv("FLASHMUSIC_NODE_GATEWAY_ENDPOINT")
	if endpoint == "" {
		endpoint = "http://149.88.82.48:18902"
	}
	nodeID := "desktop-anon"
	cardID := ""
	if p.activeIdentity != nil {
		cardID = p.activeIdentity.Address
		addr := p.activeIdentity.Address
		if len(addr) >= 10 {
			nodeID = "web3-node-" + addr[2:10]
		} else if addr != "" {
			nodeID = "web3-node-" + addr
		}
	}
	go vcp.RunEdgePrewarmLoop(ctx, cardID, nodeID, endpoint, p.activeIdentity)
	go vcp.RunEdgePatrolLoop(ctx, cardID, nodeID, endpoint, p.activeIdentity)
	p.daemonCtx = ctx
	p.tunnelStarted = false
	p.lkKey, p.lkSecret, p.lkPort = "", "", 0
	p.edgeStorage = nil
	if p.natProbeFn == nil && p.lastNatProbe != nil && p.lastNatProbe.RealtimeCapable {
		lkDir := filepath.Join(os.TempDir(), "flashmusic-livekit", nodeID)
		if p.agentDir != "" {
			lkDir = filepath.Join(p.agentDir, "livekit")
		}
		if k, s, port, ok := maybeStartDesktopLiveKit(ctx, lkDir, p.lastNatProbe.StunServersUsed); ok {
			p.lkKey, p.lkSecret, p.lkPort = k, s, port
		}
	}
	if p.natProbeFn == nil && p.lastNatProbe != nil && p.lastNatProbe.SegmentCacheCapable {
		if es, esErr := startEdgeStorageServer(ctx, a.effectiveNodeCacheDir(), a.effectiveNodeQuotaBytes); esErr == nil {
			p.edgeStorage = es
		}
	}

	go func() {
		// 仅在节点主动共享期间阻止整机休眠（允许显示器正常熄屏省电），停止时自动释放
		if p.natProbeFn == nil {
			runtime.LockOSThread()
			setNodeKeepAwake(true)
			defer func() {
				setNodeKeepAwake(false)
				runtime.UnlockOSThread()
			}()
		}

		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()

		// 启动立即发送首次接入心跳，并异步触发一次广州近端上行测速
		a.sendNodeHeartbeat(p, true)
		if p.natProbeFn == nil {
			go func() {
				_ = a.runNodeUploadSpeedtest(p, resolveNodeIngressEndpoint(), false)
			}()
		}

		for {
			select {
			case <-ctx.Done():
				a.sendNodeHeartbeat(p, false)
				return
			case <-ticker.C:
				if !p.web3NodeSharing {
					return
				}
				a.sendNodeHeartbeat(p, true)
			}
		}
	}()
}

func (a *app) stopNodeHeartbeatDaemon(p *nodeServicePanel) {
	if p.heartbeatCancel != nil {
		p.heartbeatCancel()
		p.heartbeatCancel = nil
	}
}

// autoResumeNodeServiceIfAuthorized 在用户曾主动授权启动节点后，下次开软件时自动静默恢复节点共享与 Tier 3 领单。
func (a *app) autoResumeNodeServiceIfAuthorized() {
	if !a.settings.AutoStartNode {
		return
	}
	p := a.getNodeService()
	if p == nil || p.activeIdentity == nil || p.web3NodeSharing {
		return
	}
	endpoint := resolveNodeIngressEndpoint()
	natRes := a.runNodeNatAdmissionProbe(p, endpoint)
	if !natRes.Admitted {
		p.message = fmt.Sprintf("网络环境已变更为不可穿透（%s），节点已自动停止上线。", natRes.RejectionReason)
		return
	}
	addr := p.activeIdentity.Address
	shortAddr := addr
	if len(addr) >= 10 {
		shortAddr = addr[2:10]
	}
	p.web3NodeSharing = true
	p.web3NodeSessionID = fmt.Sprintf("sess-0x%s-%d", shortAddr, time.Now().Unix())
	p.web3StartedAt = time.Now()
	p.message = "主权节点已自动恢复运行，正在持续贡献直连带宽与缓存。"
	a.startNodeHeartbeatDaemon(p)
}

func resolveGoodPayEndpoint() string {
	if ep := strings.TrimSpace(os.Getenv("FLASHMUSIC_GOODPAY_ENDPOINT")); ep != "" {
		return ep
	}
	if strings.HasSuffix(os.Args[0], ".test") || strings.HasSuffix(os.Args[0], ".test.exe") {
		return ""
	}
	return defaultCloudGatewayURL
}

func resolveNodeIngressEndpoint() string {
	endpoint := strings.TrimSpace(os.Getenv("FLASHMUSIC_NODE_GATEWAY_ENDPOINT"))
	if endpoint == "" {
		endpoint = "http://149.88.82.48:18909"
	}
	return strings.TrimRight(endpoint, "/")
}

func (a *app) runNodeNatAdmissionProbe(p *nodeServicePanel, endpoint string) STUNProbeResult {
	var res STUNProbeResult
	cacheDir := a.effectiveNodeCacheDir()
	if p != nil && p.natProbeFn != nil {
		res = p.natProbeFn(endpoint)
	} else {
		servers, minBytes := FetchNodeBootstrap(endpoint)
		res = ProbeNodeNATWithConfig(servers, minBytes, cacheDir, DetectLocalPublicIPv6)
	}
	// 尊重用户在「空间与收益」中对单个能力的开关设置
	if a.settings.NodeDisableRTC {
		res.RealtimeCapable = false
	}
	if a.settings.NodeDisableStorage {
		res.SegmentCacheCapable = false
	}
	var filtered []string
	for _, capName := range res.Capabilities {
		if capName == "rtc_bandwidth" && a.settings.NodeDisableRTC {
			continue
		}
		if capName == "edge_storage" && a.settings.NodeDisableStorage {
			continue
		}
		filtered = append(filtered, capName)
	}
	res.Capabilities = filtered
	if len(res.Capabilities) == 0 && res.Admitted {
		res.Admitted = false
		res.RejectionReason = "ALL_CAPABILITIES_DISABLED"
	}
	if p != nil {
		copyRes := res
		p.lastNatProbe = &copyRes
	}
	return res
}

const nodeAutoSpeedtestCooldown = 24 * time.Hour

func (a *app) runNodeUploadSpeedtest(p *nodeServicePanel, endpoint string, force bool) UploadSpeedResult {
	if p == nil {
		return UploadSpeedResult{}
	}
	p.speedtestMu.Lock()
	if p.speedtestRunning {
		p.speedtestMu.Unlock()
		return UploadSpeedResult{}
	}
	currentPubIP := ""
	if p.lastNatProbe != nil {
		currentPubIP = strings.TrimSpace(p.lastNatProbe.PublicIP)
	}
	networkChanged := currentPubIP != "" && p.lastUploadSpeed != nil && p.lastUploadSpeed.PublicIP != "" && currentPubIP != p.lastUploadSpeed.PublicIP
	if !force && !networkChanged && p.lastUploadSpeed != nil && p.lastUploadSpeed.UploadMbps > 0 && time.Since(p.lastUploadSpeed.MeasuredAt) < nodeAutoSpeedtestCooldown {
		cached := *p.lastUploadSpeed
		p.speedtestMu.Unlock()
		return cached
	}
	p.speedtestRunning = true
	p.speedtestMu.Unlock()

	defer func() {
		p.speedtestMu.Lock()
		p.speedtestRunning = false
		p.speedtestMu.Unlock()
	}()

	targets := FetchNodeSpeedtestTargets(endpoint)
	ctx := p.daemonCtx
	if ctx == nil {
		ctx = context.Background()
	}
	res := MeasureNodeUploadSpeed(ctx, targets, defaultSpeedtestDuration)
	if res.PublicIP == "" && currentPubIP != "" {
		res.PublicIP = currentPubIP
	}

	p.speedtestMu.Lock()
	copyRes := res
	p.lastUploadSpeed = &copyRes
	p.speedtestMu.Unlock()

	if res.UploadMbps > 0 {
		a.settings.NodeLastUploadMbps = res.UploadMbps
		a.settings.NodeLastSpeedtestAt = res.MeasuredAt.Unix()
		a.settings.NodeLastSpeedtestIP = res.PublicIP
		if a.settings.path != "" {
			_ = a.settings.save()
		}
	}

	if p.web3NodeSharing && res.UploadMbps > 0 {
		a.sendNodeHeartbeat(p, true)
	}
	return res
}

func buildDesktopDidAuthFields(action, nodeID string, id *identity.Identity) map[string]any {
	if id == nil || len(id.PublicKey) != 65 || len(id.PrivateKey) != 32 {
		return nil
	}
	ts := time.Now().Unix()
	canonical := fmt.Sprintf("flashvcp:desktop:%s:v1|nodeId:%s|nodeAddress:%s|ts:%d",
		action, nodeID, strings.ToLower(strings.TrimSpace(id.Address)), ts)
	sum := sha256.Sum256([]byte(canonical))
	sig, err := id.SignHash(sum[:])
	if err != nil {
		return nil
	}
	return map[string]any{
		"nodeAddress":   id.Address,
		"publicKeyHex":  hex.EncodeToString(id.PublicKey),
		"authTimestamp": ts,
		"authSignature": hex.EncodeToString(sig),
	}
}

func (a *app) unregisterDesktopNode(p *nodeServicePanel) {
	if p == nil || p.activeIdentity == nil {
		return
	}
	addr := p.activeIdentity.Address
	nodeID := "web3-node-" + addr
	if len(addr) >= 10 {
		nodeID = "web3-node-" + addr[2:10]
	}
	endpoint := resolveNodeIngressEndpoint()
	payload := map[string]any{"nodeId": nodeID, "reason": "USER_STOP"}
	for k, v := range buildDesktopDidAuthFields("unregister", nodeID, p.activeIdentity) {
		payload[k] = v
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, endpoint+"/api/v1/node/desktop/unregister", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req); err == nil {
		_ = resp.Body.Close()
	}
}

func (a *app) sendNodeHeartbeat(p *nodeServicePanel, sharing bool) {
	if p.activeIdentity == nil {
		return
	}

	endpoint := resolveNodeIngressEndpoint()
	addr := p.activeIdentity.Address
	nodeID := "web3-node-" + addr
	if len(addr) >= 10 {
		nodeID = "web3-node-" + addr[2:10]
	}

	if !sharing {
		a.unregisterDesktopNode(p)
		return
	}

	// 运行时定时重检：若网络变更为不可穿透（如重启光猫成 Symmetric NAT），立即自退下线并关闭隧道
	natRes := a.runNodeNatAdmissionProbe(p, endpoint)
	if !natRes.Admitted {
		p.web3NodeSharing = false
		p.message = fmt.Sprintf("检测到网络变更为不可穿透（%s），节点已主动注销下线。", natRes.RejectionReason)
		a.stopNodeHeartbeatDaemon(p)
		a.unregisterDesktopNode(p)
		return
	}

	var firstV6 string
	if len(natRes.PublicIPv6List) > 0 {
		firstV6 = natRes.PublicIPv6List[0]
	}

	maxRooms := 3
	if a.nodeYieldEnabled() && (a.nowPlaying || a.pl.Playing()) {
		// 观影优先让路：前台播放音视频时降低并发接单上限
		maxRooms = 1
	}

	payload := map[string]any{
		"nodeId":        nodeID,
		"nodeAddress":   p.activeIdentity.Address,
		"name":          "FlashMusic-Desktop-" + nodeID,
		"platform":      "windows",
		"natType":       natRes.NATType,
		"hasPublicIpv6": natRes.HasPublicIPv6,
		"publicIpv6":    firstV6,
		"publicIpv4":    natRes.PublicIP,
		"capabilities":  natRes.Capabilities,
		"diskBytes":     natRes.AvailableDiskBytes,
		"maxRooms":      maxRooms,
	}
	if p.lkKey != "" && p.lkSecret != "" && p.lkPort > 0 {
		payload["apiKey"] = p.lkKey
		payload["apiSecret"] = p.lkSecret
		payload["port"] = p.lkPort
	}
	if p.edgeStorage != nil && p.edgeStorage.Port() > 0 {
		payload["storagePort"] = p.edgeStorage.Port()
		payload["bytesServed"] = p.edgeStorage.BytesServed()
	}
	if p.lastUploadSpeed != nil && p.lastUploadSpeed.UploadMbps > 0 {
		payload["measuredUploadMbps"] = p.lastUploadSpeed.UploadMbps
	}
	for k, v := range buildDesktopDidAuthFields("register", nodeID, p.activeIdentity) {
		payload[k] = v
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return
	}

	u := endpoint + "/api/v1/node/desktop/register"
	client := &http.Client{Timeout: 5 * time.Second}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err == nil {
		var regResp struct {
			OK          bool              `json:"ok"`
			TunnelToken string            `json:"tunnelToken"`
			Earnings    *nodeTodayBilling `json:"earnings"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&regResp)
		_ = resp.Body.Close()
		if regResp.Earnings != nil {
			p.todayBilling = regResp.Earnings
			if (regResp.Earnings.SubsidyQualified || regResp.Earnings.WelcomeBonusSettled) &&
				(p.entitlementBalance == nil || p.entitlementBalance.RemainingUnits == 0) {
				go a.refreshGoodPayBalance(p)
			}
		}
		if regResp.OK && regResp.TunnelToken != "" && p.natProbeFn == nil && !p.tunnelStarted && p.daemonCtx != nil {
			p.tunnelStarted = true
			_ = startDesktopTunnel(p.daemonCtx, endpoint, nodeID, regResp.TunnelToken)
		}
	}
}

type nodeTodayBilling struct {
	Date                    string  `json:"date"`
	UptimeSec               int     `json:"uptimeSec"`
	UptimeHours             float64 `json:"uptimeHours"`
	ThresholdHours          float64 `json:"thresholdHours"`
	LightUptimeHours        float64 `json:"lightUptimeHours"`
	RemainingSec            int     `json:"remainingSec"`
	TrafficGb               float64 `json:"trafficGb"`
	RelayMinutes            float64 `json:"relayMinutes"`
	SubsidyTier             string  `json:"subsidyTier"`
	SubsidyQualified        bool    `json:"subsidyQualified"`
	SubsidyExclusiveBlocked bool    `json:"subsidyExclusiveBlocked"`
	ExclusiveWinnerName     string  `json:"subsidyExclusiveWinnerName"`
	PoolScaleFactor         float64 `json:"poolScaleFactor"`
	WelcomeBonusSettled     bool    `json:"welcomeBonusSettled"`
	SubsidyGcnh             float64 `json:"subsidyGcnh"`
	TrafficGcnh             float64 `json:"trafficGcnh"`
	RelayGcnh               float64 `json:"relayGcnh"`
	TotalGcnh               float64 `json:"totalGcnh"`
	EstimatedXfb            float64 `json:"estimatedXfb"`
}
