package edgemedia

import (
	"context"
	"math"
)

// NodeAdmissionProvider is the Cloud-owned transport boundary. Implementations
// fetch an admission bundle from the authoritative Cloud; they do not mint
// grants, device identities, or revocation versions locally.
type NodeAdmissionProvider interface {
	FetchAdmission(context.Context, NodeAdmissionRequest) (MeshAdmissionBundle, error)
}

type NodeAdmissionRequest struct {
	SessionID         string
	NodeID            string
	AuthorityDomainID string
	Environment       string
	RegionEpoch       string
}

type NodeAdmissionRuntimeConfig struct {
	Provider        NodeAdmissionProvider
	AllowProduction bool
	NowMs           func() float64
}

type NodeAdmissionRuntime struct {
	provider        NodeAdmissionProvider
	allowProduction bool
	nowMs           func() float64
}

func NewNodeAdmissionRuntime(config NodeAdmissionRuntimeConfig) *NodeAdmissionRuntime {
	return &NodeAdmissionRuntime{provider: config.Provider, allowProduction: config.AllowProduction, nowMs: config.NowMs}
}

// Admit is the only runtime entry point for node resource admission. It
// verifies a Cloud-issued bundle and binds every result to the caller's
// requested session/node/authority/epoch. Missing providers, malformed input,
// revoked state, scope drift, and production without explicit opt-in all fail
// closed.
func (r *NodeAdmissionRuntime) Admit(ctx context.Context, request NodeAdmissionRequest) (MeshAdmissionResult, error) {
	if r == nil || r.provider == nil || ctx == nil || ctx.Err() != nil ||
		!meshRefs(map[string]any{"sessionId": request.SessionID, "nodeId": request.NodeID, "authorityDomainId": request.AuthorityDomainID}, "sessionId", "nodeId", "authorityDomainId") ||
		!meshEnvironment(request.Environment) || !meshCounterValid(request.RegionEpoch, false) ||
		(request.Environment == "production" && !r.allowProduction) {
		return MeshAdmissionResult{}, ErrMeshAdmissionUnavailable
	}
	bundle, err := r.provider.FetchAdmission(ctx, request)
	if err != nil || ctx.Err() != nil {
		return MeshAdmissionResult{}, ErrMeshAdmissionUnavailable
	}
	if bundle.SessionID == "" {
		return MeshAdmissionResult{}, ErrMeshAdmissionUnavailable
	}
	if r.nowMs != nil {
		now := r.nowMs()
		if math.IsNaN(now) || math.IsInf(now, 0) {
			return MeshAdmissionResult{}, ErrMeshAdmissionUnavailable
		}
		bundle.NowMs = now
	}
	result, err := VerifyMeshAdmissionBundle(bundle)
	if err != nil || result.State != "active" || result.SessionID != request.SessionID || result.NodeID != request.NodeID {
		return MeshAdmissionResult{}, ErrMeshAdmissionUnavailable
	}
	grant, err := admissionObject(bundle.Grant)
	if err != nil || text(grant["authorityDomainId"]) != request.AuthorityDomainID || text(grant["environment"]) != request.Environment || text(grant["regionEpoch"]) != request.RegionEpoch {
		return MeshAdmissionResult{}, ErrMeshAdmissionUnavailable
	}
	return result, nil
}
