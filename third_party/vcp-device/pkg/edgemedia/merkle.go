// Package edgemedia is a Go binding of FlashMate shared/edge-media-contracts.
// Protocol authority and test vectors remain upstream; this is not a new contract.
package edgemedia

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
)

var hex64 = regexp.MustCompile(`^[0-9a-f]{64}$`)

type ProofStep struct {
	Hash     string `json:"hash"`
	Position string `json:"position"`
}
type MerkleProof struct {
	Protocol string      `json:"protocol"`
	Index    int         `json:"index"`
	Total    int         `json:"total"`
	Path     []ProofStep `json:"path"`
}

func domainHash(prefix byte, values ...string) (string, error) {
	b := []byte{prefix}
	for _, v := range values {
		if !hex64.MatchString(v) {
			return "", errors.New("INVALID_MERKLE_HASH")
		}
		raw, _ := hex.DecodeString(v)
		b = append(b, raw...)
	}
	digest := sha256.Sum256(b)
	return hex.EncodeToString(digest[:]), nil
}
func leaves(inputs []string) ([]string, error) {
	if len(inputs) == 0 {
		return nil, errors.New("EMPTY_MERKLE_SET")
	}
	out := make([]string, len(inputs))
	for i, v := range inputs {
		h, e := domainHash(0, v)
		if e != nil {
			return nil, errors.New("INVALID_MERKLE_LEAF")
		}
		out[i] = h
	}
	return out, nil
}
func MeshMerkleRoot(inputs []string) (string, error) {
	level, e := leaves(inputs)
	if e != nil {
		return "", e
	}
	for len(level) > 1 {
		next := []string{}
		for i := 0; i < len(level); i += 2 {
			if i+1 == len(level) {
				next = append(next, level[i])
			} else {
				h, _ := domainHash(1, level[i], level[i+1])
				next = append(next, h)
			}
		}
		level = next
	}
	return level[0], nil
}
func MeshMerkleProof(inputs []string, index int) (MerkleProof, error) {
	p := MerkleProof{Protocol: "mesh-merkle-proof-v1", Index: index, Total: len(inputs), Path: []ProofStep{}}
	if len(inputs) == 0 {
		return p, errors.New("EMPTY_MERKLE_SET")
	}
	if index < 0 || index >= len(inputs) {
		return p, errors.New("MERKLE_INDEX_RANGE")
	}
	level, e := leaves(inputs)
	if e != nil {
		return p, e
	}
	cursor := index
	for len(level) > 1 {
		next := []string{}
		for i := 0; i < len(level); i += 2 {
			if i+1 == len(level) {
				next = append(next, level[i])
				continue
			}
			h, _ := domainHash(1, level[i], level[i+1])
			next = append(next, h)
			if cursor == i {
				p.Path = append(p.Path, ProofStep{level[i+1], "right"})
			} else if cursor == i+1 {
				p.Path = append(p.Path, ProofStep{level[i], "left"})
			}
		}
		level = next
		cursor /= 2
	}
	return p, nil
}
func MeshMerkleVerify(p MerkleProof, digest, root string) bool {
	if p.Protocol != "mesh-merkle-proof-v1" || p.Index < 0 || p.Total <= 0 || p.Index >= p.Total || len(p.Path) > 24 || !hex64.MatchString(digest) || !hex64.MatchString(root) {
		return false
	}
	current, _ := domainHash(0, digest)
	for _, step := range p.Path {
		if !hex64.MatchString(step.Hash) {
			return false
		}
		switch step.Position {
		case "left":
			current, _ = domainHash(1, step.Hash, current)
		case "right":
			current, _ = domainHash(1, current, step.Hash)
		default:
			return false
		}
	}
	return current == root
}
