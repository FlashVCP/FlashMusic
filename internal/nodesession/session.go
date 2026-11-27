// Package nodesession owns the node agent from admission through sharing and drain.
// The SDK validates the full wire schema; these projections retain only what this UI needs.
package nodesession

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

const (
	SegmentCache = "MEDIA_SEGMENT_CACHE"
	LiveKit      = "MEDIA_LIVEKIT"
)

type Status struct {
	Stage, NodeID, ApplicationID, SessionID, LeaseID, Error   string
	NodeAddress                                               string
	IdentityBound                                             bool
	RuntimeState                                              string
	Workload, Capabilities, AdmissionState                    string
	Eligibility, Reasons, Mode, Transport, ProofID, ProfileID string
	evidenceUntil                                             time.Time
	validUntil                                                time.Time
	leaseUntil                                                time.Time
}

type agent interface {
	call(context.Context, string, params) (reply, error)
	close(context.Context) error
}
type params struct {
	username, password, id, version, key, workload, mode string
	address, challenge, signature, pubkey               string
}
type binding struct{ ApplicationID, NodeID, KeyID string }
type application struct {
	ApplicationID, NodeID, SubjectID, TenantID, EcosystemSourceID, ChannelID, State, AdmissionState, Version string
	Capabilities                                                                                             []string
}
type portal struct {
	Authenticated       bool
	SubjectID, TenantID string
}
type check struct{ State, Detail string }
type environment struct {
	Scope, ObservedAt, ValidUntil string
	Checks                        map[string]check
}
type connectivity struct {
	Status, NodeID, BootID, KeyID, ChallengeID, ControlSessionID, ProofID, ProfileID, ValidUntil string
	Proof                                                                                        *connectivityProof
	Profile                                                                                      *capabilityProfile
}
type connectivityProof struct{ ProofID, ChallengeID, NodeID, BootID, KeyID, VerificationState, Mode, Transport, ValidUntil string }
type workloadEligibility struct {
	Eligible    bool
	ReasonCodes []string
}
type capabilityProfile struct {
	NodeID, BootID, ProfileID, ValidUntil string
	Control                               struct{ State, ObservedUntil string }
	Connectivity                          struct{ ProofID, Mode string }
	Workloads                             map[string]workloadEligibility
}

// The workload row is a Cloud capacity decision. A runtime lease and an actual room are separate evidence.
func (s *Status) observeLiveKit(p *connectivity) error {
	profile, proof := p.Profile, p.Proof
	if profile == nil || proof == nil || p.Status != "VERIFIED" || proof.VerificationState != "VERIFIED" ||
		profile.NodeID != p.NodeID || profile.BootID != p.BootID || profile.ProfileID != p.ProfileID ||
		proof.ProofID != p.ProofID || profile.Connectivity.ProofID != p.ProofID ||
		proof.ChallengeID != p.ChallengeID || proof.NodeID != p.NodeID || proof.BootID != p.BootID || proof.KeyID != p.KeyID ||
		profile.Control.State != "CONNECTED" || profile.Connectivity.Mode != proof.Mode {
		return errors.New("NODE_LIVEKIT_EVIDENCE_MISMATCH")
	}
	row, ok := profile.Workloads[LiveKit]
	if !ok {
		return errors.New("NODE_LIVEKIT_DECISION_MISSING")
	}
	var until time.Time
	for _, value := range []string{p.ValidUntil, profile.ValidUntil, proof.ValidUntil, profile.Control.ObservedUntil} {
		d, err := time.Parse(time.RFC3339Nano, value)
		if err != nil || !d.After(time.Now()) {
			return errors.New("NODE_LIVEKIT_EVIDENCE_EXPIRED")
		}
		if until.IsZero() || d.Before(until) {
			until = d
		}
	}
	s.Eligibility = "INELIGIBLE"
	if row.Eligible {
		s.Eligibility = "ELIGIBLE"
	}
	s.Reasons = strings.Join(row.ReasonCodes, "、")
	s.Mode, s.Transport, s.ProofID, s.ProfileID = proof.Mode, proof.Transport, p.ProofID, p.ProfileID
	s.evidenceUntil = until
	return nil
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
	report, err := localEnvironment(r, time.Now())
	if err != nil {
		return err
	}
	for _, k := range localEnvironmentKeys {
		if report.Checks[k].State != "passed" {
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
	if app == nil || b == nil || b.ApplicationID == "" || b.NodeID == "" || app.ApplicationID != b.ApplicationID || app.NodeID != b.NodeID || app.SubjectID != owner || app.TenantID == "" || tenant != "" && app.TenantID != tenant || app.EcosystemSourceID != "flashmusic" || app.ChannelID != "desktop" || app.State == "" || app.Version == "" {
		return errors.New("NODE_APPLICATION_BINDING_MISMATCH")
	}
	return nil
}

func (a *application) checkWorkload(workload string) error {
	if !slices.Contains(a.Capabilities, workload) {
		return errors.New("云端当前申请未包含 " + workload + "；请选回原申请业务，或使用独立状态目录申请")
	}
	return nil
}
func verifyProof(ctx context.Context, a agent, b *binding, boot, mode string) (*connectivity, error) {
	r, err := a.call(ctx, "claim", params{mode: mode})
	if err != nil {
		return nil, err
	}
	p := r.Connectivity
	if p == nil || p.ChallengeID == "" || p.ControlSessionID == "" || p.NodeID != b.NodeID || p.BootID != boot || p.KeyID != b.KeyID {
		return nil, errors.New("NODE_CLAIM_BINDING_MISMATCH")
	}
	return pollProof(ctx, a, b, boot, p.ChallengeID, p.ControlSessionID)
}

func verifyChallengeProof(ctx context.Context, a agent, b *binding, boot, challenge string) (*connectivity, error) {
	return pollProof(ctx, a, b, boot, challenge, "")
}

func pollProof(ctx context.Context, a agent, b *binding, boot, challenge, sessionID string) (*connectivity, error) {
	for {
		r, err := a.call(ctx, "proof", params{id: challenge})
		if err != nil {
			return nil, err
		}
		p := r.Connectivity
		if p == nil || p.ChallengeID != challenge || p.ControlSessionID == "" || (sessionID != "" && p.ControlSessionID != sessionID) || p.NodeID != b.NodeID || p.BootID != boot || p.KeyID != b.KeyID {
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
	app, node, owner, boot, lease, workload string
	nodeAddress                             string
	identityBound                           bool
	proof                                   *connectivity
}

func (s *session) live(ctx context.Context, a agent, r reply) (Status, error) {
	if s == nil || s.proof == nil || !boundRuntime(r) || r.Runtime.OwnerID != s.owner || r.Runtime.NodeID != s.node || r.Runtime.BootID != s.boot || (r.Runtime.State != "WAITING" && r.Runtime.State != "RUNNING") {
		return Status{}, errors.New("NODE_RUNTIME_NOT_SHARING")
	}
	expectedWorkload := s.workload
	if expectedWorkload == "" {
		expectedWorkload = SegmentCache
	}
	g := r.Runtime.Grant
	if g != nil && (g.Workload != expectedWorkload || g.CapabilityGrantID == "") {
		return Status{}, errors.New("NODE_RUNTIME_WORKLOAD_DENIED")
	}
	if g == nil || g.OwnerID != s.owner || g.NodeID != s.node || g.BootID != s.boot || g.LeaseID == "" || (s.lease != "" && s.lease != g.LeaseID) || g.ProofID != s.proof.ProofID || g.ProfileID == "" {
		return Status{}, errors.New("NODE_RUNTIME_GRANT_INVALID")
	}
	leaseUntil, err := time.Parse(time.RFC3339Nano, g.ExpiresAt)
	if err != nil {
		return Status{}, errors.New("NODE_RUNTIME_GRANT_INVALID")
	}
	if !leaseUntil.After(time.Now()) {
		return Status{}, errors.New("NODE_RUNTIME_LEASE_EXPIRED")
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
	deadline := leaseUntil
	for _, s := range []string{r.Snapshot.ObservedUntil, s.proof.ValidUntil} {
		v, _ := time.Parse(time.RFC3339Nano, s)
		if v.Before(deadline) {
			deadline = v
		}
	}
	return Status{
		Stage: "SHARING", RuntimeState: r.Runtime.State, ApplicationID: s.app, NodeID: s.node,
		Workload: g.Workload, SessionID: s.proof.ControlSessionID, LeaseID: g.LeaseID,
		NodeAddress: s.nodeAddress, IdentityBound: s.identityBound,
		validUntil: deadline, leaseUntil: leaseUntil,
	}, nil
}
