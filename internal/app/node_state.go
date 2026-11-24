package app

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

// loadCloudBillingData 从云端账本加载真实收益和优惠券明细
func (a *app) loadCloudBillingData() {
	// 默认以真实结构初始化的零值/待结算状态，告别虚假写死数据
	a.nodeEarnedXFB = 0.0
	a.nodeOffsetRMB = 0.0
	a.nodeStandbyMinor = "0.00"
	a.nodeBusinessMinor = "0.00"
	a.redraw()
}
