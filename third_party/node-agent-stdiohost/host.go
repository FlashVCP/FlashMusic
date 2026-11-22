package stdiohost

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const maxFrameBytes = 1 << 20

type HostContext struct {
	HostAppID         string `json:"hostAppId"`
	HostVersion       string `json:"hostVersion"`
	EcosystemSourceID string `json:"ecosystemSourceId"`
	ChannelID         string `json:"channelId"`
	OperatorSubjectID string `json:"operatorSubjectId,omitempty"`
}

type HostReply struct {
	ProtocolVersion string   `json:"protocolVersion"`
	ID              string   `json:"id"`
	HostLeaseID     string   `json:"hostLeaseId"`
	Snapshot        Snapshot `json:"snapshot"`
	Error           string   `json:"error,omitempty"`
}

type Snapshot struct {
	State string `json:"state"`
}

type HandshakeReceipt struct {
	ReadyObserved   bool      `json:"readyObserved"`
	InitializeReply HostReply `json:"initializeReply"`
	ConnectReply    HostReply `json:"connectReply"`
	ConnectedVia    string    `json:"connectedVia"`
	AgentExitCode   int       `json:"agentExitCode"`
	StderrDigest    string    `json:"stderrDigest"`
}

type runOptions struct {
	fixtureEnv      bool
	boundFixtureEnv bool
	badReadyEnv     bool
}

// Run launches a language-neutral Node Agent over node-agent-stdio.v2. The
// caller never supplies business credentials or signatures; those stay in the
// Agent's protected identity store and Cloud session.
func Run(ctx context.Context, executable, root string, hostContext HostContext) (HandshakeReceipt, error) {
	return runWithOptions(ctx, executable, root, hostContext, runOptions{})
}

func runWithOptions(ctx context.Context, executable, root string, hostContext HostContext, options runOptions) (HandshakeReceipt, error) {
	var receipt HandshakeReceipt
	if ctx == nil || executable == "" || !filepath.IsAbs(executable) || root == "" || !filepath.IsAbs(root) {
		return receipt, errors.New("NODE_AGENT_STDIO_OPTIONS_INVALID")
	}
	if err := validateHostContext(hostContext); err != nil {
		return receipt, err
	}

	cmd := exec.CommandContext(ctx, executable, "--host-transport=stdio")
	if options.fixtureEnv {
		cmd.Args = []string{executable, "-test.run=TestRunLaunchesAStdioAgentAndCompletesBootstrap"}
		cmd.Env = append(os.Environ(), "STDIOHOST_FIXTURE=1")
	} else if options.boundFixtureEnv {
		cmd.Args = []string{executable, "-test.run=TestRunTreatsBoundInitializationAsConnectedWithoutDuplicateConnect"}
		cmd.Env = append(os.Environ(), "STDIOHOST_BOUND_FIXTURE=1")
	} else if options.badReadyEnv {
		cmd.Args = []string{executable, "-test.run=TestRunRejectsMalformedReadyBeforeSendingBusinessFrames"}
		cmd.Env = append(os.Environ(), "STDIOHOST_BAD_READY=1")
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return receipt, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return receipt, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return receipt, err
	}
	if err := cmd.Start(); err != nil {
		return receipt, err
	}

	stderrDone := make(chan []byte, 1)
	go func() { value, _ := io.ReadAll(io.LimitReader(stderr, maxFrameBytes)); stderrDone <- value }()
	reader := bufio.NewReaderSize(stdout, maxFrameBytes+1)
	read := func() (map[string]any, error) { return readFrame(reader) }

	ready, err := read()
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return receipt, err
	}
	if err := validateReady(ready); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return receipt, err
	}
	receipt.ReadyObserved = true

	initialize := map[string]any{"protocolVersion": "node-agent.v2", "id": "1", "type": "initialize-bound", "root": root, "hostContext": hostContext}
	if err := writeFrame(stdin, initialize); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return receipt, err
	}
	initFrame, err := readReply(read, "1")
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return receipt, err
	}
	receipt.InitializeReply = initFrame
	if initFrame.Error != "" {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return receipt, errors.New(initFrame.Error)
	}
	if initFrame.HostLeaseID == "" {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return receipt, errors.New("NODE_AGENT_HOST_LEASE_INVALID")
	}

	connectFrame := initFrame
	if initFrame.Snapshot.State == "CONNECTED" {
		receipt.ConnectedVia = "initialize-bound"
	} else {
		connect := map[string]any{"protocolVersion": "node-agent.v2", "id": "2", "type": "connect", "hostLeaseId": initFrame.HostLeaseID}
		if err := writeFrame(stdin, connect); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return receipt, err
		}
		connectFrame, err = readReply(read, "2")
		if err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return receipt, err
		}
		receipt.ConnectedVia = "connect"
	}
	receipt.ConnectReply = connectFrame
	if connectFrame.Error != "" {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return receipt, errors.New(connectFrame.Error)
	}
	if connectFrame.Snapshot.State != "CONNECTED" {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return receipt, errors.New("NODE_AGENT_CLOUD_HANDSHAKE_INCOMPLETE")
	}

	_ = stdin.Close()
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()
	select {
	case err = <-wait:
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		<-wait
		return receipt, ctx.Err()
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		<-wait
		return receipt, errors.New("NODE_AGENT_STDIO_SHUTDOWN_TIMEOUT")
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			receipt.AgentExitCode = exit.ExitCode()
		} else {
			receipt.AgentExitCode = -1
		}
	} else {
		receipt.AgentExitCode = 0
	}
	stderrBytes := <-stderrDone
	hash := sha256.Sum256(stderrBytes)
	receipt.StderrDigest = hex.EncodeToString(hash[:])
	if receipt.AgentExitCode != 0 {
		return receipt, fmt.Errorf("NODE_AGENT_EXIT_%d", receipt.AgentExitCode)
	}
	return receipt, nil
}

func validateHostContext(value HostContext) error {
	if value.HostAppID != "flashmusic-desktop" && value.HostAppID != "flashvcp-open-desktop" && value.HostAppID != "flashmate-desktop" {
		return errors.New("NODE_AGENT_HOST_CONTEXT_INVALID")
	}
	for _, item := range []string{value.HostVersion, value.EcosystemSourceID, value.ChannelID} {
		if item == "" || strings.ContainsAny(item, "\r\n") {
			return errors.New("NODE_AGENT_HOST_CONTEXT_INVALID")
		}
	}
	return nil
}

func readFrame(reader *bufio.Reader) (map[string]any, error) {
	line, err := reader.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) || len(line) > maxFrameBytes {
		return nil, errors.New("NODE_AGENT_STDIO_FRAME_TOO_LARGE")
	}
	if err != nil {
		return nil, errors.New("NODE_AGENT_STDIO_EOF")
	}
	line = bytes.TrimSuffix(line, []byte{'\n'})
	line = bytes.TrimSuffix(line, []byte{'\r'})
	var value map[string]any
	if json.Unmarshal(line, &value) != nil || value == nil {
		return nil, errors.New("NODE_AGENT_STDIO_FRAME_INVALID")
	}
	return value, nil
}

func validateReady(value map[string]any) error {
	if value["$transport"] != "node-agent-stdio.v2" || value["protocolVersion"] != "node-agent.v2" || value["op"] != "ready" ||
		value["maxFrameBytes"] != float64(maxFrameBytes) || value["maxPendingRequests"] != float64(8) {
		return errors.New("NODE_AGENT_STDIO_READY_INVALID")
	}
	features, ok := value["features"].([]any)
	if !ok || len(features) != 1 || features[0] != "node-bootstrap.v1" {
		return errors.New("NODE_AGENT_STDIO_READY_INVALID")
	}
	return nil
}

func readReply(read func() (map[string]any, error), id string) (HostReply, error) {
	for {
		value, err := read()
		if err != nil {
			return HostReply{}, err
		}
		if value["type"] == "snapshot" {
			continue
		}
		if value["id"] != id {
			return HostReply{}, errors.New("NODE_AGENT_STDIO_REPLY_ID_INVALID")
		}
		bytes, err := json.Marshal(value)
		if err != nil {
			return HostReply{}, errors.New("NODE_AGENT_STDIO_REPLY_INVALID")
		}
		var reply HostReply
		if json.Unmarshal(bytes, &reply) != nil || reply.ProtocolVersion != "node-agent.v2" || reply.ID != id {
			return HostReply{}, errors.New("NODE_AGENT_STDIO_REPLY_INVALID")
		}
		return reply, nil
	}
}

func writeFrame(writer io.Writer, value map[string]any) error {
	bytes, err := json.Marshal(value)
	if err != nil {
		return errors.New("NODE_AGENT_STDIO_FRAME_INVALID")
	}
	if len(bytes)+1 > maxFrameBytes {
		return errors.New("NODE_AGENT_STDIO_FRAME_TOO_LARGE")
	}
	bytes = append(bytes, '\n')
	_, err = writer.Write(bytes)
	return err
}
