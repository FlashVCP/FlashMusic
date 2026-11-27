package nodesession

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// A recovered media application must never activate the cache runtime for a cache start.
func TestCacheStartRejectsRecoveredMediaBinding(t *testing.T) {
	c, a := testController(t, "APPROVED")
	a.capability = "MEDIA_LIVEKIT"
	if err := c.Start(t.Context()); err == nil || a.starts != 0 || c.Status().LeaseID != "" || c.Status().Stage == "APPROVED" {
		t.Fatalf("started cache for a media application: %v %+v", err, c.Status())
	}
}

// A missing default connectivity proof cannot block media submission or manufacture an eligibility decision.
func TestMediaApplyAndReadCloudDecision(t *testing.T) {
	c, a := testController(t, "IDENTITY_VERIFIED")
	a.unbound = true
	a.invalid = "wrong-key"
	if err := c.ApplyFor(t.Context(), "someone", "example-password", LiveKit); err != nil {
		t.Fatal(err)
	}
	got := c.Status()
	if !a.submitted || got.Workload != LiveKit || got.Capabilities != LiveKit || got.Eligibility != "" || got.Reasons != "" || got.Stage != "SUBMITTED" || got.ProofID != "" || got.Transport != "" {
		t.Fatalf("lost requested media admission or cloud decision: %+v", got)
	}
	a.state = "PROBING"
	a.invalid = ""
	if err := c.CheckLiveKit(t.Context()); err != nil {
		t.Fatal(err)
	}
	got = c.Status()
	if got.ProofID != "proof1" || got.ProfileID != "profile1" || got.Mode != "ICE_P2P" || got.Transport != "UDP_ICE" ||
		got.Eligibility != "INELIGIBLE" || got.Stage != "PROBING" || !a.closed || a.starts != 0 {
		t.Fatalf("misrepresented media evidence or leaked child: %+v", got)
	}
}

// A refused ICE command or unexpected TCP result must never fall back to cache or display ICE eligibility.
func TestCheckLiveKitNoFallback(t *testing.T) {
	for _, mismatch := range []string{"ice-refused", "ice-returned-tls"} {
		t.Run(mismatch, func(t *testing.T) {
			c, a := testController(t, "PROBING")
			a.capability, a.invalid = LiveKit, mismatch
			err := c.CheckLiveKit(t.Context())
			st := c.Status()
			if err == nil || st.Stage != "PROBING" || st.Eligibility != "" || st.LeaseID != "" || a.starts != 0 || !a.closed {
				t.Fatalf("unsupported ICE check became media eligibility: %v %+v", err, st)
			}
			if mismatch == "ice-refused" && !strings.Contains(st.Error, "CONNECTIVITY_ICE_CHECK_FAILED") {
				t.Fatalf("lost actual check failure: %v", err)
			}
			if mismatch == "ice-returned-tls" && (st.Mode != "IPV6_DIRECT" || st.Transport != "TCP_TLS") {
				t.Fatalf("lost actual transport: %+v", st)
			}
		})
	}
}

// A failed or stale media check cannot retain a previously displayed positive decision or acquire a lease.
func TestMediaCheckFencesStaleOrForeignDecision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, a := testController(t, "APPROVED")
		a.capability = LiveKit
		a.invalid = "eligible-short"
		if err := c.CheckLiveKit(t.Context()); err != nil || c.Status().Eligibility != "ELIGIBLE" || a.starts != 0 {
			t.Fatalf("failed to expose fresh capacity decision: %v %+v", err, c.Status())
		}
		time.Sleep(time.Second)
		if c.Status().Eligibility != "EXPIRED" {
			t.Fatal("retained expired workload judgement")
		}
		a.invalid = "foreign-profile"
		if err := c.CheckLiveKit(t.Context()); err == nil || c.Status().Eligibility != "" || a.starts != 0 {
			t.Fatalf("displayed unrelated capacity profile: %v %+v", err, c.Status())
		}
	})
}

// Retrying with another workload leaves the original binding intact and never silently submits it.
func TestApplyRejectsMismatchingExistingCache(t *testing.T) {
	c, a := testController(t, "IDENTITY_VERIFIED")
	if err := c.ApplyFor(t.Context(), "someone", "example-password", LiveKit); err == nil || a.created || a.submitted || a.registered || a.reads != 0 {
		t.Fatal("retried unrelated cache application as live media")
	}
	if st := c.Status(); st.Capabilities != SegmentCache || st.Workload != LiveKit {
		t.Fatalf("operator cannot identify the binding: %+v", st)
	}
}

// Concurrent first use and later retries must select the same complete key.
func TestApplicationKeyFirstPublication(t *testing.T) {
	root := t.TempDir()
	var g sync.WaitGroup
	type result struct {
		key string
		err error
	}
	got := make(chan result, 32)
	start := make(chan struct{})
	for range 32 {
		g.Go(func() { <-start; k, err := applicationKey(root); got <- result{k, err} })
	}
	close(start)
	g.Wait()
	close(got)
	stable, err := applicationKey(root)
	if err != nil {
		t.Fatal(err)
	}
	for r := range got {
		if r.err != nil || r.key != stable {
			t.Fatalf("partial or different key: %v", r.err)
		}
	}
}

// A submitted application cannot start sharing until a new bound process sees approval.
func TestStartWaitsForApproval(t *testing.T) {
	c, a := testController(t, "SUBMITTED")
	if err := c.Start(t.Context()); err == nil {
		t.Fatal("started a pending application")
	}
	if got := c.Status(); got.Stage != "SUBMITTED" || got.LeaseID != "" || got.NodeID != "node1" {
		t.Fatalf("incorrect projection: %+v", got)
	}
	if a.started {
		t.Fatal("requested a lease before approval")
	}
}

// A claim acknowledgement (including an early read) grants nothing until a verified signed read arrives.
func TestClaimReceiptWaitsForProof(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, a := testController(t, "APPROVED")
		a.invalid = "early-ack"
		if err := c.Start(t.Context()); err != nil || a.reads < 2 || c.Status().Stage != "SHARING" {
			t.Fatalf("did not wait for verification: %v", err)
		}
	})
}

// A grant tied to another boot, or one already expired, cannot produce a sharing UI.
func TestStartChecksActualGrant(t *testing.T) {
	for _, kind := range []string{"wrong-boot", "expired", "wrong-proof", "disconnected", "not-running", "replaced-lease", "changed-profile", "wrong-workload", "missing-capability-grant"} {
		t.Run(kind, func(t *testing.T) {
			c, a := testController(t, "APPROVED")
			a.invalid = kind
			if err := c.Start(t.Context()); err == nil || c.Status().Stage == "SHARING" || !a.closed {
				t.Fatalf("unsafe start: %v %+v closed=%t", err, c.Status(), a.closed)
			}
		})
	}
}

// A valid start outlives the button's context; repeated start does not spawn a second agent and stop clears the grant.
func TestLeaseOwnerLivesUntilStop(t *testing.T) {
	c, a := testController(t, "APPROVED")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := c.Status(); got.Stage != "SHARING" || got.LeaseID != "lease1" || got.SessionID != "session1" || a.closed || a.starts != 1 {
		t.Fatalf("missing active lease: %+v", got)
	}
	if err := c.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := c.Status(); got.Stage != "APPROVED" || got.LeaseID != "" || got.SessionID != "" || !a.closed || a.started {
		t.Fatalf("unclean stop: %+v", got)
	}
}

// An expired control observation masks sharing immediately without stopping the independent owner.
func TestStatusExpiresBeforeMonitor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, a := testController(t, "APPROVED")
		a.invalid = "short-control"
		if err := c.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(600 * time.Millisecond)
		if st := c.Status(); st.Stage == "SHARING" || st.LeaseID != "" || st.SessionID != "" || st.NodeID != "node1" {
			t.Fatalf("displayed expired authority: %+v", st)
		}
		if err := c.Stop(t.Context()); err != nil || a.started || !a.closed {
			t.Fatal("expired projection lost process ownership")
		}
	})
}

// Fresh signed evidence can confirm a replacement capacity profile on the same proof and lease.
func TestGrantWithRefreshedProfile(t *testing.T) {
	c, a := testController(t, "APPROVED")
	a.invalid = "refreshed"
	if err := c.Start(t.Context()); err != nil || c.Status().LeaseID != "lease1" {
		t.Fatalf("valid refreshed profile rejected: %v", err)
	}
}

// Preflight failure must precede transmitting credentials or submitting a request.
func TestApplyFailedPreflight(t *testing.T) {
	c, a := testController(t, "IDENTITY_VERIFIED")
	a.badPreflight = true
	err := c.Apply(t.Context(), "someone", "example-password")
	if err == nil || a.login || a.submitted || strings.Contains(c.Status().Error, "example-password") {
		t.Fatal("preflight did not fence admission")
	}
}

// Retrying Apply with an existing binding must use its application and submit only after device-bound evidence.
func TestApplyRecoversBoundApplication(t *testing.T) {
	c, a := testController(t, "IDENTITY_VERIFIED")
	if err := c.Apply(t.Context(), "someone", "example-password"); err != nil {
		t.Fatal(err)
	}
	if !a.submitted || a.created || a.registered || !a.closed || c.Status().Stage != "SUBMITTED" {
		t.Fatalf("did not reuse selection: %+v", c.Status())
	}
}

// A new device creates/selects a single application, registers its identity, and rejects proof from a different key.
func TestFirstAdmissionProofMismatch(t *testing.T) {
	c, a := testController(t, "IDENTITY_VERIFIED")
	a.unbound = true
	a.invalid = "wrong-key"
	if err := c.Apply(t.Context(), "someone", "example-password"); err == nil {
		t.Fatal("submitted foreign evidence")
	}
	if !a.created || !a.registered || a.submitted {
		t.Fatal("incorrect enrollment")
	}
}

// An anonymous environment check owns only a short-lived Agent and leaves sharing idle.
func TestNodeInspectEnvironmentAnonymous(t *testing.T) {
	c, a := testController(t, "APPROVED")
	before := c.Status()
	report, err := c.InspectEnvironment(t.Context())
	if err != nil || report.Checks["network"].State != "passed" || report.Checks["upload"].State != "" {
		t.Fatalf("unexpected local evidence: %+v, %v", report, err)
	}
	if !a.closed || a.login || a.started || a.claimMode != "" || c.Status() != before {
		t.Fatalf("local inspection changed the node session: %+v", c.Status())
	}
}

// Checking the environment of a sharing node retains its Agent, grant and runtime state.
func TestNodeInspectEnvironmentKeepsSharing(t *testing.T) {
	c, a := testController(t, "APPROVED")
	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	before := c.Status()
	if before.RuntimeState != "WAITING" {
		t.Fatalf("waiting and executing are distinct: %+v", before)
	}
	a.badPreflight = true
	report, err := c.InspectEnvironment(t.Context())
	if err != nil || report.Checks["disk"].State != "" {
		t.Fatalf("incomplete observation must remain visible: %+v, %v", report, err)
	}
	if a.closed || !a.started || c.Status() != before {
		t.Fatalf("environment inspection interrupted sharing: %+v", c.Status())
	}
}

type fixtureAgent struct {
	capability, claimMode                                                                         string
	reads                                                                                         int
	state, invalid                                                                                string
	started, closed, badPreflight, login, submitted, created, registered, unbound                 bool
	authChallenged, authVerified, disableChallenge                                                bool
	starts                                                                                        int
}

func testController(t *testing.T, state string) (*Controller, *fixtureAgent) {
	t.Helper()
	a := &fixtureAgent{state: state}
	c := New("test-agent", t.TempDir())
	c.open = func(context.Context, string, string) (agent, error) { a.closed = false; return a, nil }
	t.Cleanup(c.Close)
	return c, a
}
func (a *fixtureAgent) close(context.Context) error { a.closed = true; return nil }
func (a *fixtureAgent) call(ctx context.Context, op string, p params) (reply, error) {
	if err := ctx.Err(); err != nil {
		return reply{}, err
	}
	if a.closed {
		return reply{}, errors.New("CLOSED")
	}
	if op == "create" {
		a.capability = p.workload
	}
	if op == "claim" {
		a.claimMode = p.mode
		if p.mode == "ICE_P2P" && a.invalid == "ice-refused" {
			return reply{}, errors.New("CONNECTIVITY_ICE_CHECK_FAILED")
		}
	}
	capability := a.capability
	if capability == "" {
		capability = "MEDIA_SEGMENT_CACHE"
	}
	application := &application{ApplicationID: "app1", NodeID: "node1", SubjectID: "owner1", TenantID: "tenant1", State: a.state, AdmissionState: a.state, Capabilities: []string{capability}, Version: "1", EcosystemSourceID: "flashmusic", ChannelID: "desktop"}
	b := &binding{ApplicationID: "app1", NodeID: "node1", KeyID: "key1"}
	e := &environment{Scope: "LOCAL_PREFLIGHT", ObservedAt: time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano), ValidUntil: time.Now().UTC().Add(time.Minute).Format(time.RFC3339Nano), Checks: map[string]check{}}
	for _, k := range []string{"network", "configuration", "cpu", "disk", "directory", "power", "version", "sleep"} {
		e.Checks[k] = check{State: "passed"}
	}
	if a.badPreflight {
		delete(e.Checks, "disk")
	}
	until := time.Now().UTC().Add(time.Minute).Format(time.RFC3339Nano)
	profile := &capabilityProfile{NodeID: "node1", BootID: "boot1", ProfileID: "profile1", ValidUntil: until}
	profile.Connectivity.ProofID, profile.Connectivity.Mode = "proof1", "IPV6_DIRECT"
	profile.Control.State, profile.Control.ObservedUntil = "CONNECTED", until
	profile.Workloads = map[string]workloadEligibility{LiveKit: {ReasonCodes: []string{"MEDIA_CERTIFICATION_REQUIRED"}}}
	proof := &connectivity{Status: "VERIFIED", NodeID: "node1", BootID: "boot1", KeyID: "key1", ChallengeID: "challenge1", ControlSessionID: "session1", ProofID: "proof1", ProfileID: "profile1", Profile: profile, ValidUntil: until}
	proof.Proof = &connectivityProof{ProofID: "proof1", NodeID: "node1", BootID: "boot1", KeyID: "key1", ChallengeID: "challenge1", Mode: "IPV6_DIRECT", Transport: "TCP_TLS", VerificationState: "VERIFIED", ValidUntil: until}
	if a.claimMode == "ICE_P2P" && a.invalid != "ice-returned-tls" {
		proof.Proof.Mode, proof.Proof.Transport, profile.Connectivity.Mode = "ICE_P2P", "UDP_ICE", "ICE_P2P"
	}
	if a.invalid == "eligible-short" {
		profile.Workloads[LiveKit] = workloadEligibility{Eligible: true}
		profile.Control.ObservedUntil = time.Now().Add(500 * time.Millisecond).Format(time.RFC3339Nano)
	}
	if a.invalid == "foreign-profile" {
		profile.BootID = "other-boot"
	}
	if a.invalid == "wrong-key" {
		proof.KeyID = "key2"
	}
	if a.invalid == "refreshed" && a.started {
		proof.ProfileID = "profile2"
		proof.Profile.ProfileID = "profile2"
	}
	r := reply{Runtime: &runtimeSnapshot{OwnerID: "owner1", NodeID: "node1", BootID: "boot1", Available: true, Admitted: true, State: "IDLE", Environment: e, Connectivity: proof}, Snapshot: snapshot{NodeID: "node1", State: "CONNECTED", Transport: "flashvcp-cloud", ObservedUntil: until}}
	switch op {
	case "auth_challenge":
		if a.disableChallenge {
			return reply{}, errors.New("auth_challenge unsupported")
		}
		a.authChallenged = true
		r.Connectivity = &connectivity{ChallengeID: "auth-challenge-test"}
	case "auth_verify":
		if a.disableChallenge {
			return reply{}, errors.New("auth_verify unsupported")
		}
		a.authVerified = true
		r.Portal = &portal{Authenticated: true, SubjectID: "owner1", TenantID: "tenant1"}
	case "login":
		a.login = true
		r.Portal = &portal{Authenticated: true, SubjectID: "owner1", TenantID: "tenant1"}
	case "binding":
		if !a.unbound {
			r.Binding = b
		}
	case "create":
		a.created = true
		r.Application = application
	case "register":
		a.registered = true
		a.unbound = false
		r.Identity = b
	case "read":
		r.Application = application
	case "claim", "proof":
		r.Connectivity = proof
		if op == "claim" {
			proof.Status = "CLAIM_RECEIVED"
		}
		if op == "proof" {
			a.reads++
			if a.invalid == "early-ack" && a.reads == 1 {
				proof.Status = "CLAIM_RECEIVED"
			}
		}
	case "submit":
		a.submitted = true
		a.state = "SUBMITTED"
		application.State = a.state
		r.Application = application
	case "start":
		a.started = true
		a.starts++
	case "drain":
		a.started = false
	case "initialize", "attach", "inspect", "config", "awake", "snapshot":
	default:
		return reply{}, errors.New("unexpected operation: " + op)
	}
	if a.started {
		// The real SEA reports WAITING until a task arrives; its local admission boolean is not Cloud authority.
		r.Runtime.State = "WAITING"
		r.Runtime.Admitted = false
		r.Runtime.Grant = &grant{NodeID: "node1", OwnerID: "owner1", BootID: "boot1", LeaseID: "lease1", ProofID: "proof1", ProfileID: "profile1", Workload: "MEDIA_SEGMENT_CACHE", CapabilityGrantID: "cap1", ExpiresAt: until}
		switch a.invalid {
		case "wrong-boot":
			r.Runtime.Grant.BootID = "other"
		case "expired":
			r.Runtime.Grant.ExpiresAt = "2000-01-01T00:00:00Z"
		case "wrong-proof":
			r.Runtime.Grant.ProofID = "different"
		case "disconnected":
			r.Snapshot.State = "DISCONNECTED"
		case "short-control":
			r.Snapshot.ObservedUntil = time.Now().Add(500 * time.Millisecond).Format(time.RFC3339Nano)
		case "replaced-lease":
			if op == "snapshot" {
				r.Runtime.Grant.LeaseID = "unrequested"
			}
		case "wrong-workload":
			r.Runtime.Grant.Workload = "OBJECT_CACHE"
		case "missing-capability-grant":
			r.Runtime.Grant.CapabilityGrantID = ""
		case "changed-profile":
			r.Runtime.Grant.ProfileID = "unconfirmed"
		case "refreshed":
			r.Runtime.Grant.ProfileID = "profile2"
		case "not-running":
			r.Runtime.State = "IDLE"
		}
	}
	return r, nil
}
