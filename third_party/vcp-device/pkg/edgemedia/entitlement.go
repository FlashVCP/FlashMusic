package edgemedia

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"
)

// ContentEntitlementProtocol is a VCP-owned service-to-service proof. It is
// deliberately separate from mesh leases, node grants and media playback URLs.
const ContentEntitlementProtocol = "vcp-content-entitlement-v1"

const contentEntitlementDomain = "vcp.content-entitlement.v1"

var contentEntitlementFields = []string{
	"protocol", "issuerId", "authorityDomainId", "audienceId", "audienceSessionId",
	"operatorId", "mediaId", "assetVersion", "renditionId", "contentClass",
	"entitlementId", "entitlementVersion", "revocationVersion", "issuedAt", "expiresAt",
}

var (
	ErrContentEntitlementExpired   = errors.New("CONTENT_ENTITLEMENT_EXPIRED")
	ErrContentEntitlementSignature = errors.New("CONTENT_ENTITLEMENT_SIGNATURE_INVALID")
)

// ContentEntitlementTrust is deployment configuration. It must never be
// accepted from an audience or playback request.
type ContentEntitlementTrust struct {
	IssuerID          string
	AuthorityDomainID string
	PublicKey         ed25519.PublicKey
}

// ContentEntitlementExpectation comes from already authenticated service
// context. A request body cannot populate this structure.
type ContentEntitlementExpectation struct {
	AudienceID        string
	AudienceSessionID string
	OperatorID        string
	MediaID           string
	AssetVersion      string
	RenditionID       string
}

func ValidateContentEntitlement(m map[string]any) string {
	if m == nil {
		return "CONTENT_ENTITLEMENT_INVALID"
	}
	if !exact(m, contentEntitlementFields) {
		return "CONTENT_ENTITLEMENT_FIELDS"
	}
	if m["protocol"] != ContentEntitlementProtocol {
		return "CONTENT_ENTITLEMENT_PROTOCOL"
	}
	for _, field := range []string{"issuerId", "authorityDomainId", "audienceId", "audienceSessionId", "operatorId", "mediaId", "assetVersion", "entitlementId"} {
		if !ref.MatchString(text(m[field])) {
			if field == "audienceId" || field == "audienceSessionId" {
				return "CONTENT_ENTITLEMENT_AUDIENCE"
			}
			return "CONTENT_ENTITLEMENT_INVALID"
		}
	}
	if m["contentClass"] != "B" && m["contentClass"] != "C" {
		return "CONTENT_ENTITLEMENT_CLASS"
	}
	assetVersion, rendition := text(m["assetVersion"]), text(m["renditionId"])
	if !mediaRef.MatchString(rendition) || len(rendition) <= len(assetVersion)+1 || rendition[:len(assetVersion)+1] != assetVersion+"/" {
		return "CONTENT_ENTITLEMENT_RENDITION"
	}
	if !meshCounterValid(m["entitlementVersion"], true) || !meshCounterValid(m["revocationVersion"], true) {
		return "CONTENT_ENTITLEMENT_VERSION"
	}
	start, startOK := publicationTime(m["issuedAt"])
	end, endOK := publicationTime(m["expiresAt"])
	if !startOK || !endOK || !end.After(start) || end.Sub(start) > 15*time.Minute {
		return "CONTENT_ENTITLEMENT_TIME"
	}
	return ""
}

func CanonicalContentEntitlement(raw []byte) (string, error) {
	m, err := uniqueJSONObject(raw, 16*1024)
	if err != nil {
		return "", errors.New("CONTENT_ENTITLEMENT_INVALID")
	}
	if code := ValidateContentEntitlement(m); code != "" {
		return "", errors.New(code)
	}
	values := []any{contentEntitlementDomain}
	for _, field := range contentEntitlementFields {
		values = append(values, m[field])
	}
	encoded, err := json.Marshal(values)
	return string(encoded), err
}

func SignContentEntitlement(raw []byte, privateKey ed25519.PrivateKey) (string, error) {
	canonical, err := CanonicalContentEntitlement(raw)
	if err != nil || len(privateKey) != ed25519.PrivateKeySize {
		if err != nil {
			return "", err
		}
		return "", ErrContentEntitlementSignature
	}
	return base64.RawURLEncoding.EncodeToString(ed25519.Sign(privateKey, []byte(canonical))), nil
}

func VerifyContentEntitlement(raw []byte, signature string, trust ContentEntitlementTrust, expected ContentEntitlementExpectation, now time.Time) error {
	canonical, err := CanonicalContentEntitlement(raw)
	if err != nil {
		return err
	}
	m, err := uniqueJSONObject(raw, 16*1024)
	if err != nil {
		return errors.New("CONTENT_ENTITLEMENT_INVALID")
	}
	if len(trust.PublicKey) != ed25519.PublicKeySize || text(m["issuerId"]) != trust.IssuerID || text(m["authorityDomainId"]) != trust.AuthorityDomainID {
		return errors.New("CONTENT_ENTITLEMENT_TRUST_MISMATCH")
	}
	if expected.AudienceID == "" || expected.AudienceSessionID == "" || expected.OperatorID == "" || expected.MediaID == "" || expected.AssetVersion == "" || expected.RenditionID == "" {
		return errors.New("CONTENT_ENTITLEMENT_EXPECTATION_REQUIRED")
	}
	for field, value := range map[string]string{
		"audienceId": expected.AudienceID, "audienceSessionId": expected.AudienceSessionID,
		"operatorId": expected.OperatorID, "mediaId": expected.MediaID,
		"assetVersion": expected.AssetVersion, "renditionId": expected.RenditionID,
	} {
		if text(m[field]) != value {
			return errors.New("CONTENT_ENTITLEMENT_BINDING_MISMATCH")
		}
	}
	start, _ := publicationTime(m["issuedAt"])
	end, _ := publicationTime(m["expiresAt"])
	now = time.UnixMilli(now.UnixMilli())
	if now.Before(start) || !now.Before(end) {
		return ErrContentEntitlementExpired
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(signature)
	if err != nil || len(decoded) != ed25519.SignatureSize || base64.RawURLEncoding.EncodeToString(decoded) != signature || !ed25519.Verify(trust.PublicKey, []byte(canonical), decoded) {
		return ErrContentEntitlementSignature
	}
	return nil
}
