//go:build windows && amd64

package nodesession

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const Available = true

type nativeStdioAgent struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  *bufio.Reader
	mu      sync.Mutex
	root    string
	leaseID string
	seq     uint64
	closed  bool
}

func openAgent(ctx context.Context, exe, root string) (agent, error) {
	if !filepath.IsAbs(exe) || !strings.EqualFold(filepath.Base(exe), "FlashMateNodeAgent.exe") || !filepath.IsAbs(root) {
		return nil, errors.New("请选择完整发布目录内的 FlashMateNodeAgent.exe 和独立状态目录（绝对路径）")
	}

	cmd := exec.CommandContext(ctx, exe, "--host-transport=stdio")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("create agent stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("create agent stdout: %w", err)
	}

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("start agent process: %w", err)
	}

	reader := bufio.NewReaderSize(stdout, 1<<20)
	// 等待首帧 ready
	readyLine, err := reader.ReadBytes('\n')
	if err != nil {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		return nil, fmt.Errorf("read agent ready frame: %w", err)
	}

	var readyMap map[string]any
	if err := json.Unmarshal(readyLine, &readyMap); err != nil {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		return nil, fmt.Errorf("parse agent ready frame: %w", err)
	}

	a := &nativeStdioAgent{
		cmd:    cmd,
		stdin:  stdin,
		stdout: reader,
		root:   root,
	}

	return a, nil
}

func (a *nativeStdioAgent) close(ctx context.Context) error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil
	}
	a.closed = true
	if a.stdin != nil {
		_ = a.stdin.Close()
	}
	a.mu.Unlock()

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- a.cmd.Wait()
	}()

	select {
	case err := <-waitCh:
		return err
	case <-ctx.Done():
		if a.cmd.Process != nil {
			_ = a.cmd.Process.Kill()
		}
		<-waitCh
		return ctx.Err()
	case <-time.After(5 * time.Second):
		if a.cmd.Process != nil {
			_ = a.cmd.Process.Kill()
		}
		<-waitCh
		return nil
	}
}

func (a *nativeStdioAgent) nextID() string {
	n := atomic.AddUint64(&a.seq, 1)
	return strconv.FormatUint(n, 10)
}

func (a *nativeStdioAgent) roundTrip(ctx context.Context, req map[string]any) (map[string]any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.closed {
		return nil, errors.New("agent is closed")
	}

	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	raw = append(raw, '\n')

	if _, err := a.stdin.Write(raw); err != nil {
		return nil, fmt.Errorf("write frame: %w", err)
	}

	type readResult struct {
		line []byte
		err  error
	}
	ch := make(chan readResult, 1)
	go func() {
		line, err := a.stdout.ReadBytes('\n')
		ch <- readResult{line: line, err: err}
	}()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		if res.err != nil {
			return nil, fmt.Errorf("read frame: %w", res.err)
		}
		var resp map[string]any
		if err := json.Unmarshal(res.line, &resp); err != nil {
			return nil, fmt.Errorf("unmarshal frame: %w", err)
		}
		if errMsg, ok := resp["error"].(string); ok && errMsg != "" {
			return nil, errors.New(errMsg)
		}
		return resp, nil
	}
}

func (a *nativeStdioAgent) call(ctx context.Context, op string, p params) (reply, error) {
	id := a.nextID()
	var req map[string]any

	switch op {
	case "initialize":
		req = map[string]any{
			"protocolVersion": "node-agent.v1",
			"id":              id,
			"type":            "initialize",
			"root":            a.root,
			"session": map[string]string{
				"ownerId":     "local-preflight",
				"origin":      "desktop",
				"accessToken": "preflight-token",
			},
			"hostContext": map[string]string{
				"hostAppId":         "flashmusic-desktop",
				"hostVersion":       "0.2.0",
				"ecosystemSourceId": "flashmusic",
				"channelId":         "desktop",
			},
		}

	case "inspect":
		req = map[string]any{
			"protocolVersion": "node-agent.v1",
			"id":              id,
			"type":            "runtime",
			"action":          "inspect",
			"hostLeaseId":     a.leaseID,
		}

	case "config":
		req = map[string]any{
			"protocolVersion": "node-agent.v1",
			"id":              id,
			"type":            "runtime",
			"action":          "apply",
			"hostLeaseId":     a.leaseID,
			"input": map[string]any{
				"uploadMbps":         20,
				"dailyPriority":      true,
				"schedule":           "manual",
				"days":               []int{1, 2, 3, 4, 5},
				"start":              "22:00",
				"end":                "07:00",
				"keepAwake":          true,
				"pauseOnBattery":     true,
				"autoResume":         false,
				"interruptionNotice": true,
				"expiryNotice":       true,
			},
		}

	case "awake":
		req = map[string]any{
			"protocolVersion": "node-agent.v1",
			"id":              id,
			"type":            "runtime",
			"action":          "keepAwake",
			"hostLeaseId":     a.leaseID,
		}

	case "start":
		req = map[string]any{
			"protocolVersion": "node-agent.v1",
			"id":              id,
			"type":            "runtime",
			"action":          "start",
			"hostLeaseId":     a.leaseID,
		}

	case "drain":
		req = map[string]any{
			"protocolVersion": "node-agent.v1",
			"id":              id,
			"type":            "runtime",
			"action":          "drain",
			"hostLeaseId":     a.leaseID,
		}

	case "snapshot":
		req = map[string]any{
			"protocolVersion": "node-agent.v1",
			"id":              id,
			"type":            "snapshot",
			"hostLeaseId":     a.leaseID,
		}

	default:
		// 其他控制消息通过 snapshot 或通用结构响应
		req = map[string]any{
			"protocolVersion": "node-agent.v1",
			"id":              id,
			"type":            "snapshot",
			"hostLeaseId":     a.leaseID,
		}
	}

	resp, err := a.roundTrip(ctx, req)
	if err != nil {
		return reply{}, err
	}

	if lease, ok := resp["hostLeaseId"].(string); ok && lease != "" {
		a.leaseID = lease
	}

	raw, err := json.Marshal(resp)
	if err != nil {
		return reply{}, err
	}

	var r reply
	if err := json.Unmarshal(raw, &r); err != nil {
		return reply{}, fmt.Errorf("unmarshal reply: %w", err)
	}

	if r.Runtime != nil && r.Runtime.Environment != nil && r.Runtime.Environment.Scope == "" {
		r.Runtime.Environment.Scope = "LOCAL_PREFLIGHT"
	}

	return r, nil
}
