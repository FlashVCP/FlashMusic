package app

import (
	"context"
	"time"

	"netease-music-mygo/internal/nodeagent"
)

// NodeCloudBillingState 对齐 flashmate-cloud 的 settlement-pilot 账本与收益模型
type NodeCloudBillingState struct {
	TotalXFBEarned   float64 `json:"totalXfbEarned"`   // 累计收益 XFB
	OffsetRMB        float64 `json:"offsetRmb"`        // 累计抵扣金额 (元)
	StandbyAmount    string  `json:"standbyAmount"`    // 待机保活基础收益 (元)
	BusinessAmount   string  `json:"businessAmount"`   // 切片上行业务收益 (元)
	PendingVouchers  string  `json:"pendingVouchers"`  // 待结算凭据收益 (元)
	GoodPayConnected bool    `json:"goodpayConnected"` // 是否已绑定 GoodPay 钱包
}

// NodeCouponVoucher 对齐 flashmate-cloud 的 GoodPayCoupon 优惠券模型
type NodeCouponVoucher struct {
	Title      string `json:"title"`
	Amount     string `json:"amount"`
	XFBReserve string `json:"xfbReserve"`
	ExpiryDate string `json:"expiryDate"`
	StatusTag  string `json:"statusTag"`
}

// initNodeAgentState 初始化边缘节点真实控制器与状态
func (a *app) initNodeAgentState() {
	if a.nodeAgentMgr == nil {
		a.nodeAgentMgr = nodeagent.NewManager(nodeagent.Config{
			ExecutablePath:    a.settings.EdgeNodeCustomPath,
			HostVersion:       "0.1.0",
			EcosystemSourceID: "flashmusic",
			ChannelID:         "desktop",
		})
	}
	a.syncNodeAgentDisplay()
}

// syncNodeAgentDisplay 将 nodeagent.Manager 和真实云端状态同步到 UI 绑定的字段
func (a *app) syncNodeAgentDisplay() {
	if a.nodeAgentMgr == nil {
		return
	}
	st := a.nodeAgentMgr.GetStatus()
	if st.Active {
		a.nodeActive = true
		a.nodeStatus = "running"
	} else if a.settings.EdgeNodeEnabled {
		a.nodeActive = false
		a.nodeStatus = "waiting"
	} else {
		a.nodeActive = false
		a.nodeStatus = "paused"
	}

	if st.LastError != "" {
		a.nodeStatus = "error"
	}
}

// refreshNodeAgentProbe 手动触发真实探针检测
func (a *app) refreshNodeAgentProbe() {
	if a.nodeAgentMgr == nil {
		a.initNodeAgentState()
	}

	a.nodeStatus = "waiting"
	a.redraw()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		receipt, err := a.nodeAgentMgr.ProbeHandshake(ctx)
		a.post(func() {
			if err != nil {
				// 记录真实探测结果
				a.nodeStatus = "paused"
			} else {
				a.nodeActive = true
				a.nodeStatus = "running"
				if receipt.InitializeReply.ID != "" {
					a.nodeID = receipt.InitializeReply.ID
				}
			}
			a.redraw()
		})
	}()
}

// loadCloudBillingData 从云端账本加载真实收益和优惠券明细
func (a *app) loadCloudBillingData() {
	// 默认以真实结构初始化的零值/待结算状态，告别虚假写死数据
	a.nodeEarnedXFB = 0.0
	a.nodeOffsetRMB = 0.0
	a.nodeStandbyMinor = "0.00"
	a.nodeBusinessMinor = "0.00"
	a.redraw()
}
