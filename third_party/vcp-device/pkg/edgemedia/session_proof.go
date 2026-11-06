package edgemedia

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"vcp/pkg/edgemediacrypto"
)

// Wire ownership: flashmate-cloud/src/edge-network/mesh/media-session-proof.ts.
// This is a pure internal contract binding, NOT an issuer or registered provider.
const MeshSessionProofInfo = "flashmate.mesh.session.hpke.v1"

var ErrMeshSessionProofInvalid = errors.New("MESH_SESSION_PROOF_INVALID")

// SessionIntent preserves the original TS field names/order and string amounts.
// It does not represent a granted entitlement, budget or live session.
type SessionIntent struct {
	ActionID             string                `json:"actionId"`
	OperatorID           string                `json:"operatorId"`
	MediaID              string                `json:"mediaId"`
	AssetVersion         string                `json:"assetVersion"`
	Profile              string                `json:"profile"`
	Consumer             SessionIntentConsumer `json:"consumer"`
	SessionID            string                `json:"sessionId"`
	DeviceID             string                `json:"deviceId"`
	EntitlementRef       string                `json:"entitlementRef"`
	EntitlementDigest    string                `json:"entitlementDigest"`
	EntitlementExpiresAt string                `json:"entitlementExpiresAt"`
	MerkleRoot           string                `json:"merkleRoot"`
	RetentionClass       string                `json:"retentionClass"`
	MaxBytes             string                `json:"maxBytes"`
	BandwidthBps         string                `json:"bandwidthBps"`
	StartsAt             string                `json:"startsAt"`
	ExpiresAt            string                `json:"expiresAt"`
	ParentGrantRef       string                `json:"parentGrantRef"`
	BudgetMaxBytes       string                `json:"budgetMaxBytes"`
	BudgetBandwidthBps   string                `json:"budgetBandwidthBps"`
	BudgetExpiresAt      string                `json:"budgetExpiresAt"`
}
type SessionIntentConsumer struct {
	AuthorityID string `json:"authorityId"`
	ConsumerID  string `json:"consumerId"`
	Generation  string `json:"generation"`
}
type SessionProofChallenge struct {
	Protocol                string        `json:"protocol"`
	ChallengeID             string        `json:"challengeId"`
	AuthorityDomainID       string        `json:"authorityDomainId"`
	Environment             string        `json:"environment"`
	CenterID                string        `json:"centerId"`
	RegionEpoch             string        `json:"regionEpoch"`
	AccountID               string        `json:"accountId"`
	LoginSID                string        `json:"loginSid"`
	DeviceID                string        `json:"deviceId"`
	RegistrationVersion     string        `json:"registrationVersion"`
	DeviceRevocationVersion string        `json:"deviceRevocationVersion"`
	DeviceKeyHash           string        `json:"deviceKeyHash"`
	DeviceEncryptionKeyHash string        `json:"deviceEncryptionKeyHash"`
	Intent                  SessionIntent `json:"intent"`
	IssuedAt                string        `json:"issuedAt"`
	ExpiresAt               string        `json:"expiresAt"`
}
type SessionPossessionProof struct {
	ChallengeID string `json:"challengeId"`
	Secret      string `json:"secret"`
	Signature   string `json:"signature"`
}
type SessionProofChallengeResponse struct {
	Challenge  SessionProofChallenge `json:"challenge"`
	Enc        string                `json:"enc"`
	Ciphertext string                `json:"ciphertext"`
}

var sessionIntentFields = strings.Fields("actionId operatorId mediaId assetVersion profile consumer sessionId deviceId entitlementRef entitlementDigest entitlementExpiresAt merkleRoot retentionClass maxBytes bandwidthBps startsAt expiresAt parentGrantRef budgetMaxBytes budgetBandwidthBps budgetExpiresAt")
var sessionConsumerFields = strings.Fields("authorityId consumerId generation")
var sessionChallengeFields = strings.Fields("protocol challengeId authorityDomainId environment centerId regionEpoch accountId loginSid deviceId registrationVersion deviceRevocationVersion deviceKeyHash deviceEncryptionKeyHash intent issuedAt expiresAt")

func sessionTextLength(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xffff {
			n++
		}
	}
	return n
}
func sessionTrimSpace(r rune) bool {
	return r == '\t' || r == '\n' || r == '\v' || r == '\f' || r == '\r' || r == ' ' || r == '\u00a0' || r == '\u1680' || (r >= '\u2000' && r <= '\u200a') || r == '\u2028' || r == '\u2029' || r == '\u202f' || r == '\u205f' || r == '\u3000' || r == '\ufeff'
}
func sessionText(s string) bool {
	return utf8.ValidString(s) && sessionTextLength(s) <= 500 && strings.TrimFunc(s, sessionTrimSpace) != ""
}
func sessionAmount(s string) (uint64, bool) {
	if len(s) == 0 || len(s) > 16 || s[0] < '1' || s[0] > '9' {
		return 0, false
	}
	for _, b := range s {
		if b < '0' || b > '9' {
			return 0, false
		}
	}
	n, e := strconv.ParseUint(s, 10, 64)
	return n, e == nil && n <= 9007199254740991
}
func sessionDate(s string) (time.Time, bool) {
	const layout = "2006-01-02T15:04:05.000Z"
	t, e := time.Parse(layout, s)
	return t, e == nil && len(s) == 24 && t.Format(layout) == s
}
func sessionIntentValues(i SessionIntent) []any {
	return []any{i.ActionID, i.OperatorID, i.MediaID, i.AssetVersion, i.Profile, []any{i.Consumer.AuthorityID, i.Consumer.ConsumerID, i.Consumer.Generation}, i.SessionID, i.DeviceID, i.EntitlementRef, i.EntitlementDigest, i.EntitlementExpiresAt, i.MerkleRoot, i.RetentionClass, i.MaxBytes, i.BandwidthBps, i.StartsAt, i.ExpiresAt, i.ParentGrantRef, i.BudgetMaxBytes, i.BudgetBandwidthBps, i.BudgetExpiresAt}
}

// ValidateMeshSessionIntent matches intentCopy in the original TS. In particular,
// operator/media/consumer identifiers are text, not the stricter session refs.
func ValidateMeshSessionIntent(i SessionIntent) error {
	for _, v := range sessionIntentValues(i) {
		if s, ok := v.(string); ok && !sessionText(s) {
			return ErrMeshSessionProofInvalid
		}
	}
	for _, s := range []string{i.Consumer.AuthorityID, i.Consumer.ConsumerID, i.Consumer.Generation} {
		if !sessionText(s) {
			return ErrMeshSessionProofInvalid
		}
	}
	if sessionTextLength(i.ActionID) < 16 || !meshRefs(map[string]any{"sessionId": i.SessionID, "deviceId": i.DeviceID, "parentGrantRef": i.ParentGrantRef}, "sessionId", "deviceId", "parentGrantRef") || (i.Profile != "full" && i.Profile != "preview") || (i.RetentionClass != "short" && i.RetentionClass != "long") || !hex64.MatchString(i.EntitlementDigest) || !hex64.MatchString(i.MerkleRoot) {
		return ErrMeshSessionProofInvalid
	}
	max, a := sessionAmount(i.MaxBytes)
	bw, b := sessionAmount(i.BandwidthBps)
	budget, c := sessionAmount(i.BudgetMaxBytes)
	budgetBW, d := sessionAmount(i.BudgetBandwidthBps)
	start, e := sessionDate(i.StartsAt)
	end, f := sessionDate(i.ExpiresAt)
	entitlement, g := sessionDate(i.EntitlementExpiresAt)
	budgetEnd, h := sessionDate(i.BudgetExpiresAt)
	if !a || !b || !c || !d || !e || !f || !g || !h || !start.Before(end) || end.After(entitlement) || budgetEnd.After(end) || !budgetEnd.After(start) || budget > max || budgetBW > bw {
		return ErrMeshSessionProofInvalid
	}
	return nil
}

func validateSessionChallenge(c SessionProofChallenge) error {
	if c.Protocol != "mesh-session-proof-v1" || !meshEnvironment(c.Environment) || !meshCounterValid(c.RegionEpoch, false) || !meshCounterValid(c.RegistrationVersion, false) || !meshCounterValid(c.DeviceRevocationVersion, true) || !hex64.MatchString(c.DeviceKeyHash) || !hex64.MatchString(c.DeviceEncryptionKeyHash) || c.DeviceID != c.Intent.DeviceID || ValidateMeshSessionIntent(c.Intent) != nil {
		return ErrMeshSessionProofInvalid
	}
	for _, ref := range []string{c.ChallengeID, c.AuthorityDomainID, c.CenterID, c.AccountID, c.LoginSID, c.DeviceID} {
		if !meshRefs(map[string]any{"ref": ref}, "ref") {
			return ErrMeshSessionProofInvalid
		}
	}
	start, a := sessionDate(c.IssuedAt)
	end, b := sessionDate(c.ExpiresAt)
	sessionEnd, _ := sessionDate(c.Intent.ExpiresAt)
	if !a || !b || !start.Before(end) || end.Sub(start) > 120*time.Second || end.After(sessionEnd) {
		return ErrMeshSessionProofInvalid
	}
	return nil
}

// sessionJSONUnicodeValid rejects lone UTF-16 surrogate escapes before encoding/json
// replaces them with U+FFFD. It mirrors the TS invalidUnicode guard.
func sessionJSONUnicodeValid(raw []byte) bool {
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++ // Skip an escaped backslash/quote, not just Unicode escapes.
		if i >= len(raw) || raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw) {
			return false
		}
		v, e := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if e != nil {
			return false
		}
		i += 4
		if v >= 0xdc00 && v <= 0xdfff {
			return false
		}
		if v >= 0xd800 && v <= 0xdbff {
			if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return false
			}
			low, e := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if e != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return true
}

// DecodeMeshSessionChallenge rejects ambiguous JSON, unknown/missing fields and
// malformed Unicode before converting to the typed value. Struct JSON decoding
// alone would silently accept unknown/case-insensitive names and null strings.
func DecodeMeshSessionChallenge(raw []byte) (SessionProofChallenge, error) {
	bad := SessionProofChallenge{}
	if !utf8.Valid(raw) || !json.Valid(raw) || !sessionJSONUnicodeValid(raw) {
		return bad, ErrMeshSessionProofInvalid
	}
	m, e := uniqueJSONObject(raw, 64*1024)
	if e != nil || !exact(m, sessionChallengeFields) {
		return bad, ErrMeshSessionProofInvalid
	}
	i, _ := m["intent"].(map[string]any)
	consumer, _ := i["consumer"].(map[string]any)
	if !exact(i, sessionIntentFields) || !exact(consumer, sessionConsumerFields) {
		return bad, ErrMeshSessionProofInvalid
	}
	for _, pair := range []struct {
		m      map[string]any
		fields []string
		nested string
	}{{m, sessionChallengeFields, "intent"}, {i, sessionIntentFields, "consumer"}, {consumer, sessionConsumerFields, ""}} {
		for _, f := range pair.fields {
			if f != pair.nested {
				if _, ok := pair.m[f].(string); !ok {
					return bad, ErrMeshSessionProofInvalid
				}
			}
		}
	}
	var c SessionProofChallenge
	if json.Unmarshal(raw, &c) != nil || validateSessionChallenge(c) != nil {
		return bad, ErrMeshSessionProofInvalid
	}
	return c, nil
}

// sessionJSONStringify handles only the strings/arrays in this frozen contract.
// Unlike encoding/json it leaves U+2028/U+2029 literal, as JSON.stringify does.
// A string containing a literal backslash-u sequence remains distinct.
func sessionJSONStringify(value any) string {
	switch v := value.(type) {
	case string:
		var b strings.Builder
		b.WriteByte('"')
		for _, r := range v {
			switch r {
			case '"', '\\':
				b.WriteByte('\\')
				b.WriteRune(r)
			case '\b':
				b.WriteString(`\b`)
			case '\f':
				b.WriteString(`\f`)
			case '\n':
				b.WriteString(`\n`)
			case '\r':
				b.WriteString(`\r`)
			case '\t':
				b.WriteString(`\t`)
			default:
				if r < 0x20 {
					const h = "0123456789abcdef"
					b.WriteString(`\u00`)
					b.WriteByte(h[r>>4])
					b.WriteByte(h[r&15])
				} else {
					b.WriteRune(r)
				}
			}
		}
		b.WriteByte('"')
		return b.String()
	case []any:
		var b strings.Builder
		b.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(sessionJSONStringify(item))
		}
		b.WriteByte(']')
		return b.String()
	default:
		panic("session canonical value must be string or array")
	}
}
func CanonicalMeshSessionChallenge(c SessionProofChallenge) (string, error) {
	if validateSessionChallenge(c) != nil {
		return "", ErrMeshSessionProofInvalid
	}
	return sessionJSONStringify([]any{"flashmate.mesh.session.challenge.v1", c.Protocol, c.ChallengeID, c.AuthorityDomainID, c.Environment, c.CenterID, c.RegionEpoch, c.AccountID, c.LoginSID, c.DeviceID, c.RegistrationVersion, c.DeviceRevocationVersion, c.DeviceKeyHash, c.DeviceEncryptionKeyHash, sessionIntentValues(c.Intent), c.IssuedAt, c.ExpiresAt}), nil
}
func CanonicalMeshSessionProof(c SessionProofChallenge, secret string) (string, error) {
	canonical, e := CanonicalMeshSessionChallenge(c)
	raw, ok := meshRawBase64URL(secret, 32)
	defer clear(raw)
	if e != nil || !ok {
		return "", ErrMeshSessionProofInvalid
	}
	// The second item is the canonical challenge STRING, not its array value.
	return sessionJSONStringify([]any{"flashmate.mesh.session.possession.v1", canonical, secret}), nil
}
func sessionChallengeCurrent(c SessionProofChallenge, now func() time.Time) bool {
	if now == nil {
		return false
	}
	n := now()
	start, a := sessionDate(c.IssuedAt)
	end, b := sessionDate(c.ExpiresAt)
	return a && b && !n.Before(start) && n.Before(end)
}
func sessionKeyHash(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }

// VerifyMeshSessionProof proves cryptographic possession only. c, signingPublicKey
// and expectedSecretSHA256 MUST be from trusted persisted original state, never
// supplied by the prover. No current-device/login/authority checks, entitlement,
// replay protection, session birth, atomic consumption or COMMIT fencing occur.
func VerifyMeshSessionProof(c SessionProofChallenge, p SessionPossessionProof, signingPublicKey ed25519.PublicKey, expectedSecretSHA256 string, now func() time.Time) bool {
	canonical, e := CanonicalMeshSessionProof(c, p.Secret)
	if e != nil || p.ChallengeID != c.ChallengeID || len(signingPublicKey) != ed25519.PublicKeySize || sessionKeyHash(signingPublicKey) != c.DeviceKeyHash || !hex64.MatchString(expectedSecretSHA256) {
		return false
	}
	secret, ok := meshRawBase64URL(p.Secret, 32)
	defer clear(secret)
	sig, valid := meshRawBase64URL(p.Signature, 64)
	expected, _ := hex.DecodeString(expectedSecretSHA256)
	actual := sha256.Sum256(secret)
	return ok && valid && subtle.ConstantTimeCompare(actual[:], expected) == 1 && sessionChallengeCurrent(c, now) && ed25519.Verify(signingPublicKey, []byte(canonical), sig) && sessionChallengeCurrent(c, now)
}

// SealMeshSessionChallenge encrypts exactly a 32-byte proof secret using fresh
// HPKE randomness. The future trusted issuer owns secret generation, hashing,
// persistence and same-transaction use; this helper performs none of those.
func SealMeshSessionChallenge(c SessionProofChallenge, recipientPublicKey, secret []byte, now func() time.Time) (SessionProofChallengeResponse, error) {
	bad := SessionProofChallengeResponse{}
	aad, e := CanonicalMeshSessionChallenge(c)
	if e != nil || len(secret) != 32 || len(recipientPublicKey) != 32 || sessionKeyHash(recipientPublicKey) != c.DeviceEncryptionKeyHash || !sessionChallengeCurrent(c, now) {
		return bad, ErrMeshSessionProofInvalid
	}
	enc, ct, e := edgemediacrypto.SealMeshHPKE(recipientPublicKey, []byte(MeshSessionProofInfo), []byte(aad), secret)
	if e != nil || !sessionChallengeCurrent(c, now) {
		return bad, ErrMeshSessionProofInvalid
	}
	return SessionProofChallengeResponse{Challenge: c, Enc: base64.RawURLEncoding.EncodeToString(enc), Ciphertext: base64.RawURLEncoding.EncodeToString(ct)}, nil
}

// CreateMeshSessionProof is an offline client adapter. expected MUST come from
// the locally initiated operation and authenticated original service, not from
// response itself. Returned proof secret is NOT a CK/session or authorization;
// send it only to the original service for atomic persisted challenge consumption.
func CreateMeshSessionProof(response SessionProofChallengeResponse, expected SessionProofChallenge, encryptionPrivateKey []byte, signingPrivateKey ed25519.PrivateKey, now func() time.Time) (SessionPossessionProof, error) {
	bad := SessionPossessionProof{}
	c := response.Challenge
	aad, e := CanonicalMeshSessionChallenge(c)
	want, e2 := CanonicalMeshSessionChallenge(expected)
	enc, a := meshRawBase64URL(response.Enc, 32)
	ct, b := meshRawBase64URL(response.Ciphertext, 48)
	if e != nil || e2 != nil || aad != want || !a || !b || len(encryptionPrivateKey) != 32 || len(signingPrivateKey) != ed25519.PrivateKeySize {
		return bad, ErrMeshSessionProofInvalid
	}
	x := bytes.Clone(encryptionPrivateKey)
	defer clear(x)
	ed := bytes.Clone(signingPrivateKey)
	defer clear(ed)
	derived := ed25519.NewKeyFromSeed(ed[:32])
	defer clear(derived)
	xKey, e := ecdh.X25519().NewPrivateKey(x)
	if e != nil || !bytes.Equal(derived, ed) || sessionKeyHash(xKey.PublicKey().Bytes()) != c.DeviceEncryptionKeyHash || sessionKeyHash(ed[32:]) != c.DeviceKeyHash || !sessionChallengeCurrent(c, now) {
		return bad, ErrMeshSessionProofInvalid
	}
	secret, e := edgemediacrypto.OpenMeshHPKE(x, enc, []byte(MeshSessionProofInfo), []byte(aad), ct)
	defer clear(secret)
	if e != nil || len(secret) != 32 {
		return bad, ErrMeshSessionProofInvalid
	}
	p := SessionPossessionProof{ChallengeID: c.ChallengeID, Secret: base64.RawURLEncoding.EncodeToString(secret)}
	canonical, e := CanonicalMeshSessionProof(c, p.Secret)
	if e != nil {
		return bad, ErrMeshSessionProofInvalid
	}
	p.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(ed25519.PrivateKey(ed), []byte(canonical)))
	if !sessionChallengeCurrent(c, now) {
		return bad, ErrMeshSessionProofInvalid
	}
	return p, nil
}
