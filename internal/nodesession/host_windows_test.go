//go:build windows && amd64 && flashmusic_local_node

package nodesession

import (
	"context"
	"os"
	"testing"
	"time"
)

// Opt-in offline smoke: the pinned SEA must really start, complete anonymous
// local initialization, and close its stdio process cleanly (no portal or Cloud calls).
func TestPinnedSEAAnonymousLifecycle(t *testing.T) {
	exe := os.Getenv("FLASHMUSIC_TEST_NODE_EXE")
	if exe == "" {
		t.Skip("requires the reviewed four-file SEA release")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	a, err := openAgent(ctx, exe, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := a.close(ctx); err != nil {
			t.Error(err)
		}
	}()
	r, err := a.call(ctx, "initialize", params{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Runtime == nil || !r.Runtime.Available || r.Runtime.OwnerID != "local-preflight" || r.Runtime.NodeID != "" || r.Runtime.Grant != nil {
		t.Fatal("anonymous initialization returned a bound node")
	}
}

// The pinned Windows Agent supplies real environment evidence without a login or grant.
func TestPinnedSEAEnvironment(t *testing.T) {
	exe := os.Getenv("FLASHMUSIC_TEST_NODE_EXE")
	if exe == "" {
		t.Skip("requires the reviewed four-file SEA release")
	}
	c := New(exe, t.TempDir())
	t.Cleanup(c.Close)
	report, err := c.InspectEnvironment(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Checks) != len(localEnvironmentKeys) || report.Checks["cpu"].State == "" {
		t.Fatalf("missing local observation: %+v", report)
	}
	st := c.Status()
	if st.Stage != "IDLE" || st.NodeID != "" || st.LeaseID != "" {
		t.Fatalf("anonymous inspection changed node state: %+v", st)
	}
	t.Logf("Received %d local checks; configuration=%s, wake=%s", len(report.Checks),
		report.Checks["configuration"].State, report.Checks["sleep"].State)
}
