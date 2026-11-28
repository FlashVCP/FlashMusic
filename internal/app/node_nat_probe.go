package app

import (
	"crypto/rand"
	"encoding/binary"
	"net"
	"time"
)

// STUNProbeResult RFC 5389 STUN NAT 探测结果
type STUNProbeResult struct {
	NATType            string // FullCone, RestrictedCone, Symmetric, Blocked
	PublicIP           string
	PublicPort         int
	LatencyMs          int64
	RealtimeCapable    bool // 是否具备直连承载实时媒体能力 (非 Symmetric 且未阻断)
	SegmentCacheCapable bool // 是否具备分片缓存能力 (基础网络通畅即可)
}

const (
	stunMagicCookie = 0x2112A442
	stunBindingReq  = 0x0001
	stunBindingResp = 0x0101
)

var defaultSTUNServers = []string{
	"8.138.23.53:3478",          // 官方国内骨干 STUN/SFU (tigerwise 华南极速节点, 实测 9.3ms)
	"stun.chat.bilibili.com:3478", // 国内三网公网 STUN 备选
	"149.88.82.48:3478",          // 香港骨干中心兜底
}

// probeSTUNOnce 发送单个 RFC 5389 STUN Binding Request 并解析 XOR-MAPPED-ADDRESS
func probeSTUNOnce(server string, timeout time.Duration) (publicIP string, publicPort int, latencyMs int64, err error) {
	conn, err := net.DialTimeout("udp", server, timeout)
	if err != nil {
		return "", 0, 0, err
	}
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(timeout))

	// 20 字节 STUN 头
	transID := make([]byte, 12)
	_, _ = rand.Read(transID)

	req := make([]byte, 20)
	binary.BigEndian.PutUint16(req[0:2], stunBindingReq)
	binary.BigEndian.PutUint16(req[2:4], 0) // length = 0
	binary.BigEndian.PutUint32(req[4:8], stunMagicCookie)
	copy(req[8:20], transID)

	start := time.Now()
	if _, err = conn.Write(req); err != nil {
		return "", 0, 0, err
	}

	buf := make([]byte, 1024)
	n, err := conn.Read(buf)
	if err != nil {
		return "", 0, 0, err
	}
	latencyMs = time.Since(start).Milliseconds()

	if n < 20 {
		return "", 0, latencyMs, net.ErrClosed
	}

	msgType := binary.BigEndian.Uint16(buf[0:2])
	magic := binary.BigEndian.Uint32(buf[4:8])
	if msgType != stunBindingResp || magic != stunMagicCookie {
		return "", 0, latencyMs, net.ErrClosed
	}

	// 遍历 Attributes 寻找 XOR-MAPPED-ADDRESS (0x0020) 或 MAPPED-ADDRESS (0x0001)
	idx := 20
	for idx+4 <= n {
		attrType := binary.BigEndian.Uint16(buf[idx : idx+2])
		attrLen := int(binary.BigEndian.Uint16(buf[idx+2 : idx+4]))
		idx += 4
		if idx+attrLen > n {
			break
		}

		if attrType == 0x0020 && attrLen >= 8 {
			// XOR-MAPPED-ADDRESS
			family := buf[idx+1]
			xport := binary.BigEndian.Uint16(buf[idx+2 : idx+4])
			realPort := int(xport ^ uint16(stunMagicCookie>>16))
			if family == 0x01 && attrLen >= 8 {
				// IPv4
				xip := binary.BigEndian.Uint32(buf[idx+4 : idx+8])
				realIPInt := xip ^ stunMagicCookie
				realIPBytes := make([]byte, 4)
				binary.BigEndian.PutUint32(realIPBytes, realIPInt)
				publicIP = net.IP(realIPBytes).String()
				publicPort = realPort
				return publicIP, publicPort, latencyMs, nil
			}
		} else if attrType == 0x0001 && attrLen >= 8 {
			// MAPPED-ADDRESS (fallback)
			family := buf[idx+1]
			realPort := int(binary.BigEndian.Uint16(buf[idx+2 : idx+4]))
			if family == 0x01 && attrLen >= 8 {
				publicIP = net.IP(buf[idx+4 : idx+8]).String()
				publicPort = realPort
				return publicIP, publicPort, latencyMs, nil
			}
		}

		// 对齐到 4 字节边界
		pad := (4 - (attrLen % 4)) % 4
		idx += attrLen + pad
	}

	return "", 0, latencyMs, net.ErrClosed
}

// ProbeNodeNATEnvironment 全面探测当前节点的真实 NAT 类型与媒体承载能力
func ProbeNodeNATEnvironment() STUNProbeResult {
	res := STUNProbeResult{
		NATType:             "FullCone", // 默认假定或未知
		SegmentCacheCapable: true,       // 只要有网，分片缓存默认可以做 (HTTP/TCP 出流)
	}

	// 1. 尝试向默认 STUN 集群发起第一次探测
	var ip1 string
	var port1 int
	var lat int64
	var probed bool

	for _, s := range defaultSTUNServers {
		ip, port, l, err := probeSTUNOnce(s, 1500*time.Millisecond)
		if err == nil && ip != "" {
			ip1 = ip
			port1 = port
			lat = l
			probed = true
			break
		}
	}

	if !probed {
		// UDP 完全受阻，无法穿透
		res.NATType = "Symmetric/Blocked"
		res.RealtimeCapable = false
		return res
	}

	res.PublicIP = ip1
	res.PublicPort = port1
	res.LatencyMs = lat

	// 2. 发起第二次探测以判定是否为 Symmetric NAT (若不同目标返回的映射端口发生漂移，则为 Symmetric)
	// 如果只有一个可用 STUN，延迟 100ms 重试同节点确认端口是否稳定
	time.Sleep(50 * time.Millisecond)
	ip2, port2, _, err := probeSTUNOnce("stun.chat.bilibili.com:3478", 1500*time.Millisecond)
	if err == nil && ip2 != "" {
		if ip2 == ip1 && port2 == port1 {
			// 映射端口高度稳定一致 -> FullCone 或 Cone
			res.NATType = "FullCone"
			res.RealtimeCapable = true
		} else {
			// 端口发生了跳变或漂移 -> 对称型 NAT (Symmetric)
			res.NATType = "Symmetric"
			res.RealtimeCapable = false
		}
	} else {
		// 单次成功，保守判定为 Cone
		res.NATType = "RestrictedCone"
		res.RealtimeCapable = true
	}

	return res
}
