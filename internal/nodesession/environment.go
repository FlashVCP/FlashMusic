package nodesession

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var localEnvironmentKeys = [...]string{"network", "configuration", "cpu", "disk", "directory", "power", "version", "sleep"}

type EnvironmentReport struct {
	ObservedAt, ValidUntil time.Time
	Checks                 map[string]EnvironmentCheck
}

type EnvironmentCheck struct {
	State, Detail string
}

func localEnvironment(r reply, now time.Time) (EnvironmentReport, error) {
	if r.Runtime == nil || r.Runtime.Environment == nil {
		return EnvironmentReport{}, errors.New("NODE_PREFLIGHT_MISSING")
	}
	e := r.Runtime.Environment
	observed, observedErr := time.Parse(time.RFC3339Nano, e.ObservedAt)
	until, untilErr := time.Parse(time.RFC3339Nano, e.ValidUntil)
	if (e.Scope != "" && e.Scope != "LOCAL_PREFLIGHT") || observedErr != nil || untilErr != nil || observed.After(now) || !until.After(now) {
		return EnvironmentReport{}, errors.New("NODE_PREFLIGHT_STALE")
	}
	report := EnvironmentReport{ObservedAt: observed, ValidUntil: until, Checks: make(map[string]EnvironmentCheck, len(localEnvironmentKeys))}
	for _, key := range localEnvironmentKeys {
		if item, ok := e.Checks[key]; ok {
			report.Checks[key] = EnvironmentCheck(item)
		}
	}
	return report, nil
}

// InspectEnvironment reads local evidence without changing configuration,
// acquiring a grant, or changing the lifetime of an active Agent.
func (c *Controller) InspectEnvironment(ctx context.Context) (report EnvironmentReport, err error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err = c.withAgent(ctx, func(ctx context.Context) (err error) {
		a := c.active
		if a == nil {
			a, err = c.open(ctx, c.exe, c.root)
			if err != nil {
				return err
			}
			defer func() {
				closeCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()
				err = errors.Join(err, a.close(closeCtx))
			}()
			if _, err := a.call(ctx, "initialize", params{}); err != nil {
				return fmt.Errorf("initialize: %w", err)
			}
		}
		r, err := a.call(ctx, "inspect", params{})
		if err != nil {
			return fmt.Errorf("inspect: %w", err)
		}
		report, err = localEnvironment(r, time.Now())
		return err
	})
	return report, err
}
