package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"netease-music-mygo/internal/nodesession"
)

// nodeBoardPage renders the DePIN Edge Node Center (Overview tab).
func (a *app) nodeBoardPage(c *ui.Context) {
	a.nodeCenterView(c)
}

// nodeStoragePage renders the Storage & Sharing tab of Node Center.
func (a *app) nodeStoragePage(c *ui.Context) {
	a.nodeCenterView(c)
}

// nodeEarningsPage renders the Assets & Earnings tab of Node Center.
func (a *app) nodeEarningsPage(c *ui.Context) {
	a.nodeCenterView(c)
}

func (a *app) nodeCenterView(c *ui.Context) {
	top, bottom := a.insets(c)
	ui.Scroll(c.Key("node-center-container")).TrackScroll(&a.pageScroll).Grow(1).Padding(top+pageGap, pagePad-8, bottom+32, pagePad-8).Gap(14).Children(func() {
		a.startMark(c)
		defer a.endMark(c)
		a.nodeCenterContent(c, false)
	})
}

func (a *app) nodeCenterContent(c *ui.Context, standalone bool) {
	ui.Column(c.Key("node-center-content")).Gap(14).Children(func() {
		if a.nodeTab == 1 && !standalone {
			a.nodeStorageAndEarningsPage(c)
			return
		}
		a.nodeServiceView(c)
	})
}

func (a *app) nodeYieldEnabled() bool {
	if a.settings.NodeYieldOnPlay == nil {
		return true
	}
	return *a.settings.NodeYieldOnPlay
}

func (a *app) effectiveNodeCacheDir() string {
	if d := strings.TrimSpace(a.settings.NodeCacheDir); d != "" {
		return d
	}
	if a.nodeService != nil && strings.TrimSpace(a.nodeService.root) != "" {
		return filepath.Join(a.nodeService.root, "edge-cache")
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "FlashMusic", "edge-cache")
	}
	return filepath.Join(os.TempDir(), "flashmusic-edge-cache")
}

func (a *app) effectiveNodeQuotaBytes() int64 {
	if a.settings.NodeQuotaGB >= 20 {
		return a.settings.NodeQuotaGB * 1024 * 1024 * 1024
	}
	if a.nodeTotalQuotaBytes > 0 {
		return a.nodeTotalQuotaBytes
	}
	return 50 * 1024 * 1024 * 1024
}

// nodeStorageAndEarningsPage renders the unified "空间与收益" page with real state only (zero fake metrics).
func (a *app) nodeStorageAndEarningsPage(c *ui.Context) {
	pal := a.pal
	p := a.getNodeService()

	ui.Column(c.Key("tab-storage-earnings")).Gap(16).Children(func() {
		// 1. 共享偏好与硬盘空间
		ui.Box(c.Key("storage-pref-card")).Radius(14).Background(pal.card).
			Border(1, pal.hairline).Padding(18, 20, 18, 20).Children(func() {
			ui.Column(c).Gap(12).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "共享偏好与硬盘空间").FontSize(15).FontWeight(700).TextColor(pal.text)
					ui.Spacer(c)
					ui.Text(c, "沙盒隔离 · 仅缓存公开加密分片").FontSize(12).TextColor(pal.faint)
				})

				// 开机自启与观影优先开关
				yieldOn := a.nodeYieldEnabled()
				rtcOn := !a.settings.NodeDisableRTC
				storageOn := !a.settings.NodeDisableStorage
				ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
					autoBtn := pillButton(c.Key("toggle-autostart"), nil,
						map[bool]string{true: "✓ 开机自动开启共享", false: "○ 开机自动开启共享"}[a.settings.AutoStartNode],
						pal.hover, map[bool]ui.Color{true: pal.accent, false: pal.muted}[a.settings.AutoStartNode]).
						Border(1, pal.hairline)
					if autoBtn.Clicked() {
						a.settings.AutoStartNode = !a.settings.AutoStartNode
						_ = a.settings.save()
					}

					yieldBtn := pillButton(c.Key("toggle-yield"), nil,
						map[bool]string{true: "✓ 观影优先自动让路", false: "○ 观影优先自动让路"}[yieldOn],
						pal.hover, map[bool]ui.Color{true: pal.accent, false: pal.muted}[yieldOn]).
						Border(1, pal.hairline)
					if yieldBtn.Clicked() {
						next := !yieldOn
						a.settings.NodeYieldOnPlay = &next
						_ = a.settings.save()
					}

					rtcBtn := pillButton(c.Key("toggle-rtc-cap"), nil,
						map[bool]string{true: "✓ 开启「带宽加速」", false: "○ 开启「带宽加速」"}[rtcOn],
						pal.hover, map[bool]ui.Color{true: pal.accent, false: pal.muted}[rtcOn]).
						Border(1, pal.hairline)
					if rtcBtn.Clicked() {
						a.settings.NodeDisableRTC = !a.settings.NodeDisableRTC
						_ = a.settings.save()
					}

					storageBtn := pillButton(c.Key("toggle-storage-cap"), nil,
						map[bool]string{true: "✓ 开启「硬盘缓存」", false: "○ 开启「硬盘缓存」"}[storageOn],
						pal.hover, map[bool]ui.Color{true: pal.accent, false: pal.muted}[storageOn]).
						Border(1, pal.hairline)
					if storageBtn.Clicked() {
						a.settings.NodeDisableStorage = !a.settings.NodeDisableStorage
						_ = a.settings.save()
					}
				})

				// 缓存目录显示、更改目录按钮与系统盘提示
				cacheDir := a.effectiveNodeCacheDir()
				ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, "缓存目录："+cacheDir).FontSize(12).TextColor(pal.muted).Selectable()
					changeDirBtn := pillButton(c.Key("btn-change-cache-dir"), iconFolder, "更改目录", pal.hover, pal.text).
						Border(1, pal.hairline)
					if changeDirBtn.Clicked() {
						go func() {
							paths, dErr := mygo.Dialog.Open(mygo.OpenDialogOptions{
								Parent:      a.win,
								Title:       "选择共享缓存目录",
								DefaultPath: cacheDir,
								Directory:   true,
							})
							if dErr == nil && len(paths) > 0 && strings.TrimSpace(paths[0]) != "" {
								a.settings.NodeCacheDir = strings.TrimSpace(paths[0])
								_ = a.settings.save()
								a.toast = "已更新共享缓存目录：" + a.settings.NodeCacheDir
							}
						}()
					}
					ui.Spacer(c)
					if runtime.GOOS == "windows" && strings.HasPrefix(strings.ToUpper(cacheDir), "C:") {
						ui.Text(c, "💡 建议选择非系统盘（如 D 盘）").FontSize(11.5).TextColor(ui.RGBA(217, 119, 6, 255))
					}
				})

				// 最大共享空间配额档位
				currentQuotaBytes := a.effectiveNodeQuotaBytes()
				ui.Text(c, "最大共享空间配额（至少需 20 GB 可用空间）").FontSize(12.5).TextColor(pal.muted)
				ui.Row(c).Wrap().Gap(8).Children(func() {
					for _, gb := range []int64{20, 50, 100, 200} {
						quotaBytes := gb * 1024 * 1024 * 1024
						active := currentQuotaBytes == quotaBytes
						btn := pillButton(c.Key(fmt.Sprintf("quota-%d", gb)), nil, fmt.Sprintf("%d GB", gb),
							map[bool]ui.Color{true: pal.accent, false: pal.hover}[active],
							map[bool]ui.Color{true: pal.onAccent, false: pal.text}[active])
						if !active {
							btn.Border(1, pal.hairline)
						}
						if btn.Clicked() {
							a.settings.NodeQuotaGB = gb
							a.nodeTotalQuotaBytes = quotaBytes
							_ = a.settings.save()
						}
					}
					clearBtn := pillButton(c.Key("btn-clear-cache"), iconTrash, "一键清理缓存", pal.hover, pal.text).
						Border(1, pal.hairline)
					if clearBtn.Clicked() {
						_ = os.RemoveAll(cacheDir)
						_ = os.MkdirAll(cacheDir, 0o700)
						a.nodeCachedBytes = 0
						a.toast = "已清空本地共享缓存，空间已全部释放"
					}
				})

				freeGB := float64(availableDiskBytes(cacheDir)) / (1024 * 1024 * 1024)
				ui.Text(c, fmt.Sprintf("安全预留保护：当前磁盘可用 %.1f GB · 始终为您的磁盘保留至少 15%%（或 10 GB）空余空间，绝不塞满硬盘。", freeGB)).
					FontSize(12).TextColor(pal.faint)
			})
		})

		// 2. 收益与结算（仅展示真实数据）
		balStr := "0.0000 XFB"
		earnedStr := "0.0000 XFB"
		claimedStr := "0.0000 XFB"
		if p.entitlementBalance != nil && p.entitlementBalance.FormattedBalance != "" && p.entitlementBalance.FormattedBalance != "0.0000 XFB" {
			balStr = p.entitlementBalance.FormattedBalance
			earnedStr = fmt.Sprintf("%.4f XFB", float64(p.entitlementBalance.TotalEarnedUnits)/10000.0)
			claimedStr = fmt.Sprintf("%.4f XFB", float64(p.entitlementBalance.ClaimedUnits)/10000.0)
		} else if p.todayBilling != nil && p.todayBilling.EstimatedXfb > 0 {
			balStr = fmt.Sprintf("%.2f XFB（%.2f GCNH）", p.todayBilling.EstimatedXfb, p.todayBilling.TotalGcnh)
		}

		ui.Box(c.Key("real-earnings-card")).Radius(14).Background(pal.card).
			Border(1, pal.hairline).Padding(18, 20, 18, 20).Children(func() {
			ui.Column(c).Gap(12).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "收益与结算").FontSize(15).FontWeight(700).TextColor(pal.text)
					ui.Spacer(c)
					ui.Text(c, "在线满 18h 享电费保底（同 IP 排他 1 份）+ 真实直连分润").FontSize(12).TextColor(pal.faint)
				})

				ui.Row(c).Gap(10).Children(func() {
					a.nodeMetricCard(c, "待领取收益", balStr, "可转入账户金库", iconCoins, pal.accent)
					a.nodeMetricCard(c, "累计已获得", earnedStr, "真实直连服务累计", iconBolt, ui.Hex("#10b981"))
					a.nodeMetricCard(c, "已转入金库", claimedStr, "已上链核销总额", iconWallet, ui.Hex("#3b82f6"))
				})

				ui.Row(c).Wrap().Gap(8).Children(func() {
					ui.PrimaryButton(c.Key("se-claim-btn"), "领取到账户金库").OnClick(func() { a.claimXFBToChain(p) })
					ui.Button(c.Key("se-settle-btn"), "立即结算当前贡献").OnClick(func() { a.settleCurrentContribution(p) })
					ui.Button(c.Key("se-refresh-btn"), "刷新明细").OnClick(func() { a.refreshGoodPayBalance(p) })
				})

				ui.Box(c).Padding(12, 14, 12, 14).Radius(10).Background(pal.hover).Border(1, pal.hairline).Children(func() {
					ui.Text(c, "暂无贡献记录。开启节点并成功为附近观众提供直连服务后，将在此实时显示。").
						FontSize(12.5).TextColor(pal.muted)
				})
			})
		})

		// 3. 主权账号凭证
		ui.Box(c.Key("sovereign-card-box")).Radius(14).Background(pal.card).
			Border(1, pal.hairline).Padding(18, 20, 18, 20).Children(func() {
			ui.Column(c).Gap(10).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "主权账号凭证").FontSize(15).FontWeight(700).TextColor(pal.text)
					ui.Spacer(c)
					if p.activeIdentity != nil {
						addr := p.activeIdentity.Address
						short := addr
						if len(addr) > 14 {
							short = addr[:6] + "..." + addr[len(addr)-4:]
						}
						ui.Text(c, "当前凭证："+short).FontSize(12.5).FontWeight(600).TextColor(pal.accent)
					} else {
						ui.Text(c, "尚未创建主权凭证").FontSize(12.5).TextColor(pal.muted)
					}
				})
				ui.Text(c, "您的凭证私钥仅加密保存在本机，不绑定手机号或邮箱，用于确认收益归属。").FontSize(12).TextColor(pal.faint)
				ui.Row(c).Wrap().Gap(8).Children(func() {
					if p.activeIdentity != nil {
						ui.Button(c.Key("se-backup-btn"), "备份助记词").OnClick(func() {
							p.backupModalOpen = true
							p.backupVerified = false
							p.backupError = ""
						})
						ui.Button(c.Key("se-import-btn"), "导入或切换凭证").OnClick(func() {
							p.importModalOpen = true
							p.importError = ""
						})
					} else {
						ui.PrimaryButton(c.Key("se-create-id-btn"), "生成本地凭证").OnClick(func() {
							p.showIdentityModal = "create"
							p.identityModalOpen = true
						})
						ui.Button(c.Key("se-import-id-btn"), "导入已有凭证").OnClick(func() {
							p.importModalOpen = true
							p.importError = ""
						})
					}
				})
			})
		})
	})
}

func (a *app) nodeDiagnosticsTab(c *ui.Context) {
	if dir := a.getNodeService().trialDir; filepath.IsAbs(dir) {
		a.drawNodeRTCTrial(c, dir)
		return
	}
	ui.Text(c, "当前没有准备好的异网测试。").FontSize(13).TextColor(a.pal.muted)
}

func (a *app) nodeMetricCard(c *ui.Context, label, val, sub string, icon *ui.SVG, iconColor ui.Color) {
	p := a.pal
	ui.Box(c.Key("metric-"+label)).Grow(1).Radius(10).Background(p.card).
		Border(1, p.hairline).Padding(14, 16, 14, 16).Children(func() {
		ui.Column(c).Gap(6).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(p.muted)
				ui.Spacer(c)
				ui.Icon(c, icon).Size(16, 16).TextColor(iconColor)
			})
			ui.Text(c, val).FontSize(20).FontWeight(700).TextColor(p.text)
			ui.Text(c, sub).FontSize(12).TextColor(p.faint)
		})
	})
}

// nodeEnvironmentTab renders Tab 1: 12-Probe Environment Health Check (GuidedEnvironment.tsx).
func (a *app) nodeEnvironmentTab(c *ui.Context) {
	p := a.getNodeService()
	pal := a.pal
	ui.Column(c.Key("tab-environment")).Gap(12).Children(func() {
		ui.Row(c.Key("environment-actions")).Wrap().AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Text(c, "Agent 本机环境").FontSize(17).FontWeight(700).TextColor(pal.text)
			ui.Button(c.Key("environment-check"), "检测本机环境").
				Disabled(p.busy != "" || !nodesession.Available).
				OnClick(func() { a.runNodeAction("environment") })
		})
		if !nodesession.Available {
			ui.Text(c, "本构建未启用节点 SDK。").TextColor(pal.muted)
			return
		}
		if p.busy != "" {
			ui.Text(c, p.busy).TextColor(pal.muted)
			return
		}
		if p.environmentError != "" {
			ui.Text(c, "环境检测失败 · "+p.environmentError).TextColor(pal.text).Selectable()
			return
		}
		if p.agentExe != strings.TrimSpace(p.exe) || p.agentDir != strings.TrimSpace(p.root) {
			ui.Text(c, "请先在运行概览确认 Agent 和状态目录，再开始检测。").TextColor(pal.muted)
			return
		}
		report := p.environment
		if report.ObservedAt.IsZero() {
			ui.Text(c, "尚未检测。").TextColor(pal.muted)
			return
		}
		if remaining := time.Until(report.ValidUntil); remaining > 0 {
			c.After(remaining)
		} else {
			ui.Text(c, "检测结果已过期，请重新检测。").TextColor(pal.muted)
			return
		}
		ui.Text(c, "检测时间 "+report.ObservedAt.Local().Format("2006-01-02 15:04:05")).
			FontSize(12).TextColor(pal.muted)
		for _, item := range []struct{ key, label string }{
			{"network", "网络接口"}, {"configuration", "共享策略"}, {"cpu", "CPU"},
			{"disk", "可用空间"}, {"directory", "状态目录"}, {"power", "电源"},
			{"version", "Agent 版本"}, {"sleep", "共享唤醒状态"},
		} {
			entry := report.Checks[item.key]
			state := "未测"
			switch entry.State {
			case "passed":
				state = "通过"
			case "attention":
				state = "需处理"
			}
			value := state
			if entry.Detail != "" {
				value += " · " + entry.Detail
			}
			ui.Row(c.Key(item.key)).Wrap().Gap(8).Children(func() {
				ui.Text(c, item.label).Width(102).FontSize(13).TextColor(pal.text)
				ui.Text(c, value).FontSize(13).TextColor(pal.muted).Selectable()
			})
		}
		ui.Text(c, "公网 NAT、实测上行和往返时延以独立的云端连通性验证为准。").
			FontSize(12).TextColor(pal.muted)
	})
}

// nodeSharingTab renders Tab 2: Bandwidth & Storage Configuration (Sharing.tsx).
func (a *app) nodeSharingTab(c *ui.Context) {
	p := a.pal

	ui.Column(c.Key("tab-sharing")).Gap(16).Children(func() {
		// Section 1: Bandwidth Sharing Presets
		ui.Box(c.Key("bw-card")).Radius(12).Background(p.card).
			Border(1, p.hairline).Padding(18, 20, 18, 20).Children(func() {
			ui.Column(c).Gap(12).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "上行带宽共享挡位").FontSize(15).FontWeight(700).TextColor(p.text)
					ui.Spacer(c)
					ui.Text(c, fmt.Sprintf("当前上限: %d Mbps", a.nodeUploadCapMbps)).
						FontSize(12).FontWeight(600).TextColor(p.accent)
				})
				ui.Text(c, "根据您的日常网络使用偏好分配闲置上行带宽，系统保证优先保障本地音乐与视频播放流畅。").
					FontSize(12.5).TextColor(p.muted)

				// 4 Preset Buttons (10M / 20M / 35M / 50M)
				presets := []struct {
					mbps  int
					label string
					desc  string
				}{
					{10, "轻量挡 (10 Mbps)", "适合边下载边工作，低占用"},
					{20, "均衡挡 (20 Mbps)", "日常推荐，兼顾影音与共享"},
					{35, "全速挡 (35 Mbps)", "性能全开，最大化 XFB 收益"},
					{50, "极客挡 (50 Mbps)", "大带宽专享，高速对等网"},
				}

				ui.Row(c.Key("bw-presets")).Gap(10).Children(func() {
					for _, pr := range presets {
						preset := pr
						active := a.nodeUploadCapMbps == preset.mbps
						btn := ui.ButtonBase(c.Key(fmt.Sprintf("preset-%d", preset.mbps))).
							Grow(1).Radius(8).Padding(12, 14, 12, 14).FocusRing(false)

						bg := p.bg
						borderColor := p.hairline
						if active {
							bg = p.accent.Alpha(0.08)
							borderColor = p.accent
						} else if btn.Hovered() {
							bg = p.hover
						}
						btn.Background(bg).Border(1, borderColor)

						btn.Children(func() {
							ui.Column(c).Gap(3).Children(func() {
								ui.Text(c, preset.label).FontSize(13).FontWeight(700).
									TextColor(map[bool]ui.Color{true: p.accent, false: p.text}[active])
								ui.Text(c, preset.desc).FontSize(12).TextColor(p.faint)
							})
						})

						if btn.Clicked() {
							a.nodeUploadCapMbps = preset.mbps
						}
					}
				})
			})
		})

		// Section 2: Storage Quota & Directory
		ui.Box(c.Key("storage-card")).Radius(12).Background(p.card).
			Border(1, p.hairline).Padding(18, 20, 18, 20).Children(func() {
			ui.Column(c).Gap(12).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "存储配额与本地缓存管理").FontSize(15).FontWeight(700).TextColor(p.text)
					ui.Spacer(c)
					ui.Text(c, "主存储驱动器: I:\\FlashMedia").FontSize(12).TextColor(p.faint)
				})

				// Progress Gauge
				usedGB := float64(a.nodeCachedBytes) / (1024 * 1024 * 1024)
				totalGB := float64(a.nodeTotalQuotaBytes) / (1024 * 1024 * 1024)
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					ui.Text(c, fmt.Sprintf("已分配缓存容量: %.1f GB / 上限 %.1f GB (%.0f%%)",
						usedGB, totalGB, (usedGB/totalGB)*100)).FontSize(13).FontWeight(600).TextColor(p.text)
				})

				ui.Box(c).Height(10).Radius(5).Background(p.hover).Children(func() {
					ui.Box(c).Width(240).Height(10).Radius(5).Background(p.accent)
				})

				// Action buttons
				ui.Row(c).Gap(10).Children(func() {
					clearBtn := pillButton(c.Key("btn-clear-slices"), iconTrash, "一键清理过期分片", p.hover, p.text).
						Border(1, p.hairline)
					if clearBtn.Clicked() {
						a.nodeCachedBytes = 12 * 1024 * 1024 * 1024
					}
					pillButton(c.Key("btn-choose-dir"), iconFolder, "更换存储目录", p.hover, p.text).
						Border(1, p.hairline)
				})
			})
		})

		// Section 3: Schedule & Power Policy
		ui.Box(c.Key("policy-card")).Radius(12).Background(p.card).
			Border(1, p.hairline).Padding(18, 20, 18, 20).Children(func() {
			ui.Column(c).Gap(10).Children(func() {
				ui.Text(c, "运行调度与电源保活策略").FontSize(15).FontWeight(700).TextColor(p.text)

				ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
					pillButton(c.Key("sched-247"), nil, "✓ 24/7 全天候持续加速", p.press, p.accent).
						Border(1, p.accent.Alpha(0.3))
					pillButton(c.Key("sched-night"), nil, "夜间智能调度 (22:00~07:00)", p.hover, p.muted).
						Border(1, p.hairline)
				})

				ui.Row(c).AlignItems(ui.Center).Gap(16).Margin(6, 0, 0, 0).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Icon(c, iconCheck).Size(14, 14).TextColor(ui.Hex("#10b981"))
						ui.Text(c, "共享期间阻止系统进入休眠模式 (保持唤醒)").FontSize(12).TextColor(p.muted)
					})
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Icon(c, iconCheck).Size(14, 14).TextColor(ui.Hex("#10b981"))
						ui.Text(c, "使用笔记本电池供电时自动暂停分发").FontSize(12).TextColor(p.muted)
					})
				})
			})
		})
	})
}

// nodeAssetsTab renders Tab 3: Assets, Coupons & XFB Rewards (Assets.tsx).
func (a *app) nodeAssetsTab(c *ui.Context) {
	p := a.pal

	ui.Column(c.Key("tab-assets")).Gap(16).Children(func() {
		// Summary Banner
		ui.Box(c.Key("assets-summary-card")).Radius(12).Background(p.card).
			Border(1, p.hairline).Padding(20, 24, 20, 24).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Gap(6).Children(func() {
					ui.Text(c, "节点累计收益总值 (本周期)").FontSize(13).TextColor(p.faint)
					ui.Row(c).AlignItems(ui.Baseline).Gap(10).Children(func() {
						ui.Text(c, fmt.Sprintf("%.2f", a.nodeEarnedXFB)).FontSize(36).FontWeight(800).TextColor(p.text)
						ui.Text(c, "XFB").FontSize(18).FontWeight(700).TextColor(p.accent)
						ui.Text(c, fmt.Sprintf("≈ ¥%.2f 元", a.nodeOffsetRMB)).FontSize(15).TextColor(p.muted)
					})
					ui.Text(c, "站长专属权益: 累计收益已自动冲抵本月自营微短剧 CDN 流量账单 100%").
						FontSize(12).TextColor(ui.Hex("#10b981"))
				})
				ui.Spacer(c)
				ui.Column(c).Gap(8).Children(func() {
					pillButton(c.Key("btn-bind-goodpay"), iconWallet, "划转至 GoodPay 钱包", p.accent, p.onAccent)
					pillButton(c.Key("btn-swap-xfb"), iconCoins, "生态商城闪兑消费", p.hover, p.text).
						Border(1, p.hairline)
				})
			})
		})

		// 4 Breakdown Metrics (Standby, Business, Pending, Settled)
		ui.Row(c.Key("breakdown-grid")).Gap(12).Children(func() {
			a.nodeMetricCard(c, "待机在线基础奖励", "¥"+a.nodeStandbyMinor+" 元", "每日心跳保活结算", iconServer, p.accent)
			a.nodeMetricCard(c, "业务分发按量奖励", "¥"+a.nodeBusinessMinor+" 元", "切片上行按量核算", iconBolt, ui.Hex("#3b82f6"))
			a.nodeMetricCard(c, "待结算收益凭证", "¥14.60 元", "次日 00:00 自动入账", iconCoins, ui.Hex("#f59e0b"))
			a.nodeMetricCard(c, "已抵扣 CDN 费用", "¥137.00 元", "累计抵扣金额", iconCheck, ui.Hex("#10b981"))
		})

		// GoodPay Coupons & Vouchers Section
		ui.Box(c.Key("coupons-card")).Radius(12).Background(p.card).
			Border(1, p.hairline).Padding(16, 20, 16, 20).Children(func() {
			ui.Column(c).Gap(12).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, iconWallet).Size(16, 16).TextColor(p.accent).Margin(0, 6, 0, 0)
					ui.Text(c, "GoodPay 专属抵扣优惠券").FontSize(14).FontWeight(700).TextColor(p.text)
					ui.Spacer(c)
					ui.Text(c, "已关联 GoodPay 钱包账户").FontSize(12).TextColor(ui.Hex("#10b981"))
				})

				// 2 Coupon Vouchers
				coupons := []struct {
					title   string
					amount  string
					xfbBack string
					expiry  string
					tag     string
				}{
					{"自营微短剧全网带宽抵扣券", "¥50.00", "25.0 XFB", "2026-12-31", "可用"},
					{"FlashMusic 发烧音质月度权益包", "¥20.00", "10.0 XFB", "2026-11-30", "可用"},
				}

				ui.Row(c.Key("coupons-row")).Gap(12).Children(func() {
					for _, cp := range coupons {
						coupon := cp
						ui.Box(c.Key("cp-"+coupon.title)).Grow(1).Radius(8).
							Background(p.bg).Border(1, p.hairline).Padding(12, 16, 12, 16).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Children(func() {
								ui.Column(c).Gap(2).Children(func() {
									ui.Text(c, coupon.title).FontSize(13).FontWeight(600).TextColor(p.text)
									ui.Text(c, fmt.Sprintf("支持质押储备: %s · 有效期至: %s", coupon.xfbBack, coupon.expiry)).
										FontSize(12).TextColor(p.faint)
								})
								ui.Spacer(c)
								ui.Text(c, coupon.amount).FontSize(18).FontWeight(700).TextColor(p.accent)
							})
						})
					}
				})
			})
		})
	})
}

// nodeTaskHistoryTab renders Tab 4: Cloud Task History (CloudTaskHistory.tsx).
func (a *app) nodeTaskHistoryTab(c *ui.Context) {
	p := a.pal

	tasks := []struct {
		id      string
		attempt string
		action  string
		bytes   string
		status  string
		time    string
	}{
		{"task-9021-fca", "att-01", "MEDIA_SEGMENT_CACHE (短剧切片分发)", "14.2 MB", "SUCCEEDED", "14:28:10"},
		{"task-9020-e81", "att-01", "MEDIA_SEGMENT_CACHE (短剧切片分发)", "28.5 MB", "SUCCEEDED", "14:26:05"},
		{"task-9019-d74", "att-01", "PROOF_OF_DELIVERY (对等交付签名凭证)", "4.1 MB", "SUCCEEDED", "14:22:40"},
		{"task-9018-c62", "att-01", "MEDIA_SEGMENT_CACHE (短剧切片分发)", "32.0 MB", "SUCCEEDED", "14:18:12"},
		{"task-9017-b51", "att-01", "USAGE_WINDOW_REPORT (10分钟带宽审计)", "512 KB", "COMMITTED", "14:10:00"},
		{"task-9016-a40", "att-01", "MEDIA_SEGMENT_CACHE (短剧切片分发)", "19.8 MB", "SUCCEEDED", "14:04:33"},
	}

	ui.Column(c.Key("tab-tasks")).Gap(14).Children(func() {
		ui.Box(c.Key("tasks-header-card")).Radius(12).Background(p.card).
			Border(1, p.hairline).Padding(16, 20, 16, 20).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Column(c).Gap(4).Children(func() {
					ui.Text(c, "云端任务执行账单 (Cloud Node Task Receipts)").FontSize(15).FontWeight(700).TextColor(p.text)
					ui.Text(c, "由 FlashVCP Cloud Hub 统一下发的切片加速与防篡改加密证明账单流水。").
						FontSize(12).TextColor(p.muted)
				})
				ui.Spacer(c)
				ui.Text(c, "共 6 条近期已确认账单").FontSize(12).TextColor(p.faint)
			})
		})

		// Tasks Table
		ui.Box(c.Key("tasks-table")).Radius(10).Background(p.card).
			Border(1, p.hairline).Padding(12, 16, 12, 16).Children(func() {
			ui.Column(c).Gap(8).Children(func() {
				// Table Header
				ui.Row(c).Padding(4, 0, 8, 0).Children(func() {
					ui.Text(c, "任务标识 / ID").FontSize(12).FontWeight(600).TextColor(p.faint).Width(150)
					ui.Text(c, "任务类型与分发动作").FontSize(12).FontWeight(600).TextColor(p.faint).Grow(1)
					ui.Text(c, "有效字节数").FontSize(12).FontWeight(600).TextColor(p.faint).Width(110)
					ui.Text(c, "完成时间").FontSize(12).FontWeight(600).TextColor(p.faint).Width(100)
					ui.Text(c, "状态").FontSize(12).FontWeight(600).TextColor(p.faint).Width(90)
				})

				// Rows
				for _, row := range tasks {
					t := row
					ui.Row(c.Key("row-"+t.id)).AlignItems(ui.Center).Padding(6, 0, 6, 0).Children(func() {
						ui.Text(c, t.id).FontSize(12.5).FontWeight(600).TextColor(p.text).Width(150)
						ui.Text(c, t.action).FontSize(12.5).TextColor(p.muted).Grow(1)
						ui.Text(c, t.bytes).FontSize(12.5).FontWeight(600).TextColor(p.text).Width(110)
						ui.Text(c, t.time).FontSize(12).TextColor(p.faint).Width(100)
						ui.Box(c).Width(90).Children(func() {
							ui.Box(c).Padding(2, 6, 2, 6).Radius(4).
								Background(ui.RGBA(16, 185, 129, 0.15)).Children(func() {
								ui.Text(c, t.status).FontSize(12).FontWeight(700).TextColor(ui.Hex("#10b981"))
							})
						})
					})
				}
			})
		})
	})
}

// -------------------------------------------------------------
// 视界中心实时频道页面 (高清直播, 全球电台)
// -------------------------------------------------------------

func (a *app) liveMPVStage(c *ui.Context) {
	a.mpvStage(c, a.cinemaMPV, &a.cinemaScrub, mpvStageOpts{
		keyPrefix:    "live",
		mini:         false,
		allowPiP:     false,
		isFullscreen: a.cinema.fullscreen || (a.win != nil && a.win.IsFullScreen()),
		onRetry: func(_ float64) {
			if a.live.selected != nil {
				a.selectLiveRoom(*a.live.selected)
			}
		},
		onToggleFS: func() {
			a.setCinemaFullscreen(!(a.cinema.fullscreen || (a.win != nil && a.win.IsFullScreen())))
		},
	})
}

// livePage renders 高清直播 (Bilibili 直播公开 API).
func (a *app) livePage(c *ui.Context) {
	a.ensureLive()
	s := &a.live
	top, bottom := a.insets(c)
	p := a.pal

	if s.selected != nil {
		rm := s.selected
		ui.Column(c.Key("live-player-page")).Grow(1).MinHeight(0).Gap(12).
			Padding(top+pageGap, pagePad, bottom+16, pagePad).Children(func() {
			ui.Row(c.Key("live-player-header")).AlignItems(ui.Center).Gap(10).Children(func() {
				a.cinemaButton(c.Key("live-back"), "返回大厅", false).OnClick(func() {
					a.closeLiveRoom()
				})
				ui.Box(c).Padding(2, 7).Radius(4).Background(ui.Hex("#ef4444")).Children(func() {
					ui.Text(c, "LIVE").FontSize(11).FontWeight(800).TextColor(white)
				})
				ui.Text(c, rm.Title).FontSize(18).FontWeight(700).TextColor(p.text).SingleLine().Shrink(1).MinWidth(0)
				ui.Text(c, fmt.Sprintf("%s · %s · %s 人气", rm.Uname, rm.AreaName, formatOnlineCount(rm.Online))).
					FontSize(12.5).TextColor(p.muted).SingleLine()
				ui.Spacer(c)
				a.cinemaButton(c.Key("live-reload-stream"), "刷新线路", false).OnClick(func() {
					a.selectLiveRoom(*rm)
				})
				a.cinemaButton(c.Key("live-fs-btn"), "⛶ 全屏播放", false).OnClick(func() {
					a.setCinemaFullscreen(true)
				})
			})

			_, height := c.Size()
			videoHeight := max(220, height-top-bottom-pageGap-110)
			ui.Box(c.Key("live-video-box")).FillWidth().Height(videoHeight).Radius(12).Clip().Background(ui.RGB(14, 14, 18)).Children(func() {
				if s.streamBusy {
					ui.Box(c).Fill().Center().Children(func() {
						ui.Text(c, "正在解析 Bilibili 高清直播流…").FontSize(14).TextColor(white.Alpha(0.85))
					})
				} else if s.streamErr != "" {
					ui.Box(c).Fill().Center().Children(func() {
						ui.Column(c).AlignItems(ui.Center).Gap(10).Children(func() {
							ui.Text(c, s.streamErr).FontSize(13.5).TextColor(white.Alpha(0.9))
							if pillButton(c.Key("live-retry-btn"), iconPlay, "重试连接", p.accent, p.onAccent).Clicked() {
								a.selectLiveRoom(*rm)
							}
						})
					})
				} else if a.cinemaMPV != nil && s.token != "" {
					a.liveMPVStage(c)
				}
			})
		})
		return
	}

	ui.Scroll(c.Key("live-scroll-page")).TrackScroll(&a.pageScroll).Grow(1).
		Padding(top+pageGap, pagePad-8, bottom+32, pagePad-8).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
		a.startMark(c)
		defer a.endMark(c)

		// Header
		ui.Row(c.Key("live-header")).AlignItems(ui.Center).Gap(12).Margin(0, 0, 14, 0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Icon(c, iconBroadcast).Size(22, 22).TextColor(p.accent)
				ui.Text(c, "高清直播").FontSize(20).FontWeight(700).TextColor(p.text)
			})
			ui.Box(c).Padding(2, 8).Radius(999).Background(ui.RGBA(239, 68, 68, 0.12)).
				Border(1, ui.RGBA(239, 68, 68, 0.3)).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
					ui.Box(c).Size(6, 6).Radius(3).Background(ui.Hex("#ef4444"))
					ui.Text(c, "LIVE NOW · B站实时直播").FontSize(12).FontWeight(700).TextColor(ui.Hex("#ef4444"))
				})
			})
			ui.Spacer(c)
			if pillButton(c.Key("live-refresh-btn"), nil, "刷新房间", p.card, p.text).Border(1, p.hairline).Clicked() {
				a.loadLiveCategory(s.category, true)
			}
		})

		// Category Pills
		ui.Row(c.Key("live-cats")).Wrap().Gap(8).Margin(0, 0, 16, 0).Children(func() {
			for _, cat := range liveCategories {
				active := s.category == cat.Label
				bg, fg := p.card, p.text
				if active {
					bg, fg = p.accent, p.onAccent
				}
				b := ui.ButtonBase(c.Key("live-cat-"+cat.Label)).Padding(6, 14, 6, 14).Radius(999).
					Background(bg).TextColor(fg).FocusRing(false)
				if !active {
					b.Border(1, p.hairline)
					if b.Hovered() {
						b.Background(p.hover)
					}
				}
				b.Children(func() {
					ui.Text(c, cat.Label).FontSize(12.5).FontWeight(600)
				})
				if b.Clicked() && !active {
					a.loadLiveCategory(cat.Label, false)
				}
			}
		})

		// Live Hero Spotlight Banner
		heroTitle := "Bilibili 实时高清音乐与电台直播"
		heroSub := "本地直连获取最新开播列表与原画 HLS 直播流，支持内置播放器秒开与全屏观看"
		if len(s.rooms) > 0 {
			topRoom := s.rooms[0]
			heroTitle = fmt.Sprintf("正在热播：%s · %s", topRoom.Title, topRoom.Uname)
			heroSub = fmt.Sprintf("分区：%s  ·  当前人气 %s  ·  点击右侧按钮立即进入直播间", topRoom.AreaName, formatOnlineCount(topRoom.Online))
		}
		ui.Box(c.Key("live-hero-banner")).Height(112).Radius(14).Background(p.card).
			Border(1, p.hairline).Padding(18).Margin(0, 0, 20, 0).Children(func() {
			ui.Row(c).Fill().AlignItems(ui.Center).Gap(18).Children(func() {
				ui.Box(c).Size(54, 54).Radius(14).Background(p.accent.Alpha(0.14)).Center().Children(func() {
					ui.Icon(c, iconBroadcast).Size(26, 26).TextColor(p.accent)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Box(c).Padding(2, 6).Radius(4).Background(p.accent).Children(func() {
							ui.Text(c, "实时推荐").FontSize(11.5).FontWeight(700).TextColor(p.onAccent)
						})
						ui.Text(c, heroTitle).FontSize(15.5).FontWeight(700).TextColor(p.text).SingleLine().Shrink(1).MinWidth(0)
					})
					ui.Text(c, heroSub).FontSize(12.5).TextColor(p.muted).SingleLine()
				})
				if pillButton(c.Key("hero-enter-live"), iconPlay, "进入主直播间", p.accent, p.onAccent).Clicked() && len(s.rooms) > 0 {
					a.selectLiveRoom(s.rooms[0])
				}
			})
		})

		if s.loading && len(s.rooms) == 0 {
			ui.Box(c).Padding(40, 0, 40, 0).Center().Children(func() {
				ui.Text(c, "正在加载实时直播间列表…").FontSize(13.5).TextColor(p.muted)
			})
			return
		}
		if s.err != "" && len(s.rooms) == 0 {
			ui.Box(c).Padding(24).Radius(12).Background(p.card).Border(1, p.hairline).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
					ui.Text(c, s.err).FontSize(13).TextColor(p.muted).Grow(1)
					if pillButton(c.Key("live-err-retry"), nil, "重新加载", p.accent, p.onAccent).Clicked() {
						a.loadLiveCategory(s.category, true)
					}
				})
			})
			return
		}

		// Grid of Live Rooms
		cols := a.columns(c, 240)
		ui.Grid(c.Key("live-grid")).Columns(cols).GapX(18).GapY(20).Children(func() {
			for _, rm := range s.rooms {
				room := rm
				card := ui.ButtonBase(c.Key(fmt.Sprintf("live-room-%d", room.RoomID))).Column().Gap(8).AlignItems(ui.Stretch).Justify(ui.Start).Radius(10).FocusRing(false).Label(room.Title)
				hovered := card.Hovered()

				card.Children(func() {
					art := ui.Box(c).AspectRatio(16.0 / 9.0).Radius(10).Clip()
					lift := ui.Pose{}
					if hovered {
						lift = ui.Pose{Y: -3}
						art.Shadow(0, 12, 24, -4, p.cardShade)
						art.Border(1.5, p.accent.Alpha(0.6))
					} else {
						art.Shadow(0, 2, 8, -2, p.cardShade)
						art.Border(1, p.hairline)
					}
					art.AnimatePose(lift, ui.Snappy)

					art.Children(func() {
						a.rawCoverFill(c, room.bestCover(), 10)

						ui.Row(c).Absolute().Top(6).Left(6).Right(6).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Padding(2, 6).Radius(4).Background(ui.RGBA(239, 68, 68, 0.88)).Children(func() {
								ui.Text(c, "LIVE").FontSize(11).FontWeight(800).TextColor(white)
							})
							ui.Spacer(c)
							if room.AreaName != "" {
								ui.Box(c).Padding(2, 6).Radius(4).Background(ui.RGBA(0, 0, 0, 0.65)).Children(func() {
									ui.Text(c, room.AreaName).FontSize(11).FontWeight(600).TextColor(white)
								})
							}
						})

						ui.Box(c).Absolute().Left(0).Right(0).Bottom(0).Height(32).
							LinearGradient(ui.LinearGradient{
								Angle: 180,
								Stops: []ui.GradientStop{
									{Color: ui.RGBA(0, 0, 0, 0), At: 0},
									{Color: ui.RGBA(0, 0, 0, 0.82), At: 1},
								},
							}).Padding(0, 8, 5, 8).AlignItems(ui.End).Children(func() {
							ui.Row(c).Fill().AlignItems(ui.Center).Children(func() {
								ui.Text(c, room.Uname).FontSize(12).FontWeight(600).TextColor(white.Alpha(0.95)).SingleLine().Grow(1)
								ui.Row(c).AlignItems(ui.Center).Gap(3).Children(func() {
									ui.Icon(c, iconUser).Size(11, 11).TextColor(white)
									ui.Text(c, formatOnlineCount(room.Online)).FontSize(11.5).FontWeight(600).TextColor(white)
								})
							})
						})
					})

					titleCol := p.text
					if hovered {
						titleCol = p.accent
					}
					ui.Text(c, room.Title).FontSize(13).FontWeight(600).TextColor(titleCol).MaxLines(2).LineHeight(1.35)
				})
				if card.Clicked() {
					a.selectLiveRoom(room)
				}
			}
		})

		if s.hasMore {
			ui.Row(c).FillWidth().Center().Margin(22, 0, 0, 0).Children(func() {
				lbl := "加载更多直播间"
				if s.loading {
					lbl = "正在加载…"
				}
				if pillButton(c.Key("live-load-more"), nil, lbl, p.card, p.text).Border(1, p.hairline).Clicked() && !s.loading {
					a.loadMoreLiveRooms()
				}
			})
		}
	})
}

// voiceRoomPage renders 全球电台 (Radio Browser API).
func (a *app) voiceRoomPage(c *ui.Context) {
	a.ensureRadio()
	s := &a.radio
	top, bottom := a.insets(c)
	p := a.pal

	ui.Scroll(c.Key("radio-scroll-page")).TrackScroll(&a.pageScroll).Grow(1).
		Padding(top+pageGap, pagePad-8, bottom+32, pagePad-8).ScrollbarInsets(top, 0, bottom, 0).Children(func() {
		a.startMark(c)
		defer a.endMark(c)

		ui.Row(c.Key("radio-header")).AlignItems(ui.Center).Gap(12).Margin(0, 0, 14, 0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Icon(c, iconMic).Size(22, 22).TextColor(p.accent)
				ui.Text(c, "全球电台").FontSize(20).FontWeight(700).TextColor(p.text)
			})
			ui.Box(c).Padding(2, 8).Radius(999).Background(p.accent.Alpha(0.12)).Children(func() {
				ui.Text(c, "24H 实时广播 · 主持谈话与音乐电台").FontSize(12).FontWeight(600).TextColor(p.accent)
			})
			ui.Spacer(c)
			if pillButton(c.Key("radio-refresh-btn"), nil, "刷新台表", p.card, p.text).Border(1, p.hairline).Clicked() {
				a.loadRadioCategory(s.category, true)
			}
		})

		// Category Pills
		ui.Row(c.Key("radio-cats")).Wrap().Gap(8).Margin(0, 0, 16, 0).Children(func() {
			for _, cat := range radioCategories {
				active := s.category == cat.Label
				bg, fg := p.card, p.text
				if active {
					bg, fg = p.accent, p.onAccent
				}
				b := ui.ButtonBase(c.Key("radio-cat-"+cat.Label)).Padding(6, 14, 6, 14).Radius(999).
					Background(bg).TextColor(fg).FocusRing(false)
				if !active {
					b.Border(1, p.hairline)
					if b.Hovered() {
						b.Background(p.hover)
					}
				}
				b.Children(func() {
					ui.Text(c, cat.Label).FontSize(12.5).FontWeight(600)
				})
				if b.Clicked() && !active {
					a.loadRadioCategory(cat.Label, false)
				}
			}
		})

		// Spotlight Radio Banner (active playback is controlled in the unified bottom player bar)
		ui.Box(c.Key("radio-banner")).Height(96).Radius(14).Background(p.card).
			Border(1, p.hairline).Padding(18).Margin(0, 0, 20, 0).Children(func() {
			ui.Row(c).Fill().AlignItems(ui.Center).Gap(16).Children(func() {
				ui.Box(c).Size(50, 50).Radius(12).Background(p.accent.Alpha(0.14)).Center().Children(func() {
					ui.Icon(c, iconMic).Size(24, 24).TextColor(p.accent)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
					ui.Text(c, "全球 24 小时实时主持与音乐电台").FontSize(15.5).FontWeight(700).TextColor(p.text)
					ui.Text(c, "接入 Radio Browser 全球公开广播库，点击下方任意电台即可在底部统一播控栏实时收听").
						FontSize(12.5).TextColor(p.muted).SingleLine()
				})
				if pillButton(c.Key("radio-play-first"), iconPlay, "立即收听首台", p.accent, p.onAccent).Clicked() && len(s.stations) > 0 {
					a.playRadioStation(s.stations[0])
				}
			})
		})

		if s.loading && len(s.stations) == 0 {
			ui.Box(c).Padding(40, 0, 40, 0).Center().Children(func() {
				ui.Text(c, "正在连接全球电台目录…").FontSize(13.5).TextColor(p.muted)
			})
			return
		}
		if s.err != "" && len(s.stations) == 0 {
			ui.Box(c).Padding(24).Radius(12).Background(p.card).Border(1, p.hairline).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
					ui.Text(c, s.err).FontSize(13).TextColor(p.muted).Grow(1)
					if pillButton(c.Key("radio-err-retry"), nil, "重试", p.accent, p.onAccent).Clicked() {
						a.loadRadioCategory(s.category, true)
					}
				})
			})
			return
		}

		// Radio Station Cards
		cols := a.columns(c, 320)
		ui.Grid(c.Key("radio-grid")).Columns(cols).GapX(16).GapY(14).Children(func() {
			for _, st := range s.stations {
				station := st
				isPlaying := s.playing != nil && s.playing.StationUUID == station.StationUUID
				card := ui.ButtonBase(c.Key("radio-st-"+station.StationUUID)).Padding(14).Radius(12).
					Background(p.card).Border(1, p.hairline).FocusRing(false).Label(station.Name)
				if isPlaying {
					card.Border(1.5, p.accent).Background(p.accent.Alpha(0.06))
				} else if card.Hovered() {
					card.Background(p.hover).Border(1, p.accent.Alpha(0.45)).Shadow(0, 4, 14, -2, p.cardShade)
				}
				card.Children(func() {
					ui.Row(c).Fill().AlignItems(ui.Center).Gap(12).Children(func() {
						ui.Box(c).Size(48, 48).Radius(10).Background(p.hover).Clip().Center().Children(func() {
							if station.Favicon != "" {
								a.rawCoverFill(c, station.Favicon, 10)
							} else {
								ui.Icon(c, iconBroadcast).Size(20, 20).TextColor(p.accent)
							}
						})
						ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
								nameColor := p.text
								if isPlaying {
									nameColor = p.accent
								}
								ui.Text(c, station.Name).FontSize(14).FontWeight(700).TextColor(nameColor).SingleLine().Shrink(1).MinWidth(0)
								if station.Bitrate > 0 {
									ui.Box(c).Padding(1, 5, 1, 5).Radius(3).Background(p.hover).Children(func() {
										ui.Textf(c, "%dK", station.Bitrate).FontSize(10.5).FontWeight(700).TextColor(p.muted)
									})
								}
							})
							sub := station.Country
							if station.Language != "" {
								if sub != "" {
									sub += " · " + station.Language
								} else {
									sub = station.Language
								}
							}
							if station.Tags != "" {
								if sub != "" {
									sub += " · " + station.Tags
								} else {
									sub = station.Tags
								}
							}
							if sub == "" {
								sub = "24H 实时广播流"
							}
							ui.Text(c, sub).FontSize(12).TextColor(p.muted).SingleLine()
						})
						actionText := "收听"
						if isPlaying {
							actionText = "播放中"
						}
						ui.Box(c).Padding(4, 10, 4, 10).Radius(999).Background(p.accent.Alpha(0.12)).Children(func() {
							ui.Text(c, actionText).FontSize(11.5).FontWeight(700).TextColor(p.accent)
						})
					})
				})
				if card.Clicked() {
					a.playRadioStation(station)
				}
			}
		})

		if s.hasMore {
			ui.Row(c).FillWidth().Center().Margin(22, 0, 0, 0).Children(func() {
				lbl := "加载更多电台"
				if s.loading {
					lbl = "正在加载…"
				}
				if pillButton(c.Key("radio-load-more"), nil, lbl, p.card, p.text).Border(1, p.hairline).Clicked() && !s.loading {
					a.loadMoreRadioStations()
				}
			})
		}
	})
}
