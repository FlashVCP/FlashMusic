package edgemedia

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"
)

// Go binding of shared media-publication.ts; its source/vectors own the wire format.
const MediaPublicationProtocol = "mesh-publication-v1"
const MediaPublicationDomain = "flashmate.mesh.publication.v1"
const IntegrityCanonicalV2Domain = "flashmate.mesh.integrity.v2"

var publicationFields = []string{"protocol", "publisherId", "signingKeyId", "environment", "mediaId", "assetVersion", "renditionId", "keyVersion", "contentKeyId", "masterPlaylistSha256", "mediaPlaylistSha256", "integritySha256", "merkleRoot", "issuedAt", "expiresAt"}
var publicationUTC = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$`)

const publicationTimeLayout = "2006-01-02T15:04:05.000Z"

func publicationTime(value any) (time.Time, bool) {
	s := text(value)
	if !publicationUTC.MatchString(s) {
		return time.Time{}, false
	}
	t, err := time.Parse(publicationTimeLayout, s)
	return t, err == nil && t.Format(publicationTimeLayout) == s
}
func ValidateMediaPublication(p map[string]any) string {
	if p == nil {
		return "INVALID_MEDIA_PUBLICATION"
	}
	if !exact(p, publicationFields) {
		return "MEDIA_PUBLICATION_FIELDS"
	}
	environment := text(p["environment"])
	if p["protocol"] != MediaPublicationProtocol || (environment != "test" && environment != "development" && environment != "preview" && environment != "production") {
		return "INVALID_MEDIA_PUBLICATION"
	}
	for _, field := range []string{"publisherId", "signingKeyId", "mediaId", "assetVersion", "renditionId", "contentKeyId"} {
		if !mediaRef.MatchString(text(p[field])) {
			return "INVALID_MEDIA_PUBLICATION"
		}
	}
	version, rendition := text(p["assetVersion"]), text(p["renditionId"])
	if !strings.HasPrefix(rendition, version+"/") || len(rendition) == len(version)+1 {
		return "MEDIA_PUBLICATION_RENDITION"
	}
	if !integer(p["keyVersion"]) {
		return "INVALID_MEDIA_PUBLICATION"
	}
	for _, field := range []string{"masterPlaylistSha256", "mediaPlaylistSha256", "integritySha256", "merkleRoot"} {
		if !hex64.MatchString(text(p[field])) {
			return "INVALID_MEDIA_PUBLICATION"
		}
	}
	start, ok := publicationTime(p["issuedAt"])
	end, endOK := publicationTime(p["expiresAt"])
	if !ok || !endOK || !end.After(start) {
		return "MEDIA_PUBLICATION_TIME"
	}
	return ""
}
func CanonicalMediaPublication(raw []byte) (string, error) {
	p, err := uniqueJSONObject(raw, 16*1024)
	if err != nil {
		return "", errors.New("INVALID_MEDIA_PUBLICATION")
	}
	if code := ValidateMediaPublication(p); code != "" {
		return "", errors.New(code)
	}
	values := []any{MediaPublicationDomain}
	for _, field := range publicationFields {
		values = append(values, p[field])
	}
	encoded, err := json.Marshal(values)
	return string(encoded), err
}
func CanonicalMediaIntegrityManifestV2(raw []byte) (string, error) {
	m, err := uniqueJSONObject(raw, 8*1024*1024)
	if err != nil {
		return "", errors.New("INVALID_INTEGRITY_MANIFEST")
	}
	if code := ValidateMediaIntegrityManifest(m); code != "" {
		return "", errors.New(code)
	}
	init := m["init"].(map[string]any)
	segments := []any{}
	for _, value := range m["segments"].([]any) {
		s := value.(map[string]any)
		// Shared validation already guarantees a contiguous small integer; int
		// also normalizes JSON -0 to JS JSON.stringify's canonical 0.
		segments = append(segments, []any{int(number(s["index"])), s["bytes"], s["cipherSha256"], s["iv"], s["durationMs"]})
	}
	values := []any{IntegrityCanonicalV2Domain, m["schema"], m["mediaId"], m["assetVersion"], m["renditionId"], m["keyVersion"], []any{init["bytes"], init["cipherSha256"], init["iv"]}, segments, m["plaintextDigest"]}
	encoded, err := json.Marshal(values)
	return string(encoded), err
}

// TrustedPublicationKey is local trust configuration, never accepted from a request.
// This B/C primitive is not an A1 authentication entry and grants no playback permission.
type TrustedPublicationKey struct {
	PublisherID, SigningKeyID, Environment string
	PublicKey                              ed25519.PublicKey
}

func VerifyMediaPublication(raw []byte, signature string, trust TrustedPublicationKey, now time.Time) error {
	canonical, err := CanonicalMediaPublication(raw)
	if err != nil {
		return err
	}
	p, err := uniqueJSONObject(raw, 16*1024)
	if err != nil {
		return err
	}
	if len(trust.PublicKey) != ed25519.PublicKeySize || text(p["publisherId"]) != trust.PublisherID || text(p["signingKeyId"]) != trust.SigningKeyID || text(p["environment"]) != trust.Environment {
		return errors.New("MEDIA_PUBLICATION_TRUST_MISMATCH")
	}
	start, _ := publicationTime(p["issuedAt"])
	end, _ := publicationTime(p["expiresAt"])
	// Match the contract's Date precision and half-open validity interval.
	current := time.UnixMilli(now.UnixMilli())
	if current.Before(start) || !current.Before(end) {
		return errors.New("MEDIA_PUBLICATION_EXPIRED")
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(signature)
	if err != nil || len(decoded) != ed25519.SignatureSize || base64.RawURLEncoding.EncodeToString(decoded) != signature || !ed25519.Verify(trust.PublicKey, []byte(canonical), decoded) {
		return errors.New("MEDIA_PUBLICATION_SIGNATURE_INVALID")
	}
	return nil
}

// JSON adapters reject duplicate keys and trailing data before creating the shared object.
func uniqueJSONObject(raw []byte, limit int) (map[string]any, error) {
	if len(raw) > limit {
		return nil, errors.New("JSON_SIZE_LIMIT")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	var value func(int) (any, error)
	value = func(depth int) (any, error) {
		if depth > 8 {
			return nil, errors.New("JSON_DEPTH_LIMIT")
		}
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		if delimiter, ok := token.(json.Delim); ok {
			switch delimiter {
			case '{':
				m := map[string]any{}
				for decoder.More() {
					name, err := decoder.Token()
					if err != nil {
						return nil, err
					}
					key, ok := name.(string)
					if !ok {
						return nil, errors.New("JSON_OBJECT_KEY")
					}
					if _, exists := m[key]; exists {
						return nil, errors.New("JSON_DUPLICATE_KEY")
					}
					item, err := value(depth + 1)
					if err != nil {
						return nil, err
					}
					m[key] = item
				}
				_, err = decoder.Token()
				return m, err
			case '[':
				items := []any{}
				for decoder.More() {
					item, err := value(depth + 1)
					if err != nil {
						return nil, err
					}
					items = append(items, item)
				}
				_, err = decoder.Token()
				return items, err
			default:
				return nil, errors.New("JSON_DELIMITER")
			}
		}
		return token, nil
	}
	input, err := value(0)
	if err != nil {
		return nil, err
	}
	if _, err = decoder.Token(); err != io.EOF {
		return nil, errors.New("JSON_TRAILING_DATA")
	}
	object, ok := input.(map[string]any)
	if !ok {
		return nil, errors.New("JSON_OBJECT_REQUIRED")
	}
	return object, nil
}
