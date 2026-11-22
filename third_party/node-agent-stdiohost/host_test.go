package stdiohost

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRunLaunchesAStdioAgentAndCompletesBootstrap(t *testing.T) {
	if os.Getenv("STDIOHOST_FIXTURE") == "1" {
		fixtureProcess()
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := runWithOptions(context.Background(), executable, filepath.Clean(t.TempDir()), HostContext{
		HostAppID: "flashmusic-desktop", HostVersion: "0.1.0", EcosystemSourceID: "flashmusic", ChannelID: "stable",
	}, runOptions{fixtureEnv: true})
	if err != nil {
		t.Fatal(err)
	}
	if !receipt.ReadyObserved || receipt.InitializeReply.ID != "1" || receipt.ConnectReply.ID != "2" || receipt.AgentExitCode != 0 {
		t.Fatalf("unexpected receipt: %#v", receipt)
	}
	if receipt.ConnectReply.Snapshot.State != "CONNECTED" {
		t.Fatalf("connect did not reach CONNECTED: %#v", receipt.ConnectReply)
	}
}

func TestRunTreatsBoundInitializationAsConnectedWithoutDuplicateConnect(t *testing.T) {
	if os.Getenv("STDIOHOST_BOUND_FIXTURE") == "1" {
		boundFixtureProcess()
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := runWithOptions(context.Background(), executable, filepath.Clean(t.TempDir()), HostContext{
		HostAppID: "flashmusic-desktop", HostVersion: "0.1.0", EcosystemSourceID: "flashmusic", ChannelID: "stable",
	}, runOptions{boundFixtureEnv: true})
	if err != nil {
		t.Fatal(err)
	}
	if receipt.ConnectedVia != "initialize-bound" || receipt.ConnectReply.ID != "1" || receipt.ConnectReply.Snapshot.State != "CONNECTED" {
		t.Fatalf("bound initialize did not establish connection: %#v", receipt)
	}
}

func TestRunRejectsMalformedReadyBeforeSendingBusinessFrames(t *testing.T) {
	if os.Getenv("STDIOHOST_BAD_READY") == "1" {
		badReadyFixtureProcess()
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	_, err = runWithOptions(context.Background(), executable, filepath.Clean(t.TempDir()), HostContext{
		HostAppID: "flashmusic-desktop", HostVersion: "0.1.0", EcosystemSourceID: "flashmusic", ChannelID: "stable",
	}, runOptions{badReadyEnv: true})
	if err == nil || err.Error() != "NODE_AGENT_STDIO_READY_INVALID" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func fixtureProcess() {
	enc := json.NewEncoder(os.Stdout)
	enc.Encode(map[string]any{"$transport": "node-agent-stdio.v2", "protocolVersion": "node-agent.v2", "op": "ready", "maxFrameBytes": 1048576, "maxPendingRequests": 8, "features": []string{"node-bootstrap.v1"}})
	dec := json.NewDecoder(os.Stdin)
	var initialize map[string]any
	_ = dec.Decode(&initialize)
	enc.Encode(map[string]any{"protocolVersion": "node-agent.v2", "id": initialize["id"], "hostLeaseId": "lease-1", "snapshot": map[string]any{"state": "DISCONNECTED"}})
	var connect map[string]any
	_ = dec.Decode(&connect)
	enc.Encode(map[string]any{"protocolVersion": "node-agent.v2", "id": connect["id"], "hostLeaseId": "lease-1", "snapshot": map[string]any{"state": "CONNECTED"}})
}

func boundFixtureProcess() {
	enc := json.NewEncoder(os.Stdout)
	enc.Encode(map[string]any{"$transport": "node-agent-stdio.v2", "protocolVersion": "node-agent.v2", "op": "ready", "maxFrameBytes": 1048576, "maxPendingRequests": 8, "features": []string{"node-bootstrap.v1"}})
	dec := json.NewDecoder(os.Stdin)
	var initialize map[string]any
	_ = dec.Decode(&initialize)
	enc.Encode(map[string]any{"protocolVersion": "node-agent.v2", "id": initialize["id"], "hostLeaseId": "lease-1", "snapshot": map[string]any{"state": "CONNECTED"}})
}

func badReadyFixtureProcess() {
	enc := json.NewEncoder(os.Stdout)
	_ = enc.Encode(map[string]any{"$transport": "node-agent-stdio.v0", "protocolVersion": "node-agent.v2", "op": "ready", "maxFrameBytes": 1, "maxPendingRequests": 1, "features": []string{}})
}
