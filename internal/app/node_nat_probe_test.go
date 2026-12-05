package app

import (
	"encoding/binary"
	"fmt"
	"net"
	"testing"
)

func startMockGoSTUN(t *testing.T, bindIP, mappedIP string, mappedPort int) (string, func()) {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(bindIP), Port: 0})
	if err != nil {
		t.Fatalf("listen mock stun: %v", err)
	}
	done := make(chan struct{})
	go func() {
		buf := make([]byte, 1024)
		for {
			n, addr, rErr := conn.ReadFromUDP(buf)
			if rErr != nil {
				select {
				case <-done:
					return
				default:
					return
				}
			}
			if n < 20 {
				continue
			}
			resp := make([]byte, 32)
			binary.BigEndian.PutUint16(resp[0:2], stunBindingResp)
			binary.BigEndian.PutUint16(resp[2:4], 12)
			binary.BigEndian.PutUint32(resp[4:8], stunMagicCookie)
			copy(resp[8:20], buf[8:20])
			binary.BigEndian.PutUint16(resp[20:22], 0x0020)
			binary.BigEndian.PutUint16(resp[22:24], 8)
			resp[24] = 0
			resp[25] = 0x01
			binary.BigEndian.PutUint16(resp[26:28], uint16(mappedPort)^uint16(stunMagicCookie>>16))
			ip4 := net.ParseIP(mappedIP).To4()
			xip := binary.BigEndian.Uint32(ip4) ^ stunMagicCookie
			binary.BigEndian.PutUint32(resp[28:32], xip)
			_, _ = conn.WriteToUDP(resp, addr)
		}
	}()
	addr := conn.LocalAddr().(*net.UDPAddr)
	return fmt.Sprintf("%s:%d", bindIP, addr.Port), func() {
		close(done)
		_ = conn.Close()
	}
}

func TestProbeNodeNATWithConfig_ConeAdmitted(t *testing.T) {
	s1, close1 := startMockGoSTUN(t, "127.0.0.1", "14.20.149.237", 25877)
	defer close1()
	s2, close2 := startMockGoSTUN(t, "127.0.0.2", "14.20.149.237", 25877)
	defer close2()

	res := ProbeNodeNATWithConfig([]string{s1, s2}, 1024, t.TempDir(), func() []string { return nil })
	if !res.Admitted || res.NATType != "CONE" || !res.RealtimeCapable || !res.SegmentCacheCapable {
		t.Fatalf("expected CONE admitted with dual capability, got %+v", res)
	}
}

func TestProbeNodeNATWithConfig_SymmetricBlocked(t *testing.T) {
	s1, close1 := startMockGoSTUN(t, "127.0.0.1", "14.20.149.237", 25877)
	defer close1()
	s2, close2 := startMockGoSTUN(t, "127.0.0.2", "14.20.149.237", 31002)
	defer close2()

	res := ProbeNodeNATWithConfig([]string{s1, s2}, 1024, t.TempDir(), func() []string { return nil })
	if res.Admitted || res.NATType != "SYMMETRIC" || res.RejectionReason != "SYMMETRIC_NAT_BLOCKED" {
		t.Fatalf("expected SYMMETRIC blocked, got %+v", res)
	}
	if res.RealtimeCapable || res.SegmentCacheCapable || len(res.Capabilities) != 0 {
		t.Fatalf("blocked node must expose zero capabilities, got %+v", res)
	}
}

func TestProbeNodeNATWithConfig_DuplicateIPRejected(t *testing.T) {
	s1, close1 := startMockGoSTUN(t, "127.0.0.1", "14.20.149.237", 25877)
	defer close1()

	res := ProbeNodeNATWithConfig([]string{s1, s1}, 1024, t.TempDir(), func() []string { return nil })
	if res.Admitted || res.NATType != "UNKNOWN" || res.RejectionReason != "STUN_PROBE_UNREACHABLE" {
		t.Fatalf("duplicate IP must not be classified as CONE, got %+v", res)
	}
}
