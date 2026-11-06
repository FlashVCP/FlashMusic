package edgemedia

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
	"unicode/utf8"
)

const (
	OriginTransportBindingProtocol = "vcp-origin-transport-binding-v1"
	OriginTransportBindingDomain   = "vcp.origin.transport-binding.v1"
	OriginTransportTimeLayout      = OriginSessionTimeLayout
)

var ErrOriginTransportBindingInvalid = errors.New("VCP_ORIGIN_TRANSPORT_BINDING_INVALID")

var originTransportBindingFields = []string{
	"protocol", "domain", "issuerId", "signingKeyId", "authorityDomainId", "environment", "regionEpoch",
	"cloudEpisodeId", "mediaId", "assetVersion", "renditionId", "profile", "codec", "sourceVersion", "policyVersion",
	"contentKeyId", "keyVersion", "mapDigest", "publicationDigest", "issuedAt", "expiresAt",
}

// OriginTransportBindingTrust is configured trust and identity, never request data.
// A successful verification authenticates the signed metadata only; it does not
// establish provenance for the signing key beyond the configured public key.
type OriginTransportBindingTrust struct {
	IssuerID          string
	SigningKeyID      string
	AuthorityDomainID string
	Environment       string
	RegionEpoch       string
	CloudEpisodeID    string
	MediaID           string
	AssetVersion      string
	RenditionID       string
	Profile           string
	Codec             string
	SourceVersion     string
	PolicyVersion     string
	ContentKeyID      string
	KeyVersion        int64
	PublicationDigest string
	PublicKey         ed25519.PublicKey
}

func originTransportZero(v any) bool {
	if s, ok := v.(string); ok {
		return s == "0"
	}
	return number(v) == 0
}

func originTransportInteger(v any, max uint64) bool {
	if s, ok := v.(string); ok {
		return originDecimal(s, max)
	}
	return segmentTransportInteger(v, 0, float64(max))
}

func originTransportRawStrict(raw []byte) bool {
	return utf8.Valid(raw) && sessionJSONUnicodeValid(raw)
}

func ValidateOriginTransportBinding(m map[string]any) string {
	if m == nil || !exact(m, originTransportBindingFields) {
		return ErrOriginTransportBindingInvalid.Error()
	}
	if text(m["protocol"]) != OriginTransportBindingProtocol || text(m["domain"]) != OriginTransportBindingDomain || !meshEnvironment(m["environment"]) {
		return ErrOriginTransportBindingInvalid.Error()
	}
	for _, field := range []string{"issuerId", "signingKeyId", "authorityDomainId", "cloudEpisodeId", "mediaId", "assetVersion", "sourceVersion", "policyVersion", "contentKeyId"} {
		if !originRef(text(m[field])) {
			return ErrOriginTransportBindingInvalid.Error()
		}
	}
	profile, codec := text(m["profile"]), text(m["codec"])
	if (profile != "full" && profile != "preview") || (codec != "h264" && codec != "hevc") || text(m["renditionId"]) != text(m["assetVersion"])+"/"+profile {
		return ErrOriginTransportBindingInvalid.Error()
	}
	if !originTransportInteger(m["regionEpoch"], 9007199254740991) || originTransportZero(m["regionEpoch"]) || !originTransportInteger(m["keyVersion"], 9007199254740991) || originTransportZero(m["keyVersion"]) {
		return ErrOriginTransportBindingInvalid.Error()
	}
	for _, field := range []string{"mapDigest", "publicationDigest"} {
		if !originHash(text(m[field])) {
			return ErrOriginTransportBindingInvalid.Error()
		}
	}
	if _, ok := m["keyVersion"].(float64); !ok {
		return ErrOriginTransportBindingInvalid.Error()
	}
	start, startOK := originDate(text(m["issuedAt"]))
	end, endOK := originDate(text(m["expiresAt"]))
	if !startOK || !endOK || !start.Before(end) || end.Sub(start) > 15*time.Minute {
		return ErrOriginTransportBindingInvalid.Error()
	}
	return ""
}

func originTransportMapMatchesBinding(m SegmentTransportMap, b map[string]any) bool {
	return m.AuthorityDomainID == text(b["authorityDomainId"]) && m.CloudEpisodeID == text(b["cloudEpisodeId"]) && m.MediaID == text(b["mediaId"]) &&
		m.AssetVersion == text(b["assetVersion"]) && m.RenditionID == text(b["renditionId"]) && m.Profile == text(b["profile"]) && m.Codec == text(b["codec"]) &&
		m.SourceVersion == text(b["sourceVersion"]) && m.PolicyVersion == text(b["policyVersion"]) && m.ContentKeyID == text(b["contentKeyId"]) && m.KeyVersion == int64(number(b["keyVersion"]))
}

func originTransportBindingValues(m map[string]any) []any {
	values := []any{OriginTransportBindingDomain}
	for _, field := range originTransportBindingFields {
		values = append(values, m[field])
	}
	return values
}

func CanonicalOriginTransportBinding(raw []byte, transportMapRaw []byte) (string, error) {
	if !originTransportRawStrict(raw) {
		return "", ErrOriginTransportBindingInvalid
	}
	m, err := uniqueJSONObject(raw, 16*1024)
	if err != nil || ValidateOriginTransportBinding(m) != "" {
		return "", ErrOriginTransportBindingInvalid
	}
	transportMap, err := DecodeSegmentTransportMap(transportMapRaw)
	if err != nil || !originTransportMapMatchesBinding(transportMap, m) {
		return "", ErrOriginTransportBindingInvalid
	}
	canonicalMap, err := CanonicalSegmentTransportMap(transportMapRaw)
	if err != nil {
		return "", ErrOriginTransportBindingInvalid
	}
	digest := sha256.Sum256([]byte(canonicalMap))
	if text(m["mapDigest"]) != hex.EncodeToString(digest[:]) {
		return "", ErrOriginTransportBindingInvalid
	}
	encoded, err := json.Marshal(originTransportBindingValues(m))
	if err != nil {
		return "", ErrOriginTransportBindingInvalid
	}
	return string(encoded), nil
}

func DecodeOriginTransportBinding(raw []byte) (map[string]any, error) {
	if !originTransportRawStrict(raw) {
		return nil, ErrOriginTransportBindingInvalid
	}
	m, err := uniqueJSONObject(raw, 16*1024)
	if err != nil || ValidateOriginTransportBinding(m) != "" {
		return nil, ErrOriginTransportBindingInvalid
	}
	return m, nil
}

func SignOriginTransportBinding(raw, transportMapRaw []byte, signingKey ed25519.PrivateKey) (string, error) {
	canonical, err := CanonicalOriginTransportBinding(raw, transportMapRaw)
	if err != nil || len(signingKey) != ed25519.PrivateKeySize || ValidateOriginSessionSigningKey(signingKey[ed25519.SeedSize:]) != nil {
		return "", ErrOriginTransportBindingInvalid
	}
	derived := ed25519.NewKeyFromSeed(signingKey[:ed25519.SeedSize])
	defer clear(derived)
	if string(derived) != string(signingKey) {
		return "", ErrOriginTransportBindingInvalid
	}
	return base64.RawURLEncoding.EncodeToString(ed25519.Sign(signingKey, []byte(canonical))), nil
}

func VerifyOriginTransportBinding(raw []byte, signature string, transportMapRaw []byte, trust OriginTransportBindingTrust, now time.Time) error {
	canonical, err := CanonicalOriginTransportBinding(raw, transportMapRaw)
	if err != nil {
		return ErrOriginTransportBindingInvalid
	}
	m, err := DecodeOriginTransportBinding(raw)
	if err != nil || len(trust.PublicKey) != ed25519.PublicKeySize || ValidateOriginSessionSigningKey(trust.PublicKey) != nil {
		return ErrOriginTransportBindingInvalid
	}
	expected := map[string]string{
		"issuerId": trust.IssuerID, "signingKeyId": trust.SigningKeyID, "authorityDomainId": trust.AuthorityDomainID, "environment": trust.Environment,
		"regionEpoch": trust.RegionEpoch, "cloudEpisodeId": trust.CloudEpisodeID, "mediaId": trust.MediaID, "assetVersion": trust.AssetVersion,
		"renditionId": trust.RenditionID, "profile": trust.Profile, "codec": trust.Codec, "sourceVersion": trust.SourceVersion, "policyVersion": trust.PolicyVersion,
		"contentKeyId": trust.ContentKeyID, "publicationDigest": trust.PublicationDigest,
	}
	for field, value := range expected {
		if value == "" || text(m[field]) != value {
			return ErrOriginTransportBindingInvalid
		}
	}
	if trust.RegionEpoch == "" || !originDecimal(trust.RegionEpoch, 9007199254740991) || trust.RegionEpoch == "0" || trust.PublicationDigest == "" || !originHash(trust.PublicationDigest) {
		return ErrOriginTransportBindingInvalid
	}
	if number(m["keyVersion"]) != float64(trust.KeyVersion) || trust.KeyVersion <= 0 {
		return ErrOriginTransportBindingInvalid
	}
	start, _ := originDate(text(m["issuedAt"]))
	end, _ := originDate(text(m["expiresAt"]))
	current := time.UnixMilli(now.UTC().UnixMilli())
	if current.Before(start) || !current.Before(end) {
		return ErrOriginTransportBindingInvalid
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(signature)
	if err != nil || len(decoded) != ed25519.SignatureSize || base64.RawURLEncoding.EncodeToString(decoded) != signature || !ed25519.Verify(trust.PublicKey, []byte(canonical), decoded) {
		return ErrOriginTransportBindingInvalid
	}
	return nil
}
