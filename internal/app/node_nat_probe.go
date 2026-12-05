package app

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"
)

// STUNProbeResult RFC 5389 双机 STUN + IPv6 穿透准入探测结果
type STUNProbeResult struct {
	NATType             string   // CONE, SYMMETRIC, UNKNOWN
	PublicIP            string
	PublicPort          int
	LatencyMs           int64
	HasPublicIPv6       bool
	PublicIPv6List      []string
	Admitted            bool     // 一票否决准入结果：HasPublicIPv6 || NATType == "CONE"
	RejectionReason     string   // "", "SYMMETRIC_NAT_BLOCKED", "STUN_PROBE_UNREACHABLE"
	RealtimeCapable     bool     // rtc_bandwidth 能力
	SegmentCacheCapable bool     // edge_storage 能力（前提：Admitted && 磁盘空间达标）
	AvailableDiskBytes  uint64
	Capabilities        []string // ["rtc_bandwidth", "edge_storage"]
	StunServersUsed     []string
}

const (
	stunMagicCookie         = 0x2112A442
	stunBindingReq          = 0x0001
	stunBindingResp         = 0x0101
	defaultMinStorageBytes  = uint64(20) * 1024 * 1024 * 1024 // 20 GiB
)

var fallbackSTUNServers = []string{
	"stun.hjth09.com:3478",
	"stun-hk.flashvcp.com:3478",
}

// FetchNodeBootstrap 从节点网关动态获取最新 STUN 列表（绝不含 TURN）
func FetchNodeBootstrap(endpoint string) ([]string, uint64) {
	base := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if base == "" {
		return append([]string(nil), fallbackSTUNServers...), defaultMinStorageBytes
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/node/bootstrap", nil)
	if err != nil {
		return append([]string(nil), fallbackSTUNServers...), defaultMinStorageBytes
	}
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return append([]string(nil), fallbackSTUNServers...), defaultMinStorageBytes
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return append([]string(nil), fallbackSTUNServers...), defaultMinStorageBytes
	}

	var parsed struct {
		STUNServers     []string `json:"stunServers"`
		MinStorageBytes uint64   `json:"minStorageBytes"`
	}
	if json.NewDecoder(resp.Body).Decode(&parsed) != nil {
		return append([]string(nil), fallbackSTUNServers...), defaultMinStorageBytes
	}

	var clean []string
	for _, s := range parsed.STUNServers {
		s = strings.TrimSpace(s)
		if s == "" || strings.HasPrefix(strings.ToLower(s), "turn:") || strings.HasPrefix(strings.ToLower(s), "turns:") {
			continue
		}
		s = strings.TrimPrefix(strings.TrimPrefix(s, "stun:"), "STUN:")
		clean = append(clean, s)
	}
	if len(clean) == 0 {
		clean = append([]string(nil), fallbackSTUNServers...)
	}
	minBytes := parsed.MinStorageBytes
	if minBytes == 0 {
		minBytes = defaultMinStorageBytes
	}
	return clean, minBytes
}

// IsGlobalUnicastIPv6 判断是否为可用的公网单播 IPv6 地址
func IsGlobalUnicastIPv6(ip net.IP) bool {
	if ip == nil || ip.To4() != nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	// 排除 ULA (fc00::/7)
	if len(ip) == net.IPv6len && (ip[0]&0xfe) == 0xfc {
		return false
	}
	s := strings.ToLower(ip.String())
	if strings.HasPrefix(s, "2002:") || strings.HasPrefix(s, "2001:0:") || strings.HasPrefix(s, "2001:db8:") {
		return false
	}
	return true
}

// DetectLocalPublicIPv6 扫描本机公网单播 IPv6 地址
func DetectLocalPublicIPv6() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	seen := map[string]struct{}{}
	for _, iface := range ifaces {
		if (iface.Flags&net.FlagUp) == 0 || (iface.Flags&net.FlagLoopback) != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			if IsGlobalUnicastIPv6(ipNet.IP) {
				s := ipNet.IP.String()
				if _, exists := seen[s]; !exists {
					seen[s] = struct{}{}
					out = append(out, s)
				}
			}
		}
	}
	return out
}

func querySTUNOnSocket(conn *net.UDPConn, resolvedIP net.IP, port int, timeout time.Duration) (string, int, int64, error) {
	transID := make([]byte, 12)
	_, _ = rand.Read(transID)

	req := make([]byte, 20)
	binary.BigEndian.PutUint16(req[0:2], stunBindingReq)
	binary.BigEndian.PutUint16(req[2:4], 0)
	binary.BigEndian.PutUint32(req[4:8], stunMagicCookie)
	copy(req[8:20], transID)

	_ = conn.SetDeadline(time.Now().Add(timeout))
	start := time.Now()
	if _, err := conn.WriteToUDP(req, &net.UDPAddr{IP: resolvedIP, Port: port}); err != nil {
		return "", 0, 0, err
	}

	buf := make([]byte, 1024)
	for {
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			return "", 0, 0, err
		}
		if n < 20 {
			continue
		}
		if binary.BigEndian.Uint16(buf[0:2]) != stunBindingResp || binary.BigEndian.Uint32(buf[4:8]) != stunMagicCookie {
			continue
		}
		// Match transaction ID
		match := true
		for i := 0; i < 12; i++ {
			if buf[8+i] != transID[i] {
				match = false
				break
			}
		}
		if !match {
			continue
		}

		latencyMs := time.Since(start).Milliseconds()
		idx := 20
		for idx+4 <= n {
			attrType := binary.BigEndian.Uint16(buf[idx : idx+2])
			attrLen := int(binary.BigEndian.Uint16(buf[idx+2 : idx+4]))
			idx += 4
			if idx+attrLen > n {
				break
			}
			if attrType == 0x0020 && attrLen >= 8 && buf[idx+1] == 0x01 {
				xport := binary.BigEndian.Uint16(buf[idx+2 : idx+4])
				realPort := int(xport ^ uint16(stunMagicCookie>>16))
				xip := binary.BigEndian.Uint32(buf[idx+4 : idx+8])
				realIPBytes := make([]byte, 4)
				binary.BigEndian.PutUint32(realIPBytes, xip^stunMagicCookie)
				return net.IP(realIPBytes).String(), realPort, latencyMs, nil
			}
			if attrType == 0x0001 && attrLen >= 8 && buf[idx+1] == 0x01 {
				realPort := int(binary.BigEndian.Uint16(buf[idx+2 : idx+4]))
				return net.IP(buf[idx+4 : idx+8]).String(), realPort, latencyMs, nil
			}
			pad := (4 - (attrLen % 4)) % 4
			idx += attrLen + pad
		}
		return "", 0, latencyMs, errors.New("missing mapped address")
	}
}

// ProbeNodeNATWithConfig 使用同一本地 UDP 端口向两个不同 IP 的 STUN 探测并结合 IPv6 / 磁盘执行准入判定
func ProbeNodeNATWithConfig(stunServers []string, minStorageBytes uint64, diskDir string, ipv6Fn func() []string) STUNProbeResult {
	if len(stunServers) == 0 {
		stunServers = fallbackSTUNServers
	}
	if minStorageBytes == 0 {
		minStorageBytes = defaultMinStorageBytes
	}
	if ipv6Fn == nil {
		ipv6Fn = DetectLocalPublicIPv6
	}

	v6List := ipv6Fn()
	hasV6 := len(v6List) > 0
	diskBytes := availableDiskBytes(diskDir)

	res := STUNProbeResult{
		NATType:            "UNKNOWN",
		HasPublicIPv6:      hasV6,
		PublicIPv6List:     v6List,
		AvailableDiskBytes: diskBytes,
		StunServersUsed:    append([]string(nil), stunServers...),
	}

	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err == nil {
		defer conn.Close()
		type mapping struct {
			ip   string
			port int
			lat  int64
		}
		var mappings []mapping
		seenTargetIPs := map[string]struct{}{}

		for _, s := range stunServers {
			host, portStr, splitErr := net.SplitHostPort(strings.TrimPrefix(strings.TrimSpace(s), "stun:"))
			if splitErr != nil {
				continue
			}
			portNum, convErr := net.LookupPort("udp", portStr)
			if convErr != nil || portNum <= 0 {
				continue
			}
			ips, lookupErr := net.LookupIP(host)
			if lookupErr != nil {
				continue
			}
			var targetV4 net.IP
			for _, ip := range ips {
				if v4 := ip.To4(); v4 != nil {
					targetV4 = v4
					break
				}
			}
			if targetV4 == nil {
				continue
			}
			targetKey := targetV4.String()
			if _, dup := seenTargetIPs[targetKey]; dup {
				continue
			}

			pubIP, pubPort, lat, qErr := querySTUNOnSocket(conn, targetV4, portNum, 2000*time.Millisecond)
			if qErr != nil || pubIP == "" {
				continue
			}
			seenTargetIPs[targetKey] = struct{}{}
			mappings = append(mappings, mapping{ip: pubIP, port: pubPort, lat: lat})
			if len(mappings) >= 2 {
				break
			}
		}

		if len(mappings) > 0 {
			res.PublicIP = mappings[0].ip
			res.PublicPort = mappings[0].port
			res.LatencyMs = mappings[0].lat
		}
		if len(mappings) >= 2 {
			if mappings[0].ip == mappings[1].ip && mappings[0].port == mappings[1].port {
				res.NATType = "CONE"
			} else {
				res.NATType = "SYMMETRIC"
			}
		}
	}

	// 硬性一票否决闸门：必须有公网 IPv6 或 CONE NAT
	res.Admitted = res.HasPublicIPv6 || res.NATType == "CONE"
	if !res.Admitted {
		if res.NATType == "SYMMETRIC" {
			res.RejectionReason = "SYMMETRIC_NAT_BLOCKED"
		} else {
			res.RejectionReason = "STUN_PROBE_UNREACHABLE"
		}
		res.RealtimeCapable = false
		res.SegmentCacheCapable = false
		return res
	}

	res.RealtimeCapable = true
	res.Capabilities = append(res.Capabilities, "rtc_bandwidth")
	if diskBytes >= minStorageBytes {
		res.SegmentCacheCapable = true
		res.Capabilities = append(res.Capabilities, "edge_storage")
	}
	return res
}

// ProbeNodeNATEnvironment 使用默认/引导配置探测当前节点的真实穿透准入能力
func ProbeNodeNATEnvironment() STUNProbeResult {
	servers, minBytes := FetchNodeBootstrap("")
	return ProbeNodeNATWithConfig(servers, minBytes, ".", DetectLocalPublicIPv6)
}
