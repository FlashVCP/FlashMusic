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
)

type Controller struct {
	exe, root string
	open      func(context.Context, string, string) (agent, error)
	life      context.Context
	end       context.CancelFunc
	op        sync.Mutex   // serializes ownership transfers, including the health reader
	mu        sync.RWMutex // only the public projection
	st        Status
	active    agent
	sharing   *session
	stopWatch context.CancelFunc
}

func New(exe, root string) *Controller {
	life, end := context.WithCancel(context.Background())
	return &Controller{exe: exe, root: root, open: openAgent, life: life, end: end, st: Status{Stage: "IDLE"}}
}
func (c *Controller) Status() Status {
	c.mu.RLock()
	s := c.st
	c.mu.RUnlock()
	if s.Stage == "SHARING" && !s.validUntil.After(time.Now()) {
		s.Stage = "DISCONNECTED"
		s.LeaseID = ""
		s.SessionID = ""
		s.Error = "NODE_RUNTIME_OBSERVATION_EXPIRED"
	}
	return s
}
func (c *Controller) publish(v Status) { c.mu.Lock(); c.st = v; c.mu.Unlock() }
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
	c.op.Lock()
	defer c.op.Unlock()
	if c.life.Err() != nil {
		return c.report(errors.New("NODE_CONTROLLER_CLOSED"))
	}
	ctx, done := context.WithTimeout(ctx, 2*time.Minute)
	defer done()
	stop := context.AfterFunc(c.life, done)
	defer stop()
	if err := ctx.Err(); err != nil {
		return c.report(err)
	}
	return c.report(fn(ctx))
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
func (c *Controller) read(ctx context.Context, b *binding, owner, tenant string) (*application, error) {
	r, err := c.command(ctx, "read", params{id: b.ApplicationID})
	if err != nil {
		return nil, err
	}
	if err := verifyApplication(r.Application, b, owner, tenant); err != nil {
		return nil, err
	}
	a := r.Application
	c.publish(Status{Stage: a.State, ApplicationID: a.ApplicationID, NodeID: a.NodeID})
	return a, nil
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
	return c.operation(ctx, func(ctx context.Context) (err error) {
		if c.sharing != nil {
			return errors.New("请先停止共享，再重新申请")
		}
		if strings.TrimSpace(username) == "" || password == "" {
			return errors.New("请输入节点账户和密码")
		}
		if err = c.fresh(ctx); err != nil {
			return err
		}
		defer func() { err = errors.Join(err, c.retire()) }()
		c.publish(Status{Stage: "IDLE"})
		if err = c.step(ctx, "initialize"); err != nil {
			return err
		}
		if err = c.preflight(ctx, true); err != nil {
			return err
		}
		r, err := c.command(ctx, "login", params{username: username, password: password})
		username, password = "", ""
		if err != nil {
			return err
		}
		p := r.Portal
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
			r, err = c.command(ctx, "create", params{key: key})
			if err != nil {
				return err
			}
			a := r.Application
			if a == nil || a.SubjectID != p.SubjectID || a.TenantID != p.TenantID || a.ApplicationID == "" || a.NodeID == "" {
				return errors.New("NODE_APPLICATION_OWNER_MISMATCH")
			}
			b = &binding{ApplicationID: a.ApplicationID, NodeID: a.NodeID}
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
		a, err := c.read(ctx, b, p.SubjectID, p.TenantID)
		if err != nil {
			return err
		}
		if a.State != "IDENTITY_VERIFIED" {
			return admissionResult(a.State)
		}
		if _, err = verifyProof(ctx, c.active, b, boot); err != nil {
			return err
		}
		if err = c.preflight(ctx, false); err != nil {
			return err
		}
		a, err = c.read(ctx, b, p.SubjectID, p.TenantID)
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
		if err = verifyApplication(r.Application, b, p.SubjectID, p.TenantID); err != nil {
			return err
		}
		c.publish(Status{Stage: r.Application.State, ApplicationID: b.ApplicationID, NodeID: b.NodeID})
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
	return c.operation(ctx, func(ctx context.Context) (err error) {
		if c.sharing != nil {
			if err := c.refresh(ctx); err != nil {
				return c.disconnect(err)
			}
			return nil
		}
		// Attach a new generation: an existing ADMISSION connection cannot issue a runtime grant.
		if err = c.fresh(ctx); err != nil {
			return err
		}
		defer func() {
			if err != nil {
				err = errors.Join(err, c.retire())
			}
		}()
		r, err := c.command(ctx, "attach", params{})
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
		a, err := c.read(ctx, b, v.OwnerID, "")
		if err != nil {
			return err
		}
		if a.State != "APPROVED" {
			return fmt.Errorf("申请尚未获准共享：%s", a.State)
		}
		proof, err := verifyProof(ctx, c.active, b, v.BootID)
		if err != nil {
			return err
		}
		if err = c.preflight(ctx, false); err != nil {
			return err
		}
		s := &session{app: b.ApplicationID, node: b.NodeID, owner: v.OwnerID, boot: v.BootID, proof: proof}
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
	c.op.Lock()
	defer c.op.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c.report(c.stop(ctx))
}
