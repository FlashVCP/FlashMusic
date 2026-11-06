package edgemedia

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
)

var ErrMeshNodeIdentityState = errors.New("MESH_NODE_IDENTITY_STATE_INVALID")

type FileNodeIdentityStateStore struct {
	path string
	mu   sync.Mutex
}

func NewFileNodeIdentityStateStore(path string) (*FileNodeIdentityStateStore, error) {
	if path == "" || !filepath.IsAbs(path) {
		return nil, ErrMeshNodeIdentityState
	}
	return &FileNodeIdentityStateStore{path: filepath.Clean(path)}, nil
}

func (s *FileNodeIdentityStateStore) Save(ctx context.Context, state NodeIdentityRuntimeState) error {
	if s == nil || ctx == nil || ctx.Err() != nil || validateNodeIdentityState(state) != nil {
		return ErrMeshNodeIdentityState
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return ErrMeshNodeIdentityState
	}
	if info, err := os.Lstat(s.path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return ErrMeshNodeIdentityState
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return ErrMeshNodeIdentityState
	}
	tmp := s.path + ".tmp"
	file, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return ErrMeshNodeIdentityState
	}
	if err := file.Chmod(0600); err != nil {
		_ = file.Close()
		_ = os.Remove(tmp)
		return ErrMeshNodeIdentityState
	}
	ok := false
	defer func() {
		_ = file.Close()
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	if _, err = file.Write(raw); err != nil || file.Sync() != nil || file.Close() != nil {
		return ErrMeshNodeIdentityState
	}
	if err = os.Rename(tmp, s.path); err != nil {
		return ErrMeshNodeIdentityState
	}
	ok = true
	return nil
}

func (s *FileNodeIdentityStateStore) Load(ctx context.Context) (NodeIdentityRuntimeState, error) {
	if s == nil || ctx == nil || ctx.Err() != nil {
		return NodeIdentityRuntimeState{}, ErrMeshNodeIdentityState
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return NodeIdentityRuntimeState{}, err
	}
	info, err := os.Lstat(s.path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || info.Size() > 16*1024 {
		return NodeIdentityRuntimeState{}, ErrMeshNodeIdentityState
	}
	file, err := os.Open(s.path)
	if err != nil {
		return NodeIdentityRuntimeState{}, ErrMeshNodeIdentityState
	}
	defer file.Close()
	var state NodeIdentityRuntimeState
	decoder := json.NewDecoder(io.LimitReader(file, 16*1024+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return NodeIdentityRuntimeState{}, ErrMeshNodeIdentityState
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF || validateNodeIdentityState(state) != nil {
		return NodeIdentityRuntimeState{}, ErrMeshNodeIdentityState
	}
	return state, nil
}

func validateNodeIdentityState(state NodeIdentityRuntimeState) error {
	if !meshRefs(map[string]any{"deviceId": state.DeviceID, "credentialId": state.CredentialID, "authorityDomainId": state.AuthorityDomainID, "bootId": state.BootID}, "deviceId", "credentialId", "authorityDomainId", "bootId") || !meshEnvironment(state.Environment) || !meshCounterValid(state.RegionEpoch, false) || !meshCounterValid(state.RegistrationVersion, false) || !meshCounterValid(state.DeviceRevocationVersion, true) || !meshCounterValid(state.Sequence, true) || !meshCounterValid(state.ResourceVersion, false) {
		return ErrMeshNodeIdentityState
	}
	return nil
}
