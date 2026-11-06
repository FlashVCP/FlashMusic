package edgemedia

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"filippo.io/edwards25519"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"vcp/pkg/edgemediacrypto"
)

type OriginSessionIntent struct {
	Route                  string `json:"route"`
	ActionID               string `json:"actionId"`
	SessionID              string `json:"sessionId"`
	OperatorID             string `json:"operatorId"`
	CloudEpisodeID         string `json:"cloudEpisodeId"`
	MediaID                string `json:"mediaId"`
	AssetVersion           string `json:"assetVersion"`
	RenditionID            string `json:"renditionId"`
	Profile                string `json:"profile"`
	Codec                  string `json:"codec"`
	DeviceID               string `json:"deviceId"`
	SourceVersion          string `json:"sourceVersion"`
	PolicyVersion          string `json:"policyVersion"`
	ContentKeyID           string `json:"contentKeyId"`
	KeyVersion             string `json:"keyVersion"`
	EntitlementRef         string `json:"entitlementRef"`
	EntitlementVersion     string `json:"entitlementVersion"`
	RevocationVersion      string `json:"revocationVersion"`
	EntitlementDigest      string `json:"entitlementDigest"`
	PublicationDigest      string `json:"publicationDigest"`
	TransportBindingDigest string `json:"transportBindingDigest"`
	StartsAt               string `json:"startsAt"`
	ExpiresAt              string `json:"expiresAt"`
}
type OriginSessionChallenge struct {
	Protocol                string              `json:"protocol"`
	AuthorityDomainID       string              `json:"authorityDomainId"`
	Environment             string              `json:"environment"`
	CenterID                string              `json:"centerId"`
	RegionEpoch             string              `json:"regionEpoch"`
	ChallengeID             string              `json:"challengeId"`
	RequestNonce            string              `json:"requestNonce"`
	Issuer                  string              `json:"issuer"`
	LoginSessionID          string              `json:"loginSessionId"`
	AccountID               string              `json:"accountId"`
	PrincipalExpiresAt      string              `json:"principalExpiresAt"`
	DeviceID                string              `json:"deviceId"`
	RegistrationVersion     string              `json:"registrationVersion"`
	DeviceRevocationVersion string              `json:"deviceRevocationVersion"`
	DeviceKeyHash           string              `json:"deviceKeyHash"`
	DeviceEncryptionKeyHash string              `json:"deviceEncryptionKeyHash"`
	Intent                  OriginSessionIntent `json:"intent"`
	IssuedAt                string              `json:"issuedAt"`
	ExpiresAt               string              `json:"expiresAt"`
}
type OriginChallengeResponse struct {
	Challenge  OriginSessionChallenge `json:"challenge"`
	Enc        string                 `json:"enc"`
	Ciphertext string                 `json:"ciphertext"`
}
type OriginSessionProof struct {
	ChallengeID string `json:"challengeId"`
	Secret      string `json:"secret"`
	Signature   string `json:"signature"`
}

const OriginSessionProtocol = "vcp-origin-session-proof-v1"
const OriginSessionTimeLayout = "2006-01-02T15:04:05.000Z"
const originChallengeDomain = "vcp.origin.session.challenge.v1"
const originPossessionDomain = "vcp.origin.session.possession.v1"
const originHPKEInfo = "vcp.origin.session.hpke.v1"

var ErrOriginSessionInvalid = errors.New("VCP_ORIGIN_SESSION_INVALID")
var originRefPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]{0,127}$`)
var originHexPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var originIntentKeys = []string{"route", "actionId", "sessionId", "operatorId", "cloudEpisodeId", "mediaId", "assetVersion", "renditionId", "profile", "codec", "deviceId", "sourceVersion", "policyVersion", "contentKeyId", "keyVersion", "entitlementRef", "entitlementVersion", "revocationVersion", "entitlementDigest", "publicationDigest", "transportBindingDigest", "startsAt", "expiresAt"}
var originChallengeKeys = []string{"protocol", "authorityDomainId", "environment", "centerId", "regionEpoch", "challengeId", "requestNonce", "issuer", "loginSessionId", "accountId", "principalExpiresAt", "deviceId", "registrationVersion", "deviceRevocationVersion", "deviceKeyHash", "deviceEncryptionKeyHash", "intent", "issuedAt", "expiresAt"}
var originResponseKeys = []string{"challenge", "enc", "ciphertext"}
var originProofKeys = []string{"challengeId", "secret", "signature"}

func originText(s string) bool {
	return len(s) > 0 && len(s) <= 2048 && utf8.ValidString(s) && strings.TrimSpace(s) == s && strings.IndexFunc(s, func(r rune) bool { return r < 0x21 || r > 0x7e }) < 0
}
func originRef(s string) bool  { return originRefPattern.MatchString(s) }
func originHash(s string) bool { return originHexPattern.MatchString(s) }
func originDecimal(s string, max uint64) bool {
	if s == "" || s[0] < '0' || s[0] > '9' || (len(s) > 1 && s[0] == '0') || len(s) > 20 {
		return false
	}
	n, e := strconv.ParseUint(s, 10, 64)
	return e == nil && n <= max
}
func originDate(s string) (time.Time, bool) {
	t, e := time.Parse(OriginSessionTimeLayout, s)
	return t, e == nil && t.Format(OriginSessionTimeLayout) == s
}

// Strict parsing rejects ambiguous raw JSON recursively before typed conversion.
func originDecode(raw []byte, keys []string, out any) bool {
	if !utf8.Valid(raw) || !json.Valid(raw) || !sessionJSONUnicodeValid(raw) {
		return false
	}
	m, e := uniqueJSONObject(raw, 16*1024)
	if e != nil || !originObjectShape(m, keys) {
		return false
	}
	return json.Unmarshal(raw, out) == nil
}
func originObjectShape(m map[string]any, keys []string) bool {
	if !exact(m, keys) {
		return false
	}
	for _, k := range keys {
		if k == "challenge" {
			nested, ok := m[k].(map[string]any)
			if !ok || !originObjectShape(nested, originChallengeKeys) {
				return false
			}
			continue
		}
		if k == "intent" {
			nested, ok := m[k].(map[string]any)
			if !ok || !originObjectShape(nested, originIntentKeys) {
				return false
			}
			continue
		}
		if _, ok := m[k].(string); !ok {
			return false
		}
	}
	return true
}
func ValidateOriginSessionIntent(i OriginSessionIntent) error {
	if i.Route != "origin" || i.RenditionID != i.AssetVersion+"/"+i.Profile {
		return ErrOriginSessionInvalid
	}
	for _, v := range []string{i.ActionID, i.SessionID, i.OperatorID, i.CloudEpisodeID, i.MediaID, i.AssetVersion, i.Profile, i.Codec, i.DeviceID, i.SourceVersion, i.PolicyVersion, i.ContentKeyID, i.EntitlementRef} {
		if !originRef(v) {
			return ErrOriginSessionInvalid
		}
	}
	if i.KeyVersion == "0" || !originDecimal(i.KeyVersion, 9007199254740991) || !originDecimal(i.EntitlementVersion, 9223372036854775807) || !originDecimal(i.RevocationVersion, 9223372036854775807) {
		return ErrOriginSessionInvalid
	}
	if !originHash(i.EntitlementDigest) || !originHash(i.PublicationDigest) || !originHash(i.TransportBindingDigest) {
		return ErrOriginSessionInvalid
	}
	st, a := originDate(i.StartsAt)
	en, b := originDate(i.ExpiresAt)
	if !a || !b || !st.Before(en) || en.Sub(st) > 15*time.Minute {
		return ErrOriginSessionInvalid
	}
	return nil
}
func originIntentValues(i OriginSessionIntent) []any {
	return []any{i.Route, i.ActionID, i.SessionID, i.OperatorID, i.CloudEpisodeID, i.MediaID, i.AssetVersion, i.RenditionID, i.Profile, i.Codec, i.DeviceID, i.SourceVersion, i.PolicyVersion, i.ContentKeyID, i.KeyVersion, i.EntitlementRef, i.EntitlementVersion, i.RevocationVersion, i.EntitlementDigest, i.PublicationDigest, i.TransportBindingDigest, i.StartsAt, i.ExpiresAt}
}
func originChallengeValues(c OriginSessionChallenge) []any {
	return []any{originChallengeDomain, c.Protocol, c.AuthorityDomainID, c.Environment, c.CenterID, c.RegionEpoch, c.ChallengeID, c.RequestNonce, c.Issuer, c.LoginSessionID, c.AccountID, c.PrincipalExpiresAt, c.DeviceID, c.RegistrationVersion, c.DeviceRevocationVersion, c.DeviceKeyHash, c.DeviceEncryptionKeyHash, originIntentValues(c.Intent), c.IssuedAt, c.ExpiresAt}
}
func originCanonical(v any) string { b, _ := json.Marshal(v); return string(b) }
func ValidateOriginSessionChallenge(c OriginSessionChallenge) error {
	if c.Protocol != OriginSessionProtocol || !originRef(c.AuthorityDomainID) || !meshEnvironment(c.Environment) || !originRef(c.CenterID) || c.RegionEpoch == "0" || !originDecimal(c.RegionEpoch, 9223372036854775807) || !originRef(c.ChallengeID) || !originB64(c.RequestNonce, 32) || !originText(c.Issuer) || !originRef(c.LoginSessionID) || !originRef(c.AccountID) || !originRef(c.DeviceID) || c.RegistrationVersion == "0" || !originDecimal(c.RegistrationVersion, 9223372036854775807) || !originDecimal(c.DeviceRevocationVersion, 9223372036854775807) || !originHash(c.DeviceKeyHash) || !originHash(c.DeviceEncryptionKeyHash) || c.DeviceID != c.Intent.DeviceID || ValidateOriginSessionIntent(c.Intent) != nil {
		return ErrOriginSessionInvalid
	}
	pe, e := time.Parse(time.RFC3339Nano, c.PrincipalExpiresAt)
	if e != nil {
		return ErrOriginSessionInvalid
	}
	is, a := originDate(c.IssuedAt)
	ex, b := originDate(c.ExpiresAt)
	ie, _ := originDate(c.Intent.ExpiresAt)
	if !a || !b || !is.Before(ex) || ex.Sub(is) > 120*time.Second || ex.After(ie) || ex.After(pe) || c.PrincipalExpiresAt != pe.UTC().Format(time.RFC3339Nano) || !is.Before(pe) {
		return ErrOriginSessionInvalid
	}
	return nil
}
func CanonicalOriginSessionChallenge(c OriginSessionChallenge) (string, error) {
	if ValidateOriginSessionChallenge(c) != nil {
		return "", ErrOriginSessionInvalid
	}
	return originCanonical(originChallengeValues(c)), nil
}
func DecodeOriginSessionIntent(raw []byte) (OriginSessionIntent, error) {
	var v OriginSessionIntent
	if !originDecode(raw, originIntentKeys, &v) || ValidateOriginSessionIntent(v) != nil {
		return OriginSessionIntent{}, ErrOriginSessionInvalid
	}
	return v, nil
}
func DecodeOriginSessionChallenge(raw []byte) (OriginSessionChallenge, error) {
	var v OriginSessionChallenge
	if !originDecode(raw, originChallengeKeys, &v) || ValidateOriginSessionChallenge(v) != nil {
		return OriginSessionChallenge{}, ErrOriginSessionInvalid
	}
	return v, nil
}
func DecodeOriginChallengeResponse(raw []byte) (OriginChallengeResponse, error) {
	var v OriginChallengeResponse
	if !originDecode(raw, originResponseKeys, &v) || ValidateOriginSessionChallenge(v.Challenge) != nil || !originB64(v.Enc, 32) || !originB64(v.Ciphertext, 48) {
		return OriginChallengeResponse{}, ErrOriginSessionInvalid
	}
	return v, nil
}
func DecodeOriginSessionProof(raw []byte) (OriginSessionProof, error) {
	var v OriginSessionProof
	if !originDecode(raw, originProofKeys, &v) || !originB64(v.Secret, 32) || !originB64(v.Signature, 64) || !originRef(v.ChallengeID) {
		return OriginSessionProof{}, ErrOriginSessionInvalid
	}
	return v, nil
}
func originB64(s string, n int) bool {
	b, e := base64.RawURLEncoding.Strict().DecodeString(s)
	return e == nil && len(b) == n && base64.RawURLEncoding.EncodeToString(b) == s
}
func originHashBytes(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func originCurrent(c OriginSessionChallenge, n time.Time) bool {
	st, a := originDate(c.IssuedAt)
	en, b := originDate(c.ExpiresAt)
	return a && b && !n.Before(st) && n.Before(en)
}

// CreateOriginSessionProof is an offline possession helper, not authorization.
// expected MUST be independently assembled from the initiated operation and
// authenticated original authority metadata, never copied from response.
// Returned secrets must go only to the original authority for future atomic use.
func CreateOriginSessionProof(r OriginChallengeResponse, expected OriginSessionChallenge, xpriv []byte, ed ed25519.PrivateKey, now func() time.Time) (OriginSessionProof, error) {
	bad := OriginSessionProof{}
	if now == nil || !originB64(r.Enc, 32) || !originB64(r.Ciphertext, 48) || ValidateOriginSessionChallenge(r.Challenge) != nil || ValidateOriginSessionChallenge(expected) != nil {
		return bad, ErrOriginSessionInvalid
	}
	a, e := CanonicalOriginSessionChallenge(r.Challenge)
	w, e2 := CanonicalOriginSessionChallenge(expected)
	if e != nil || e2 != nil || a != w || len(xpriv) != 32 || len(ed) != 64 || !originCurrent(expected, now()) {
		return bad, ErrOriginSessionInvalid
	}
	if ValidateOriginSessionSigningKey(ed[32:]) != nil {
		return bad, ErrOriginSessionInvalid
	}
	derived := ed25519.NewKeyFromSeed(ed[:32])
	defer clear(derived)
	if subtle.ConstantTimeCompare(derived, ed) != 1 {
		return bad, ErrOriginSessionInvalid
	}
	x, e := ecdh.X25519().NewPrivateKey(xpriv)
	if e != nil || originHashBytes(x.PublicKey().Bytes()) != expected.DeviceEncryptionKeyHash || originHashBytes(ed[32:]) != expected.DeviceKeyHash {
		return bad, ErrOriginSessionInvalid
	}
	enc, e := base64.RawURLEncoding.Strict().DecodeString(r.Enc)
	if e != nil {
		return bad, ErrOriginSessionInvalid
	}
	ct, e := base64.RawURLEncoding.Strict().DecodeString(r.Ciphertext)
	if e != nil {
		return bad, ErrOriginSessionInvalid
	}
	secret, e := edgemediacrypto.OpenMeshHPKE(xpriv, enc, []byte(originHPKEInfo), []byte(a), ct)
	defer clear(secret)
	if e != nil || len(secret) != 32 || !originCurrent(expected, now()) {
		return bad, ErrOriginSessionInvalid
	}
	ss := base64.RawURLEncoding.EncodeToString(secret)
	msg := originCanonical([]any{originPossessionDomain, a, ss})
	proof := OriginSessionProof{ChallengeID: expected.ChallengeID, Secret: ss, Signature: base64.RawURLEncoding.EncodeToString(ed25519.Sign(ed, []byte(msg)))}
	if !originCurrent(expected, now()) {
		return bad, ErrOriginSessionInvalid
	}
	return proof, nil
}

// VerifyOriginSessionProof verifies possession only. original, pub and secretHash
// must be trusted persisted values; this does not establish current login/device,
// entitlement, replay protection, session creation, key issuance or authorization.
func VerifyOriginSessionProof(c OriginSessionChallenge, p OriginSessionProof, pub []byte, secretHash string, n time.Time) error {
	a, e := CanonicalOriginSessionChallenge(c)
	if e != nil || p.ChallengeID != c.ChallengeID || ValidateOriginSessionSigningKey(pub) != nil || originHashBytes(pub) != c.DeviceKeyHash || !originHash(secretHash) || !originCurrent(c, n) || !originB64(p.Secret, 32) || !originB64(p.Signature, 64) {
		return ErrOriginSessionInvalid
	}
	secret, _ := base64.RawURLEncoding.Strict().DecodeString(p.Secret)
	defer clear(secret)
	want, _ := hex.DecodeString(secretHash)
	got := sha256.Sum256(secret)
	if subtle.ConstantTimeCompare(got[:], want) != 1 {
		return ErrOriginSessionInvalid
	}
	sig, _ := base64.RawURLEncoding.Strict().DecodeString(p.Signature)
	msg := originCanonical([]any{originPossessionDomain, a, p.Secret})
	if !ed25519.Verify(ed25519.PublicKey(pub), []byte(msg), sig) {
		return ErrOriginSessionInvalid
	}
	return nil
}

// ValidateOriginSessionSigningKey accepts canonical nonidentity prime-subgroup
// Edwards points only. [inv8]([8]P)==P excludes every torsion component; the
// reviewed library owns all point decoding, scalar inversion and multiplication.
func ValidateOriginSessionSigningKey(pub []byte) error {
	p, e := new(edwards25519.Point).SetBytes(pub)
	if e != nil || subtle.ConstantTimeCompare(pub, p.Bytes()) != 1 || p.Equal(edwards25519.NewIdentityPoint()) == 1 {
		return ErrOriginSessionInvalid
	}
	eightBytes := [32]byte{8}
	eight, _ := new(edwards25519.Scalar).SetCanonicalBytes(eightBytes[:])
	inverseEight := new(edwards25519.Scalar).Invert(eight)
	projected := new(edwards25519.Point).ScalarMult(inverseEight, new(edwards25519.Point).MultByCofactor(p))
	if projected.Equal(p) != 1 {
		return ErrOriginSessionInvalid
	}
	return nil
}
