package edgemedia

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var edgeHeartbeatPath = regexp.MustCompile(`^/api/edge/v1/mesh/nodes/([A-Za-z0-9][A-Za-z0-9:._-]{0,127})/heartbeat$`)

// EdgeAttestationEnvelope is the Cloud-owned proof binding a node key to a
// previously issued one-time challenge. Digests are lowercase SHA-256 hex.
type EdgeAttestationEnvelope struct {
	ChallengeID       string
	ApplicationID     string
	NodeID            string
	KeyID             string
	PublicKeyDigest   string
	AttestationDigest string
	NonceDigest       string
}

// EdgeHeartbeatEnvelope contains only the fields that are authenticated by the
// node signature. Capacity details are carried in the body digest, not trusted
// from a caller-created canonical string.
type EdgeHeartbeatEnvelope struct {
	NodeID            string
	SessionID         string
	BootID            string
	Sequence          string
	AuthorityCenterID string
	AuthorityEpoch    string
}

func edgeCanonicalField(v string) bool {
	return ref.MatchString(v) && !strings.ContainsAny(v, "\r\n")
}

func CanonicalEdgeAttestation(input EdgeAttestationEnvelope) (string, error) {
	if !edgeCanonicalField(input.ChallengeID) || !edgeCanonicalField(input.ApplicationID) || !edgeCanonicalField(input.NodeID) || !edgeCanonicalField(input.KeyID) || !hex64.MatchString(input.PublicKeyDigest) || !hex64.MatchString(input.AttestationDigest) || !hex64.MatchString(input.NonceDigest) {
		return "", errors.New("EDGE_ATTESTATION_INVALID")
	}
	return strings.Join([]string{
		"flashvcp.edge.attest.v1", input.ChallengeID, input.ApplicationID, input.NodeID,
		input.KeyID, input.PublicKeyDigest, input.AttestationDigest, input.NonceDigest,
	}, "\n"), nil
}

func CanonicalEdgeHeartbeat(method, path string, input EdgeHeartbeatEnvelope, timestamp string, body []byte) (string, error) {
	if strings.ToUpper(method) != "POST" || len(body) > 256*1024 || !edgeCanonicalField(input.NodeID) || !edgeCanonicalField(input.SessionID) || !edgeCanonicalField(input.BootID) || !meshCounterValid(input.Sequence, false) || !edgeCanonicalField(input.AuthorityCenterID) || !meshCounterValid(input.AuthorityEpoch, false) || timestamp == "" || strings.ContainsAny(timestamp, "\r\n") {
		return "", errors.New("EDGE_HEARTBEAT_INVALID")
	}
	parsed, err := time.Parse(time.RFC3339, timestamp)
	if err != nil || parsed.Format(time.RFC3339) != timestamp {
		return "", errors.New("EDGE_HEARTBEAT_TIMESTAMP")
	}
	match := edgeHeartbeatPath.FindStringSubmatch(path)
	if len(match) != 2 || match[1] != input.NodeID {
		return "", errors.New("EDGE_HEARTBEAT_PATH")
	}
	sum := sha256.Sum256(body)
	return strings.Join([]string{
		"mesh-node-heartbeat-v1", "POST", path, input.NodeID, input.SessionID, input.BootID,
		input.Sequence, input.AuthorityCenterID, input.AuthorityEpoch, timestamp, hex.EncodeToString(sum[:]),
	}, "\n"), nil
}

func SignEdgeEnvelope(canonical string, privateKey ed25519.PrivateKey) (string, error) {
	if canonical == "" || len(privateKey) != ed25519.PrivateKeySize {
		return "", errors.New("EDGE_SIGNATURE_INVALID")
	}
	return base64.RawURLEncoding.EncodeToString(ed25519.Sign(privateKey, []byte(canonical))), nil
}

func VerifyEdgeEnvelope(canonical, signature string, publicKey ed25519.PublicKey) error {
	if canonical == "" || len(publicKey) != ed25519.PublicKeySize || signature == "" || strings.Contains(signature, "=") {
		return errors.New("EDGE_SIGNATURE_INVALID")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil || base64.RawURLEncoding.EncodeToString(decoded) != signature || len(decoded) != ed25519.SignatureSize || !ed25519.Verify(publicKey, []byte(canonical), decoded) {
		return fmt.Errorf("EDGE_SIGNATURE_INVALID")
	}
	return nil
}
