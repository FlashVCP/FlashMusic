//go:build windows && amd64 && flashmusic_local_node

package nodesession

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"flashvcp.local/node-agent-go/host"
	v2 "flashvcp.local/node-agent-go/profiles/v2"
)

const Available = true
const manifestSHA = "572dd3233c65decc044d94cdebe70697df72a67e37d4b4d96b030d142cdc5678"
const sourceCommit = "f3db4d2a362e5e6b30b988dd450e5e9d8d1455bd"

type sdkAgent struct{ client *host.Client }

func openAgent(ctx context.Context, exe, root string) (agent, error) {
	if !filepath.IsAbs(exe) || !strings.EqualFold(filepath.Base(exe), "FlashMateNodeAgent.exe") || !filepath.IsAbs(root) {
		return nil, errors.New("请选择完整发布目录内的 FlashMateNodeAgent.exe 和独立状态目录（绝对路径）")
	}
	client, err := host.Open(ctx, host.Options{
		Release: host.ReleaseRef{RootAbsolute: filepath.Dir(exe), ExpectedManifestSHA256: manifestSHA, AgentSourceCommit: sourceCommit}, StateRootAbsolute: root,
		Context: v2.NodeAgentHostContext{HostAppId: "flashmusic-desktop", HostVersion: "0.1.5", EcosystemSourceId: "flashmusic", ChannelId: "desktop"},
	})
	if err != nil {
		return nil, err
	}
	return &sdkAgent{client}, nil
}
func (a *sdkAgent) close(ctx context.Context) error { return a.client.Close(ctx) }
func (a *sdkAgent) call(ctx context.Context, op string, p params) (reply, error) {
	c := a.client
	var d *v2.Decoded
	var err error
	switch op {
	case "initialize":
		d, err = c.Initialize(ctx)
	case "inspect":
		d, err = c.InspectEvidence(ctx)
	case "config":
		d, err = c.Apply(ctx, v2.NodeSharingConfig{UploadMbps: 20, DailyPriority: true, Schedule: "manual", Days: []float64{1, 2, 3, 4, 5}, Start: "22:00", End: "07:00", KeepAwake: true, PauseOnBattery: true, AutoResume: false, InterruptionNotice: true, ExpiryNotice: true})
	case "awake":
		d, err = c.KeepAwake(ctx)
	case "login":
		d, err = c.LoginPortal(ctx, p.username, p.password)
	case "create":
		d, err = c.CreateApplication(ctx, "HOUSEHOLD", []v2.CapabilityWorkload{v2.CapabilityWorkload(p.workload)}, p.key)
	case "register":
		d, err = c.RegisterIdentity(ctx, p.id)
	case "binding":
		d, err = c.ReadBinding(ctx)
	case "attach":
		d, err = c.Attach(ctx)
	case "read":
		d, err = c.ReadApplication(ctx, p.id)
	case "submit":
		d, err = c.SubmitApplication(ctx, p.id, v2.NodeAgentHostApplicationSubmitInput{ActionId: p.key, ExpectedVersion: p.version})
	case "claim":
		if p.mode == "" {
			d, err = c.ConnectivityClaim(ctx)
		} else {
			d, err = c.ConnectivityClaimFor(ctx, v2.ConnectivityMode(p.mode))
		}
	case "proof":
		d, err = c.ConnectivityStatus(ctx, p.id)
	case "start":
		d, err = c.Start(ctx)
	case "drain":
		d, err = c.Stop(ctx)
	case "snapshot":
		d, err = c.Snapshot(ctx)
	default:
		return reply{}, host.ErrProtocolMismatch
	}
	if err != nil {
		return reply{}, err
	}
	if d == nil {
		return reply{}, host.ErrProtocolMismatch
	}
	if failure, ok := d.Typed().(*v2.NodeAgentHostV2Reply_7); ok {
		return reply{}, errors.New(string(failure.Error))
	}
	raw, err := d.MarshalJSON()
	if err != nil {
		return reply{}, host.ErrProtocolMismatch
	}
	var r reply
	if json.Unmarshal(raw, &r) != nil {
		return reply{}, host.ErrProtocolMismatch
	}
	return r, nil
}
