// Package nodesession owns the node agent from admission through sharing and drain.
// The SDK validates the full wire schema; these projections retain only what this UI needs.
package nodesession

import (
	"context"
	"errors"
	"time"
)

type Status struct {
	Stage, NodeID, ApplicationID, SessionID, LeaseID, Error string
	validUntil                                              time.Time
}

type agent interface {
	call(context.Context, string, params) (reply, error)
	close(context.Context) error
}
type params struct{ username, password, id, version, key string }
type binding struct{ ApplicationID, NodeID, KeyID string }
type application struct{ ApplicationID, NodeID, SubjectID, TenantID, EcosystemSourceID, ChannelID, State, Version string }
type portal struct {
	Authenticated       bool
	SubjectID, TenantID string
}
type check struct{ State string }
type environment struct {
	Scope, ObservedAt, ValidUntil string
	Checks                        map[string]check
}
type connectivity struct {
	Status, NodeID, BootID, KeyID, ChallengeID, ControlSessionID, ProofID, ProfileID, ValidUntil string
	Profile                                                                                      map[string]any
}
type grant struct{ NodeID, OwnerID, BootID, LeaseID, ProofID, ProfileID, Workload, CapabilityGrantID, ExpiresAt string }
type runtimeSnapshot struct {
	OwnerID, NodeID, BootID, State string
	Available, Admitted            bool
	Environment                    *environment
	Grant                          *grant
	Connectivity                   *connectivity
}
type snapshot struct{ State, NodeID, Transport, ObservedUntil string }
type reply struct {
	Portal            *portal
	Binding, Identity *binding
	Application       *application
	Snapshot          snapshot
	Runtime           *runtimeSnapshot
	Connectivity      *connectivity
}

func future(s string) bool {
	v, e := time.Parse(time.RFC3339Nano, s)
	return e == nil && v.After(time.Now())
}
func checkPreflight(r reply) error {
	if r.Runtime == nil || r.Runtime.Environment == nil {
		return errors.New("NODE_PREFLIGHT_MISSING")
	}
	e := r.Runtime.Environment
	observed, err := time.Parse(time.RFC3339Nano, e.ObservedAt)
	if e.Scope != "LOCAL_PREFLIGHT" || err != nil || observed.After(time.Now()) || !future(e.ValidUntil) {
		return errors.New("NODE_PREFLIGHT_STALE")
	}
	for _, k := range []string{"network", "configuration", "cpu", "disk", "directory", "power", "version", "sleep"} {
		if e.Checks[k].State != "passed" {
			return errors.New("节点预检未通过：" + k)
		}
	}
	return nil
}
func boundRuntime(r reply) bool {
	s, v := r.Snapshot, r.Runtime
	return v != nil && v.Available && v.OwnerID != "" && v.OwnerID != "local-preflight" && v.BootID != "" && v.NodeID != "" && s.State == "CONNECTED" && s.Transport == "flashvcp-cloud" && s.NodeID == v.NodeID && future(s.ObservedUntil)
}
func verifyApplication(app *application, b *binding, owner, tenant string) error {
	if app == nil || b == nil || b.ApplicationID == "" || b.NodeID == "" || b.KeyID == "" || app.ApplicationID != b.ApplicationID || app.NodeID != b.NodeID || app.SubjectID != owner || app.TenantID == "" || tenant != "" && app.TenantID != tenant || app.EcosystemSourceID != "flashmusic" || app.ChannelID != "desktop" || app.State == "" || app.Version == "" {
		return errors.New("NODE_APPLICATION_BINDING_MISMATCH")
	}
	return nil
}
func verifyProof(ctx context.Context, a agent, b *binding, boot string) (*connectivity, error) {
	r, err := a.call(ctx, "claim", params{})
	if err != nil {
		return nil, err
	}
	p := r.Connectivity
	if p == nil || p.ChallengeID == "" || p.ControlSessionID == "" || p.NodeID != b.NodeID || p.BootID != boot || p.KeyID != b.KeyID {
		return nil, errors.New("NODE_CLAIM_BINDING_MISMATCH")
	}
	challenge, sessionID := p.ChallengeID, p.ControlSessionID
	for {
		r, err = a.call(ctx, "proof", params{id: challenge})
		if err != nil {
			return nil, err
		}
		p = r.Connectivity
		if p == nil || p.ChallengeID != challenge || p.ControlSessionID != sessionID || p.NodeID != b.NodeID || p.BootID != boot || p.KeyID != b.KeyID {
			return nil, errors.New("NODE_PROOF_BINDING_MISMATCH")
		}
		switch p.Status {
		case "VERIFIED":
			if p.ControlSessionID == "" || p.ProofID == "" || p.ProfileID == "" || p.Profile == nil || !future(p.ValidUntil) {
				return nil, errors.New("NODE_PROOF_INCOMPLETE")
			}
			return p, nil
		case "PENDING_CLAIM", "CLAIM_RECEIVED":
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		default:
			return nil, errors.New("NODE_PROOF_NOT_VERIFIED")
		}
	}
}

type session struct {
	app, node, owner, boot, lease string
	proof                         *connectivity
}

func (s *session) live(ctx context.Context, a agent, r reply) (Status, error) {
	if s == nil || s.proof == nil || !boundRuntime(r) || r.Runtime.OwnerID != s.owner || r.Runtime.NodeID != s.node || r.Runtime.BootID != s.boot || (r.Runtime.State != "WAITING" && r.Runtime.State != "RUNNING") {
		return Status{}, errors.New("NODE_RUNTIME_NOT_SHARING")
	}
	g := r.Runtime.Grant
	if g != nil && (g.Workload != "MEDIA_SEGMENT_CACHE" || g.CapabilityGrantID == "") {
		return Status{}, errors.New("NODE_RUNTIME_WORKLOAD_DENIED")
	}
	if g == nil || g.OwnerID != s.owner || g.NodeID != s.node || g.BootID != s.boot || g.LeaseID == "" || (s.lease != "" && s.lease != g.LeaseID) || !future(g.ExpiresAt) || g.ProofID != s.proof.ProofID || g.ProfileID == "" {
		return Status{}, errors.New("NODE_RUNTIME_GRANT_INVALID")
	}
	// Cloud may refresh capacity evidence for the same proof while renewing the lease.
	if g.ProfileID != s.proof.ProfileID || !future(s.proof.ValidUntil) {
		current, err := a.call(ctx, "proof", params{id: s.proof.ChallengeID})
		if err != nil {
			return Status{}, err
		}
		p := current.Connectivity
		if p == nil || p.Status != "VERIFIED" || p.ProofID != s.proof.ProofID || p.ProfileID != g.ProfileID || p.ChallengeID != s.proof.ChallengeID || p.BootID != s.boot || p.NodeID != s.node || p.KeyID != s.proof.KeyID || p.ControlSessionID != s.proof.ControlSessionID || p.Profile == nil || !future(p.ValidUntil) {
			return Status{}, errors.New("NODE_RUNTIME_PROFILE_MISMATCH")
		}
		s.proof = p
	}
	s.lease = g.LeaseID
	deadline, _ := time.Parse(time.RFC3339Nano, g.ExpiresAt)
	for _, s := range []string{r.Snapshot.ObservedUntil, s.proof.ValidUntil} {
		v, _ := time.Parse(time.RFC3339Nano, s)
		if v.Before(deadline) {
			deadline = v
		}
	}
	return Status{Stage: "SHARING", ApplicationID: s.app, NodeID: s.node, SessionID: s.proof.ControlSessionID, LeaseID: g.LeaseID, validUntil: deadline}, nil
}
