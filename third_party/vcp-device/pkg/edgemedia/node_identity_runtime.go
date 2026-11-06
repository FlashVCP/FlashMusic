package edgemedia

import (
	"context"
	"crypto/ed25519"
	"strconv"
)

// MeshDeviceRegistrar and MeshNodeController are the two Cloud-owned transport
// seams used by the runtime. They do not create local identity or ledger state.
type MeshDeviceRegistrar interface {
	Register(context.Context, string, string, string, []byte, ed25519.PrivateKey) (map[string]any, error)
}

type MeshNodeController interface {
	Control(context.Context, string, MeshNodeControlInput, ed25519.PrivateKey) (map[string]any, error)
}

// NodeIdentityStateStore persists only Cloud-issued identity metadata. Device
// private keys remain caller-owned and are never passed to this store.
type NodeIdentityStateStore interface {
	Save(context.Context, NodeIdentityRuntimeState) error
}

type NodeIdentityStateReader interface {
	Load(context.Context) (NodeIdentityRuntimeState, error)
}

type NodeIdentityRuntimeState struct {
	DeviceID, CredentialID, RegistrationVersion, DeviceRevocationVersion           string
	AuthorityDomainID, Environment, RegionEpoch, BootID, Sequence, ResourceVersion string
}

type NodeIdentityRuntimeConfig struct {
	Registrar         MeshDeviceRegistrar
	Controller        MeshNodeController
	StateStore        NodeIdentityStateStore
	StateReader       NodeIdentityStateReader
	Environment       string
	AuthorityDomainID string
	RegionEpoch       string
	AllowProduction   bool
}

type NodeIdentityRuntimeInput struct {
	Bearer, AccountID, RequestNonce string
	RequestID, IdempotencyKey       string
	BootID                          string
	Sequence, ExpectedVersion       string
}

type NodeIdentityRuntimeResult struct {
	DeviceID, CredentialID, RegistrationVersion, DeviceRevocationVersion string
	ControlReceipt                                                       map[string]any
}

type NodeIdentityRuntime struct {
	registrar         MeshDeviceRegistrar
	controller        MeshNodeController
	stateStore        NodeIdentityStateStore
	stateReader       NodeIdentityStateReader
	environment       string
	authorityDomainID string
	regionEpoch       string
	allowProduction   bool
}

func NewNodeIdentityRuntime(config NodeIdentityRuntimeConfig) *NodeIdentityRuntime {
	return &NodeIdentityRuntime{registrar: config.Registrar, controller: config.Controller, stateStore: config.StateStore, stateReader: config.StateReader, environment: config.Environment, authorityDomainID: config.AuthorityDomainID, regionEpoch: config.RegionEpoch, allowProduction: config.AllowProduction}
}

// RegisterAndHello performs the smallest usable Cloud identity lifecycle: it
// registers device-owned keys, requires Cloud's credentialId in the durable
// registration view, then sends a signed hello. No local identity is accepted
// as a substitute and no success is returned without a Cloud control receipt.
func (r *NodeIdentityRuntime) RegisterAndHello(ctx context.Context, input NodeIdentityRuntimeInput, encryptionPrivateKey []byte, signingPrivateKey ed25519.PrivateKey) (NodeIdentityRuntimeResult, error) {
	if r == nil || r.registrar == nil || r.controller == nil || ctx == nil || ctx.Err() != nil ||
		!meshRefs(map[string]any{"accountId": input.AccountID, "requestNonce": input.RequestNonce, "requestId": input.RequestID, "idempotencyKey": input.IdempotencyKey, "bootId": input.BootID, "authorityDomainId": r.authorityDomainID}, "accountId", "requestNonce", "requestId", "idempotencyKey", "bootId", "authorityDomainId") ||
		!meshEnvironment(r.environment) || !meshCounterValid(r.regionEpoch, false) || !meshCounterValid(input.Sequence, true) || !meshCounterValid(input.ExpectedVersion, true) ||
		(r.environment == "production" && !r.allowProduction) || len(signingPrivateKey) != ed25519.PrivateKeySize || len(encryptionPrivateKey) != 32 {
		return NodeIdentityRuntimeResult{}, ErrMeshDeviceInvalid
	}
	view, err := r.registrar.Register(ctx, input.Bearer, input.AccountID, input.RequestNonce, encryptionPrivateKey, signingPrivateKey)
	if err != nil || ctx.Err() != nil {
		return NodeIdentityRuntimeResult{}, ErrMeshDeviceInvalid
	}
	deviceID, credentialID := text(view["deviceId"]), text(view["credentialId"])
	if !meshRefs(map[string]any{"deviceId": deviceID, "credentialId": credentialID}, "deviceId", "credentialId") || view["state"] != "ACTIVE" || !meshCounterValid(view["registrationVersion"], false) || !meshCounterValid(view["deviceRevocationVersion"], true) {
		return NodeIdentityRuntimeResult{}, ErrMeshDeviceInvalid
	}
	controlInput := MeshNodeControlInput{RequestID: input.RequestID, IdempotencyKey: input.IdempotencyKey, NodeID: deviceID, CredentialID: credentialID, BootID: input.BootID, Sequence: input.Sequence, ExpectedVersion: input.ExpectedVersion, AuthorityDomainID: r.authorityDomainID, RegionEpoch: r.regionEpoch, Environment: r.environment, Audience: "flashmate-edge-control", AllowProduction: r.allowProduction}
	receipt, err := r.controller.Control(ctx, "hello", controlInput, signingPrivateKey)
	if err != nil || ctx.Err() != nil || receipt == nil || receipt["requestId"] != input.RequestID || !meshCounterValid(receipt["resourceVersion"], false) {
		return NodeIdentityRuntimeResult{}, ErrMeshDeviceInvalid
	}
	if _, ok := receipt["data"].(map[string]any); !ok {
		return NodeIdentityRuntimeResult{}, ErrMeshDeviceInvalid
	}
	if r.stateStore != nil {
		state := NodeIdentityRuntimeState{DeviceID: deviceID, CredentialID: credentialID, RegistrationVersion: text(view["registrationVersion"]), DeviceRevocationVersion: text(view["deviceRevocationVersion"]), AuthorityDomainID: r.authorityDomainID, Environment: r.environment, RegionEpoch: r.regionEpoch, BootID: input.BootID, Sequence: input.Sequence, ResourceVersion: text(receipt["resourceVersion"])}
		if err := r.stateStore.Save(ctx, state); err != nil {
			return NodeIdentityRuntimeResult{}, ErrMeshDeviceInvalid
		}
	}
	return NodeIdentityRuntimeResult{DeviceID: deviceID, CredentialID: credentialID, RegistrationVersion: text(view["registrationVersion"]), DeviceRevocationVersion: text(view["deviceRevocationVersion"]), ControlReceipt: receipt}, nil
}

type NodeHeartbeatRuntimeInput struct {
	RequestID, IdempotencyKey, BootID, Sequence, ExpectedVersion string
}

// Heartbeat consumes only persisted Cloud identity state and advances it from
// a Cloud control receipt. It never accepts a caller-supplied node or
// credential identity.
func (r *NodeIdentityRuntime) Heartbeat(ctx context.Context, input NodeHeartbeatRuntimeInput, signingPrivateKey ed25519.PrivateKey) (map[string]any, error) {
	if r == nil || r.controller == nil || r.stateReader == nil || ctx == nil || ctx.Err() != nil ||
		!meshRefs(map[string]any{"requestId": input.RequestID, "idempotencyKey": input.IdempotencyKey, "bootId": input.BootID, "authorityDomainId": r.authorityDomainID}, "requestId", "idempotencyKey", "bootId", "authorityDomainId") ||
		!meshCounterValid(input.Sequence, true) || !meshCounterValid(input.ExpectedVersion, true) || !meshEnvironment(r.environment) || !meshCounterValid(r.regionEpoch, false) ||
		(r.environment == "production" && !r.allowProduction) || len(signingPrivateKey) != ed25519.PrivateKeySize {
		return nil, ErrMeshDeviceInvalid
	}
	state, err := r.stateReader.Load(ctx)
	if err != nil || state.DeviceID == "" || state.CredentialID == "" || state.AuthorityDomainID != r.authorityDomainID || state.Environment != r.environment || state.RegionEpoch != r.regionEpoch || state.BootID != input.BootID {
		return nil, ErrMeshDeviceInvalid
	}
	if state.ResourceVersion == "" || input.ExpectedVersion != state.ResourceVersion {
		return nil, ErrMeshDeviceInvalid
	}
	if state.Sequence != "" {
		previous, previousErr := strconv.ParseUint(state.Sequence, 10, 64)
		current, currentErr := strconv.ParseUint(input.Sequence, 10, 64)
		if previousErr != nil || currentErr != nil || current <= previous {
			return nil, ErrMeshDeviceInvalid
		}
	}
	control := MeshNodeControlInput{RequestID: input.RequestID, IdempotencyKey: input.IdempotencyKey, NodeID: state.DeviceID, CredentialID: state.CredentialID, BootID: input.BootID, Sequence: input.Sequence, ExpectedVersion: input.ExpectedVersion, AuthorityDomainID: r.authorityDomainID, RegionEpoch: r.regionEpoch, Environment: r.environment, Audience: "flashmate-edge-control", AllowProduction: r.allowProduction}
	receipt, err := r.controller.Control(ctx, "heartbeat", control, signingPrivateKey)
	if err != nil || ctx.Err() != nil || receipt == nil || receipt["requestId"] != input.RequestID || !meshCounterValid(receipt["resourceVersion"], false) {
		return nil, ErrMeshDeviceInvalid
	}
	if _, ok := receipt["data"].(map[string]any); !ok {
		return nil, ErrMeshDeviceInvalid
	}
	if r.stateStore != nil {
		state.Sequence = input.Sequence
		state.ResourceVersion = text(receipt["resourceVersion"])
		if err := r.stateStore.Save(ctx, state); err != nil {
			return nil, ErrMeshDeviceInvalid
		}
	}
	return receipt, nil
}
