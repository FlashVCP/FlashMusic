package identity

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const localStoreFileName = "node_identity.dat"

type storedPayload struct {
	Address    string `json:"address"`
	PrivateKey []byte `json:"private_key"`
	Mnemonic   string `json:"mnemonic,omitempty"`
}

// LocalStorePath returns the absolute path of the identity storage file for a given directory.
func LocalStorePath(dir string) string {
	return filepath.Join(dir, localStoreFileName)
}

// HasLocalStore checks if an identity file exists in the directory.
func HasLocalStore(dir string) bool {
	info, err := os.Stat(LocalStorePath(dir))
	return err == nil && !info.IsDir()
}

// SaveToLocalStore securely saves the identity to the state directory encrypted with Windows DPAPI.
func SaveToLocalStore(dir string, id *Identity) error {
	if id == nil || len(id.PrivateKey) != 32 {
		return errors.New("cannot save nil or invalid identity")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create state dir failed: %w", err)
	}

	payload := storedPayload{
		Address:    id.Address,
		PrivateKey: id.PrivateKey,
		Mnemonic:   id.Mnemonic,
	}
	rawJson, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	defer Zeroize(rawJson)

	protected, err := ProtectData(rawJson)
	if err != nil {
		return fmt.Errorf("DPAPI protect failed: %w", err)
	}

	targetPath := LocalStorePath(dir)
	tmpPath := targetPath + ".tmp"
	if err := os.WriteFile(tmpPath, protected, 0600); err != nil {
		return err
	}
	// Ensure clean atomic replacement on Windows
	_ = os.Remove(targetPath)
	return os.Rename(tmpPath, targetPath)
}

// LoadFromLocalStore loads and decrypts the identity from the state directory using Windows DPAPI.
func LoadFromLocalStore(dir string) (*Identity, error) {
	targetPath := LocalStorePath(dir)
	protected, err := os.ReadFile(targetPath)
	if err != nil {
		return nil, err
	}

	rawJson, err := UnprotectData(protected)
	if err != nil {
		return nil, fmt.Errorf("DPAPI unprotect failed: %w", err)
	}
	defer Zeroize(rawJson)

	var payload storedPayload
	if err := json.Unmarshal(rawJson, &payload); err != nil {
		return nil, fmt.Errorf("unmarshal identity failed: %w", err)
	}

	if len(payload.PrivateKey) != 32 {
		return nil, errors.New("corrupted stored private key")
	}

	id, err := ImportFromPrivateKey(payload.PrivateKey)
	if err != nil {
		return nil, err
	}
	id.Mnemonic = payload.Mnemonic
	return id, nil
}

// ClearLocalStore removes the local identity file from the state directory.
func ClearLocalStore(dir string) error {
	path := LocalStorePath(dir)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
