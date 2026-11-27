package nodesession

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"netease-music-mygo/internal/vcp/identity"
)

type Controller struct {
	exe, root          string
	open               func(context.Context, string, string) (agent, error)
	life               context.Context
	end                context.CancelFunc
	op                 sync.Mutex   // serializes ownership transfers, including the health reader
	mu                 sync.RWMutex // only the public projection
	st                 Status
	boundIdentity      *identity.Identity
	active             agent
	sharing            *session
	stopWatch          context.CancelFunc
	liveKitChallengeID string
}

func New(exe, root string) *Controller {
	life, end := context.WithCancel(context.Background())
	return &Controller{exe: exe, root: root, open: openAgent, life: life, end: end, st: Status{Stage: "IDLE"}}
}
func (c *Controller) Status() Status {
	c.mu.RLock()
	s := c.st
	c.mu.RUnlock()
	if s.Eligibility != "" && !s.evidenceUntil.After(time.Now()) {
		s.Eligibility = "EXPIRED"
		s.Reasons = ""
	}
	now := time.Now()
	if s.Stage == "SHARING" && !s.validUntil.After(now) {
		s.Stage = "DISCONNECTED"
		s.RuntimeState = ""
		s.LeaseID = ""
		s.SessionID = ""
		s.Error = "NODE_RUNTIME_OBSERVATION_EXPIRED"
		if !s.leaseUntil.IsZero() && !s.leaseUntil.After(now) {
			s.Error = "NODE_RUNTIME_LEASE_EXPIRED"
		}
	}
	return s
}
func (c *Controller) publish(v Status) { c.mu.Lock(); c.st = v; c.mu.Unlock() }

// BindIdentity binds a Web3 sovereign identity to this controller.
func (c *Controller) BindIdentity(id *identity.Identity) {
	c.mu.Lock()
	c.boundIdentity = id
	if id != nil {
		c.st.NodeAddress = id.Address
		c.st.IdentityBound = true
	} else {
		c.st.NodeAddress = ""
		c.st.IdentityBound = false
	}
	c.mu.Unlock()
}

// BoundIdentity returns the currently bound sovereign identity, if any.
func (c *Controller) BoundIdentity() *identity.Identity {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.boundIdentity
}

// GenerateContributionProof signs an EIP-191 proof of contribution for the active session.
func (c *Controller) GenerateContributionProof(bytesServed, packetsRelayed int64) (*identity.ContributionProof, error) {
	if bytesServed < 0 || packetsRelayed < 0 {
		return nil, errors.New("cannot generate contribution proof with negative metrics")
	}

	c.mu.RLock()
	id := c.boundIdentity
	st := c.st
	c.mu.RUnlock()

	if id == nil {
		return nil, errors.New("cannot generate contribution proof: no bound sovereign identity")
	}
	if st.Stage != "SHARING" || strings.TrimSpace(st.SessionID) == "" {
		return nil, errors.New("cannot generate contribution proof: node is not in active sharing session")
	}

	proof := &identity.ContributionProof{
		NodeAddress:    id.Address,
		Workload:       st.Workload,
		SessionID:      st.SessionID,
		BytesServed:    bytesServed,
		PacketsRelayed: packetsRelayed,
	}

	if err := identity.SignContribution(id, proof); err != nil {
		return nil, fmt.Errorf("sign contribution proof failed: %w", err)
	}

	return proof, nil
}
func (c *Controller) report(err error) error {
	s := c.Status()
	if err != nil {
		s.Error = err.Error()
	} else {
		s.Error = ""
	}
	c.publish(s)
	return err
}

// A caller deadline cancels one operation, never the successfully started child.
func (c *Controller) operation(ctx context.Context, fn func(context.Context) error) error {
	return c.withAgent(ctx, func(ctx context.Context) error {
		return c.report(fn(ctx))
	})
}

func (c *Controller) withAgent(ctx context.Context, fn func(context.Context) error) error {
	c.op.Lock()
	defer c.op.Unlock()
	if c.life.Err() != nil {
		return errors.New("NODE_CONTROLLER_CLOSED")
	}
	ctx, done := context.WithTimeout(ctx, 2*time.Minute)
	defer done()
	stop := context.AfterFunc(c.life, done)
	defer stop()
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn(ctx)
}
func (c *Controller) retire() error {
	if c.stopWatch != nil {
		c.stopWatch()
		c.stopWatch = nil
	}
	c.sharing = nil
	if c.active == nil {
		return nil
	}
	a := c.active
	c.active = nil
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	defer cancel()
	return a.close(ctx)
}
func (c *Controller) fresh(ctx context.Context) error {
	if err := c.retire(); err != nil {
		return err
	}
	a, err := c.open(ctx, c.exe, c.root)
	if err != nil {
		return err
	}
	c.active = a
	return nil
}
func (c *Controller) command(ctx context.Context, op string, p params) (reply, error) {
	r, err := c.active.call(ctx, op, p)
	if err != nil {
		return reply{}, fmt.Errorf("%s: %w", op, err)
	}
	return r, nil
}
func (c *Controller) step(ctx context.Context, op string) error {
	_, err := c.command(ctx, op, params{})
	return err
}
func (c *Controller) preflight(ctx context.Context, anonymous bool) error {
	if anonymous {
		if err := c.step(ctx, "inspect"); err != nil {
			return err
		}
		if err := c.step(ctx, "config"); err != nil {
			return err
		}
	}
	if err := c.step(ctx, "awake"); err != nil {
		return err
	}
	r, err := c.command(ctx, "inspect", params{})
	if err != nil {
		return err
	}
	return checkPreflight(r)
}
func (c *Controller) read(ctx context.Context, b *binding, owner, tenant, workload string) (*application, error) {
	r, err := c.command(ctx, "read", params{id: b.ApplicationID})
	if err != nil {
		return nil, err
	}
	a := r.Application
	return a, c.confirmApplication(a, b, owner, tenant, workload)
}

func (c *Controller) confirmApplication(a *application, b *binding, owner, tenant, workload string) error {
	if err := verifyApplication(a, b, owner, tenant); err != nil {
		return err
	}
	st := c.Status()
	st.Stage = a.State
	err := a.checkWorkload(workload)
	if err != nil {
		st = Status{Stage: "WORKLOAD_MISMATCH"}
	}
	st.ApplicationID, st.NodeID = a.ApplicationID, a.NodeID
	st.Workload, st.Capabilities, st.AdmissionState = workload, strings.Join(a.Capabilities, "、"), a.AdmissionState
	c.publish(st)
	return err
}

// The Agent owns the encrypted binding and identity. This random, nonsecret create key
// only lets the Cloud replay a lost create response for this installation.
func applicationKey(root string) (string, error) {
	p := filepath.Join(root, "flashmusic-application-key")
	read := func() (string, error) {
		f, e := os.Open(p)
		if e != nil {
			return "", e
		}
		defer f.Close()
		data, e := io.ReadAll(io.LimitReader(f, 33))
		if e != nil || len(data) != 32 {
			return "", errors.New("NODE_APPLICATION_KEY_INVALID")
		}
		if _, e = hex.DecodeString(string(data)); e != nil {
			return "", errors.New("NODE_APPLICATION_KEY_INVALID")
		}
		return "flashmusic-" + string(data), nil
	}
	if key, e := read(); !errors.Is(e, os.ErrNotExist) {
		return key, e
	}
	// Link publishes a complete, flushed value without replacing another caller's key.
	f, err := os.CreateTemp(root, ".flashmusic-application-key-*")
	if err != nil {
		return "", errors.New("NODE_APPLICATION_KEY_UNAVAILABLE")
	}
	defer os.Remove(f.Name())
	var buf [16]byte
	rand.Read(buf[:])
	s := hex.EncodeToString(buf[:])
	_, e := f.WriteString(s)
	if e == nil {
		e = f.Sync()
	}
	err = errors.Join(e, f.Close())
	if err != nil {
		return "", errors.New("NODE_APPLICATION_KEY_UNAVAILABLE")
	}
	if err = os.Link(f.Name(), p); errors.Is(err, os.ErrExist) {
		return read()
	} else if err != nil {
		return "", errors.New("NODE_APPLICATION_KEY_UNAVAILABLE")
	}
	return "flashmusic-" + s, nil
}

func (c *Controller) Apply(ctx context.Context, username, password string) error {
	return c.ApplyForWithIdentity(ctx, c.BoundIdentity(), username, password, SegmentCache)
}

func (c *Controller) ApplyFor(ctx context.Context, username, password, workload string) error {
	return c.ApplyForWithIdentity(ctx, c.BoundIdentity(), username, password, workload)
}

// ApplyWithIdentity applies for node admission using the sovereign Identity (Web3 Challenge-Response).
func (c *Controller) ApplyWithIdentity(ctx context.Context, id *identity.Identity, workload string) error {
	return c.ApplyForWithIdentity(ctx, id, "", "", workload)
}

// ApplyForWithIdentity applies for admission with an optional sovereign Identity and/or credentials.
func (c *Controller) ApplyForWithIdentity(ctx context.Context, id *identity.Identity, username, password, workload string) error {
	return c.operation(ctx, func(ctx context.Context) (err error) {
		if workload != SegmentCache && workload != LiveKit {
			return errors.New("NODE_APPLICATION_WORKLOAD_UNSUPPORTED")
		}
		if c.sharing != nil {
			return errors.New("请先停止共享，再重新申请")
		}
		if id == nil && (strings.TrimSpace(username) == "" || password == "") {
			return errors.New("请输入节点账户和密码或绑定主权身份")
		}
		if id != nil {
			c.BindIdentity(id)
		}
		nodeAddr := ""
		idBound := false
		if bId := c.BoundIdentity(); bId != nil {
			nodeAddr = bId.Address
			idBound = true
		}
		c.publish(Status{Stage: "IDLE", Workload: workload, NodeAddress: nodeAddr, IdentityBound: idBound})
		if err = c.fresh(ctx); err != nil {
			return err
		}
		defer func() { err = errors.Join(err, c.retire()) }()
		if err = c.step(ctx, "initialize"); err != nil {
			return err
		}
		if err = c.preflight(ctx, true); err != nil {
			return err
		}

		var r reply
		var p *portal
		if id != nil && strings.TrimSpace(username) == "" {
			// Challenge-Response authentication
			cRes, cErr := c.command(ctx, "auth_challenge", params{address: id.Address, workload: workload})
			if cErr == nil && cRes.Connectivity != nil && cRes.Connectivity.ChallengeID != "" {
				challengeObj := &identity.AuthChallenge{
					ChallengeID: cRes.Connectivity.ChallengeID,
					NodeAddress: id.Address,
					Workload:    workload,
					Timestamp:   time.Now().Unix(),
					Nonce:       cRes.Connectivity.ChallengeID,
				}
				authResp, sErr := identity.SignChallenge(id, challengeObj)
				if sErr != nil {
					return sErr
				}
				vRes, vErr := c.command(ctx, "auth_verify", params{
					address:   id.Address,
					challenge: authResp.ChallengeID,
					signature: authResp.Signature,
					pubkey:    authResp.PublicKey,
				})
				if vErr != nil {
					return vErr
				}
				p = vRes.Portal
			}
			if p == nil {
				// Fallback to address login for local agent stdiohost compatibility
				r, err := c.command(ctx, "login", params{username: id.Address, password: "web3-identity-signature"})
				if err != nil {
					return err
				}
				p = r.Portal
			}
		} else {
			r, err := c.command(ctx, "login", params{username: username, password: password})
			username, password = "", ""
			if err != nil {
				return err
			}
			p = r.Portal
		}

		if p == nil || !p.Authenticated || p.SubjectID == "" || p.TenantID == "" {
			return errors.New("NODE_PORTAL_NOT_AUTHENTICATED")
		}
		r, err = c.command(ctx, "binding", params{})
		if err != nil {
			return err
		}
		b := r.Binding
		if b == nil {
			key, e := applicationKey(c.root)
			if e != nil {
				return e
			}
			r, err = c.command(ctx, "create", params{key: key, workload: workload})
			if err != nil {
				return err
			}
			a := r.Application
			if a == nil || a.SubjectID != p.SubjectID || a.TenantID != p.TenantID || a.ApplicationID == "" || a.NodeID == "" {
				return errors.New("NODE_APPLICATION_OWNER_MISMATCH")
			}
			b = &binding{ApplicationID: a.ApplicationID, NodeID: a.NodeID}
			if err := c.confirmApplication(a, b, p.SubjectID, p.TenantID, workload); err != nil {
				return err
			}
		} else if b.KeyID == "" {
			if _, err := c.read(ctx, b, p.SubjectID, p.TenantID, workload); err != nil {
				return err
			}
		}
		if b.ApplicationID == "" || b.NodeID == "" {
			return errors.New("NODE_BINDING_INCOMPLETE")
		}
		if b.KeyID == "" {
			r, err = c.command(ctx, "register", params{id: b.ApplicationID})
			if err != nil {
				return err
			}
			if r.Identity == nil || r.Identity.ApplicationID != b.ApplicationID || r.Identity.NodeID != b.NodeID || r.Identity.KeyID == "" {
				return errors.New("NODE_IDENTITY_BINDING_MISMATCH")
			}
			b = r.Identity
		}
		r, err = c.command(ctx, "attach", params{})
		if err != nil {
			return err
		}
		if !boundRuntime(r) || r.Runtime.NodeID != b.NodeID || r.Runtime.OwnerID != p.SubjectID {
			return errors.New("NODE_BOUND_SESSION_MISMATCH")
		}
		boot := r.Runtime.BootID
		a, err := c.read(ctx, b, p.SubjectID, p.TenantID, workload)
		if err != nil {
			return err
		}
		if a.State != "IDENTITY_VERIFIED" {
			return admissionResult(a.State)
		}
		// Media qualification uses the bound ICE check after the signed application is submitted.
		if workload == SegmentCache {
			if _, err = verifyProof(ctx, c.active, b, boot, ""); err != nil {
				return err
			}
		}
		if err = c.preflight(ctx, false); err != nil {
			return err
		}
		a, err = c.read(ctx, b, p.SubjectID, p.TenantID, workload)
		if err != nil {
			return err
		}
		if a.State != "IDENTITY_VERIFIED" {
			return admissionResult(a.State)
		}
		// Persist no credentials or authority. Action/version are stable across a lost submit.
		r, err = c.command(ctx, "submit", params{id: b.ApplicationID, version: a.Version, key: "flashmusic-submit-" + a.Version})
		if err != nil {
			return err
		}
		if err = c.confirmApplication(r.Application, b, p.SubjectID, p.TenantID, workload); err != nil {
			return err
		}
		return admissionResult(r.Application.State)
	})
}
func admissionResult(state string) error {
	switch state {
	case "SUBMITTED", "PROBING", "QUALIFIED", "WAITLIST", "APPROVED":
		return nil
	}
	return fmt.Errorf("当前申请状态：%s", state)
}

func (c *Controller) Start(ctx context.Context) error {
	return c.checkBound(ctx, SegmentCache, true)
}

// StartFor checks Cloud approval and proof for the requested workload and starts sharing.
func (c *Controller) StartFor(ctx context.Context, workload string) error {
	if workload != SegmentCache && workload != LiveKit {
		return errors.New("NODE_WORKLOAD_UNSUPPORTED")
	}
	return c.checkBound(ctx, workload, true)
}

// CheckLiveKit reads Cloud evidence through the bound Agent without starting sharing.
func (c *Controller) CheckLiveKit(ctx context.Context) error {
	return c.checkBound(ctx, LiveKit, false)
}

func (c *Controller) checkBound(ctx context.Context, workload string, startSharing bool) error {
	return c.operation(ctx, func(ctx context.Context) (err error) {
		if c.sharing != nil {
			if workload != SegmentCache {
				return errors.New("请先停止当前缓存共享")
			}
			if err := c.refresh(ctx); err != nil {
				return c.disconnect(err)
			}
			return nil
		}
		reusingLiveKit := workload == LiveKit && startSharing && c.liveKitChallengeID != "" && c.active != nil
		if !reusingLiveKit {
			// Attach a new generation: an existing ADMISSION connection cannot issue a runtime grant.
			c.publish(Status{Stage: "IDLE", Workload: workload})
			if err = c.fresh(ctx); err != nil {
				return err
			}
		}
		defer func() {
			if err != nil || (!startSharing && c.Status().Eligibility != "ELIGIBLE") {
				c.liveKitChallengeID = ""
				err = errors.Join(err, c.retire())
			}
		}()
		op := "attach"
		if reusingLiveKit {
			op = "snapshot"
		}
		r, err := c.command(ctx, op, params{})
		if err != nil {
			return err
		}
		if !boundRuntime(r) {
			return errors.New("NODE_BOUND_SESSION_MISMATCH")
		}
		v := r.Runtime
		r, err = c.command(ctx, "binding", params{})
		if err != nil {
			return err
		}
		b := r.Binding
		if b == nil || b.NodeID != v.NodeID || b.KeyID == "" || b.ApplicationID == "" {
			return errors.New("NODE_BINDING_INCOMPLETE")
		}
		a, err := c.read(ctx, b, v.OwnerID, "", workload)
		if err != nil {
			return err
		}
		if startSharing && a.State != "APPROVED" {
			return fmt.Errorf("申请尚未获准共享：%s", a.State)
		}
		mode := ""
		if workload == LiveKit {
			mode = "ICE_P2P"
		}
		var proof *connectivity
		if workload == LiveKit && startSharing && c.liveKitChallengeID != "" {
			proof, err = verifyChallengeProof(ctx, c.active, b, v.BootID, c.liveKitChallengeID)
		} else {
			proof, err = verifyProof(ctx, c.active, b, v.BootID, mode)
		}
		if err != nil {
			return err
		}
		if workload == LiveKit {
			c.liveKitChallengeID = proof.ChallengeID
			st := c.Status()
			if err := st.observeLiveKit(proof); err != nil {
				return err
			}
			if st.Mode != mode || st.Transport != "UDP_ICE" {
				st.Eligibility, st.Reasons = "", ""
				c.publish(st)
				return fmt.Errorf("已请求 ICE_P2P / UDP_ICE，云端回读 %s / %s", st.Mode, st.Transport)
			}
			c.publish(st)
			if !startSharing {
				return nil
			}
		}
		if err = c.preflight(ctx, false); err != nil {
			return err
		}
		nodeAddr := ""
		idBound := false
		if bId := c.BoundIdentity(); bId != nil {
			nodeAddr = bId.Address
			idBound = true
		}
		s := &session{
			app: b.ApplicationID, node: b.NodeID, owner: v.OwnerID, boot: v.BootID, workload: workload, proof: proof,
			nodeAddress: nodeAddr, identityBound: idBound,
		}
		r, err = c.command(ctx, "start", params{})
		if err != nil {
			return err
		}
		if _, err = s.live(ctx, c.active, r); err != nil {
			return err
		}
		r, err = c.command(ctx, "snapshot", params{})
		if err != nil {
			return err
		}
		st, err := s.live(ctx, c.active, r)
		if err != nil {
			return err
		}
		c.sharing = s
		c.publish(st)
		c.watch(s)
		return nil
	})
}
func (c *Controller) refresh(ctx context.Context) error {
	r, err := c.command(ctx, "snapshot", params{})
	if err != nil {
		return err
	}
	st, err := c.sharing.live(ctx, c.active, r)
	if err == nil {
		c.publish(st)
	}
	return err
}
func (c *Controller) disconnect(err error) error {
	st := c.Status()
	st.Stage = "DISCONNECTED"
	st.RuntimeState = ""
	st.SessionID = ""
	st.LeaseID = ""
	st.Error = err.Error()
	c.publish(st)
	return errors.Join(err, c.retire())
}
func (c *Controller) watch(s *session) {
	ctx, end := context.WithCancel(c.life)
	c.stopWatch = end
	go func() {
		timer := time.NewTicker(3 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			c.op.Lock()
			if ctx.Err() != nil || c.sharing != s {
				c.op.Unlock()
				return
			}
			call, cancel := context.WithTimeout(ctx, 8*time.Second)
			err := c.refresh(call)
			cancel()
			if err != nil {
				c.report(c.disconnect(err))
			}
			c.op.Unlock()
			if err != nil {
				return
			}
		}
	}()
}
func (c *Controller) stop(ctx context.Context) error {
	if c.active == nil {
		return nil
	}
	var err error
	if c.sharing != nil {
		var r reply
		r, err = c.command(ctx, "drain", params{})
		if err == nil && (r.Runtime == nil || r.Runtime.Grant != nil || r.Runtime.State == "RUNNING") {
			err = errors.New("NODE_DRAIN_UNCONFIRMED")
		}
		if err == nil {
			r, err = c.command(ctx, "snapshot", params{})
			if err == nil && (r.Runtime == nil || r.Runtime.Grant != nil || r.Runtime.State == "RUNNING") {
				err = errors.New("NODE_DRAIN_UNCONFIRMED")
			}
		}
	}
	st := c.Status()
	if st.Stage == "SHARING" {
		st.Stage = "APPROVED"
	}
	st.SessionID = ""
	st.LeaseID = ""
	st.RuntimeState = ""
	err = errors.Join(err, c.retire())
	if err != nil {
		st.Stage = "DISCONNECTED"
		st.Error = err.Error()
	}
	c.publish(st)
	return err
}
func (c *Controller) Stop(ctx context.Context) error { return c.operation(ctx, c.stop) }
func (c *Controller) Close() {
	c.end()
	c.BindIdentity(nil)
	c.op.Lock()
	defer c.op.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c.report(c.stop(ctx))
}
