package edgemedia

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const OriginSourcePublicationProtocol = "vcp-origin-source-publication-v1"
const OriginSourcePublicationDomain = "vcp.origin.source-publication.v1"

var ErrOriginSourcePublicationInvalid = errors.New("VCP_ORIGIN_SOURCE_PUBLICATION_INVALID")
var originSourcePublicationFields = []string{"protocol", "domain", "issuerId", "signingKeyId", "authorityDomainId", "environment", "regionEpoch", "cloudEpisodeId", "mediaId", "assetVersion", "renditionId", "profile", "codec", "sourceVersion", "policyVersion", "contentKeyId", "keyVersion", "sourceSha256", "rangesSha256", "ciphertextSha256", "canonicalMapDigest", "mediaPlaylistSha256", "issuedAt", "expiresAt"}

// OriginSourcePublicationTrust is deployment-owned expected identity, not viewer
// authorization. The embedded transport trust's PublicationDigest is unused here.
type OriginSourcePublicationTrust struct {
	OriginTransportBindingTrust
	SourceSHA256, RangesSHA256, CiphertextSHA256 string
}

func DecodeOriginSourcePublication(raw []byte) (map[string]any, error) {
	if !originTransportRawStrict(raw) {
		return nil, ErrOriginSourcePublicationInvalid
	}
	m, err := uniqueJSONObject(raw, 16*1024)
	if err != nil || !exact(m, originSourcePublicationFields) || text(m["protocol"]) != OriginSourcePublicationProtocol || text(m["domain"]) != OriginSourcePublicationDomain {
		return nil, ErrOriginSourcePublicationInvalid
	}
	// Reuse reviewed identity/window validation, not the Mesh publication contract.
	b := make(map[string]any, len(m))
	for k, v := range m {
		b[k] = v
	}
	for _, k := range []string{"sourceSha256", "rangesSha256", "ciphertextSha256", "canonicalMapDigest", "mediaPlaylistSha256"} {
		if !originHash(text(m[k])) {
			return nil, ErrOriginSourcePublicationInvalid
		}
		delete(b, k)
	}
	b["protocol"] = OriginTransportBindingProtocol
	b["domain"] = OriginTransportBindingDomain
	b["mapDigest"] = m["canonicalMapDigest"]
	b["publicationDigest"] = m["mediaPlaylistSha256"]
	if ValidateOriginTransportBinding(b) != "" {
		return nil, ErrOriginSourcePublicationInvalid
	}
	return m, nil
}
func sourceDigest(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
func CanonicalOriginSourcePublication(raw, mapRaw, playlist []byte) (string, error) {
	m, err := DecodeOriginSourcePublication(raw)
	if err != nil {
		return "", ErrOriginSourcePublicationInvalid
	}
	mapping, err := DecodeSegmentTransportMap(mapRaw)
	if err != nil || !originTransportMapMatchesBinding(mapping, m) {
		return "", ErrOriginSourcePublicationInvalid
	}
	canonical, err := CanonicalSegmentTransportMap(mapRaw)
	if err != nil || sourceDigest([]byte(canonical)) != text(m["canonicalMapDigest"]) || sourceDigest(playlist) != text(m["mediaPlaylistSha256"]) {
		return "", ErrOriginSourcePublicationInvalid
	}
	expected, err := BuildOriginSourcePlaylist(mapRaw)
	if err != nil || !bytes.Equal(expected, playlist) {
		return "", ErrOriginSourcePublicationInvalid
	}
	values := []any{OriginSourcePublicationDomain}
	for _, k := range originSourcePublicationFields {
		values = append(values, m[k])
	}
	b, err := json.Marshal(values)
	if err != nil {
		return "", ErrOriginSourcePublicationInvalid
	}
	return string(b), nil
}
func SignOriginSourcePublication(raw, mapRaw, playlist []byte, key ed25519.PrivateKey) (string, error) {
	c, err := CanonicalOriginSourcePublication(raw, mapRaw, playlist)
	if err != nil || len(key) != ed25519.PrivateKeySize || ValidateOriginSessionSigningKey(key[32:]) != nil {
		return "", ErrOriginSourcePublicationInvalid
	}
	derived := ed25519.NewKeyFromSeed(key[:32])
	defer clear(derived)
	if !bytes.Equal(derived, key) {
		return "", ErrOriginSourcePublicationInvalid
	}
	return base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, []byte(c))), nil
}
func VerifyOriginSourcePublication(raw []byte, sig string, mapRaw, playlist []byte, trust OriginSourcePublicationTrust, now time.Time) error {
	canonical, err := CanonicalOriginSourcePublication(raw, mapRaw, playlist)
	if err != nil {
		return ErrOriginSourcePublicationInvalid
	}
	m, err := DecodeOriginSourcePublication(raw)
	if err != nil || ValidateOriginSessionSigningKey(trust.PublicKey) != nil {
		return ErrOriginSourcePublicationInvalid
	}
	expected := map[string]string{"issuerId": trust.IssuerID, "signingKeyId": trust.SigningKeyID, "authorityDomainId": trust.AuthorityDomainID, "environment": trust.Environment, "regionEpoch": trust.RegionEpoch, "cloudEpisodeId": trust.CloudEpisodeID, "mediaId": trust.MediaID, "assetVersion": trust.AssetVersion, "renditionId": trust.RenditionID, "profile": trust.Profile, "codec": trust.Codec, "sourceVersion": trust.SourceVersion, "policyVersion": trust.PolicyVersion, "contentKeyId": trust.ContentKeyID, "sourceSha256": trust.SourceSHA256, "rangesSha256": trust.RangesSHA256, "ciphertextSha256": trust.CiphertextSHA256}
	for k, v := range expected {
		if v == "" || text(m[k]) != v {
			return ErrOriginSourcePublicationInvalid
		}
	}
	if trust.KeyVersion <= 0 || number(m["keyVersion"]) != float64(trust.KeyVersion) {
		return ErrOriginSourcePublicationInvalid
	}
	start, _ := originDate(text(m["issuedAt"]))
	end, _ := originDate(text(m["expiresAt"]))
	current := time.UnixMilli(now.UnixMilli())
	if current.Before(start) || !current.Before(end) {
		return ErrOriginSourcePublicationInvalid
	}
	signature, err := base64.RawURLEncoding.Strict().DecodeString(sig)
	if err != nil || len(signature) != 64 || base64.RawURLEncoding.EncodeToString(signature) != sig || !ed25519.Verify(trust.PublicKey, []byte(canonical), signature) {
		return ErrOriginSourcePublicationInvalid
	}
	return nil
}

// BuildOriginSourcePlaylist returns stable session-relative VOD bytes. Serving
// resolves these identifiers under its own authorized session path; no URL,
// physical offset, key reference, or viewer credential is embedded here.
func BuildOriginSourcePlaylist(mapRaw []byte) ([]byte, error) {
	m, err := DecodeSegmentTransportMap(mapRaw)
	if err != nil || !vodContentID.MatchString(m.ContentKeyID) {
		return nil, ErrOriginSourcePublicationInvalid
	}
	var max int64
	for _, p := range m.Parents[1:] {
		if p.DurationUs > max {
			max = p.DurationUs
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:%d\n#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:VOD\n", (max+999999)/1000000)
	for _, p := range m.Parents {
		fmt.Fprintf(&b, "#EXT-X-KEY:METHOD=AES-128,URI=\"key/%s\",IV=0x%s\n", m.ContentKeyID, p.IV)
		if p.Kind == "init" {
			b.WriteString("#EXT-X-MAP:URI=\"init\"\n")
		} else {
			fmt.Fprintf(&b, "#EXTINF:%d.%06d,\nsegment/%d\n", p.DurationUs/1000000, p.DurationUs%1000000, p.Index)
		}
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return []byte(b.String()), nil
}
