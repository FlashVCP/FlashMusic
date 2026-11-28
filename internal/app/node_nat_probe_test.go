package app

import (
	"testing"
)

func TestProbeNodeNATEnvironment(t *testing.T) {
	res := ProbeNodeNATEnvironment()
	t.Logf("Probe result: NATType=%s, PublicIP=%s, PublicPort=%d, LatencyMs=%d, RealtimeCapable=%v, SegmentCacheCapable=%v",
		res.NATType, res.PublicIP, res.PublicPort, res.LatencyMs, res.RealtimeCapable, res.SegmentCacheCapable)

	if !res.SegmentCacheCapable {
		t.Errorf("expected SegmentCacheCapable to be true")
	}
	if res.NATType == "" {
		t.Errorf("expected NATType not to be empty")
	}
}
