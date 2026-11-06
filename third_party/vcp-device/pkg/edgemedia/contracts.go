package edgemedia

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"
)

const IntegritySchema = "flashmate.edge.hls.integrity.v1"
const MeshBlobMaxBytes = 4 * 1024 * 1024

var hex32 = regexp.MustCompile(`^[0-9a-f]{32}$`)
var ref = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]{0,127}$`)
var mediaRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._/-]{0,127}$`)
var nonce = regexp.MustCompile(`^[A-Za-z0-9_-]{16,512}$`)
var iso = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?(?:Z|[+-]\d{2}:\d{2})$`)
var leaseFields = []string{"protocol", "sessionId", "deviceKeyHash", "nodes", "allowedDigestsRoot", "retentionClass", "maxBytes", "bandwidthBps", "startsAt", "expiresAt", "nonce"}
var manifestFields = []string{"schema", "mediaId", "assetVersion", "renditionId", "keyVersion", "init", "segments", "plaintextDigest"}

func exact(m map[string]any, fields []string) bool {
	if len(m) != len(fields) {
		return false
	}
	for _, f := range fields {
		if _, ok := m[f]; !ok {
			return false
		}
	}
	return true
}
func text(v any) string { s, _ := v.(string); return s }
func integer(v any) bool {
	var n float64
	switch x := v.(type) {
	case float64:
		n = x
	case int:
		n = float64(x)
	case int64:
		n = float64(x)
	default:
		return false
	}
	return !math.IsNaN(n) && !math.IsInf(n, 0) && n > 0 && n <= 9007199254740991 && math.Trunc(n) == n
}
func array(v any) []any { a, _ := v.([]any); return a }
func number(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	}
	return math.NaN()
}

func ValidateMediaLease(m map[string]any) string {
	if m == nil {
		return "INVALID_MEDIA_LEASE"
	}
	for _, f := range []string{"mediaId", "userId", "profile", "keyVersion", "assetVersion", "renditionId", "contentId", "accountId"} {
		if _, ok := m[f]; ok {
			return "MEDIA_LEASE_FORBIDDEN_FIELD"
		}
	}
	if !exact(m, leaseFields) {
		return "MEDIA_LEASE_UNKNOWN_FIELD"
	}
	if m["protocol"] != "mesh-lease-v2" {
		return "MEDIA_LEASE_PROTOCOL_UNSUPPORTED"
	}
	if !ref.MatchString(text(m["sessionId"])) || !hex64.MatchString(text(m["deviceKeyHash"])) || !hex64.MatchString(text(m["allowedDigestsRoot"])) || (m["retentionClass"] != "short" && m["retentionClass"] != "long") {
		return "INVALID_MEDIA_LEASE"
	}
	if !integer(m["maxBytes"]) || !integer(m["bandwidthBps"]) {
		return "MEDIA_LEASE_BUDGET_RANGE"
	}
	nodes := array(m["nodes"])
	if len(nodes) < 1 || len(nodes) > 64 {
		return "INVALID_MEDIA_LEASE"
	}
	for i, n := range nodes {
		if !ref.MatchString(text(n)) {
			return "INVALID_MEDIA_LEASE"
		}
		if i > 0 && text(nodes[i-1]) >= text(n) {
			return "MEDIA_LEASE_NODES_UNORDERED"
		}
	}
	if !nonce.MatchString(text(m["nonce"])) || !iso.MatchString(text(m["startsAt"])) || !iso.MatchString(text(m["expiresAt"])) {
		return "INVALID_MEDIA_LEASE"
	}
	start, e1 := time.Parse(time.RFC3339Nano, text(m["startsAt"]))
	end, e2 := time.Parse(time.RFC3339Nano, text(m["expiresAt"]))
	if e1 != nil || e2 != nil || end.UnixMilli() <= start.UnixMilli() {
		return "MEDIA_LEASE_TIME_RANGE"
	}
	return ""
}
func validBlock(v any, segment bool) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	fields := []string{"bytes", "cipherSha256", "iv"}
	if segment {
		fields = append(fields, "index", "durationMs")
	}
	if !exact(m, fields) || !integer(m["bytes"]) || !hex64.MatchString(text(m["cipherSha256"])) || !hex32.MatchString(text(m["iv"])) {
		return false
	}
	if segment {
		n := number(m["index"])
		return !math.IsNaN(n) && n >= 0 && n <= 9007199254740991 && math.Trunc(n) == n && integer(m["durationMs"])
	}
	return true
}
func ValidateMediaIntegrityManifest(m map[string]any) string {
	if m == nil {
		return "INVALID_INTEGRITY_MANIFEST"
	}
	if _, ok := m["init"]; !ok {
		return "INTEGRITY_INIT_REQUIRED"
	}
	if !exact(m, manifestFields) {
		return "INTEGRITY_UNKNOWN_FIELD"
	}
	if m["schema"] != IntegritySchema {
		return "INVALID_INTEGRITY_MANIFEST"
	}
	if !mediaRef.MatchString(text(m["mediaId"])) || !mediaRef.MatchString(text(m["assetVersion"])) || !mediaRef.MatchString(text(m["renditionId"])) {
		return "INVALID_INTEGRITY_MANIFEST"
	}
	if !strings.HasPrefix(text(m["renditionId"]), text(m["assetVersion"])+"/") {
		return "INTEGRITY_RENDITION_MISMATCH"
	}
	if !integer(m["keyVersion"]) || !hex64.MatchString(text(m["plaintextDigest"])) {
		return "INVALID_INTEGRITY_MANIFEST"
	}
	if !validBlock(m["init"], false) {
		return "INTEGRITY_INIT_REQUIRED"
	}
	segments := array(m["segments"])
	if len(segments) < 1 || len(segments) > 20000 {
		return "INTEGRITY_SEGMENT_RANGE"
	}
	for i, s := range segments {
		if !validBlock(s, true) {
			return "INTEGRITY_SEGMENT_RANGE"
		}
		if number(s.(map[string]any)["index"]) != float64(i) {
			return "INTEGRITY_SEGMENT_INDEX"
		}
	}
	return ""
}
func canonical(v any) (string, error) {
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	if e := encoder.Encode(v); e != nil {
		return "", e
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}
func CanonicalMediaLease(m map[string]any) (string, error) {
	if e := ValidateMediaLease(m); e != "" {
		return "", errors.New(e)
	}
	values := []any{"flashmate-mesh-lease-v2"}
	for _, f := range leaseFields {
		values = append(values, m[f])
	}
	return canonical(values)
}

type Init struct {
	Bytes        int64  `json:"bytes"`
	CipherSHA256 string `json:"cipherSha256"`
	IV           string `json:"iv"`
}
type Segment struct {
	Index        int    `json:"index"`
	Bytes        int64  `json:"bytes"`
	CipherSHA256 string `json:"cipherSha256"`
	IV           string `json:"iv"`
	DurationMS   int64  `json:"durationMs"`
}

// CanonicalMediaIntegrityManifest accepts raw JSON to retain nested insertion order,
// matching JSON.stringify in the authoritative TS function. Maps cannot retain it.
func CanonicalMediaIntegrityManifest(input []byte) (string, error) {
	var m map[string]any
	if err := json.Unmarshal(input, &m); err != nil {
		return "", err
	}
	if e := ValidateMediaIntegrityManifest(m); e != "" {
		return "", errors.New(e)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(input, &raw); err != nil {
		return "", err
	}
	initial, e := canonicalDigestBlock(raw["init"])
	if e != nil {
		return "", e
	}
	var segmentInputs []json.RawMessage
	if e = json.Unmarshal(raw["segments"], &segmentInputs); e != nil {
		return "", e
	}
	segments := []json.RawMessage{}
	for _, s := range segmentInputs {
		block, err := canonicalDigestBlock(s)
		if err != nil {
			return "", err
		}
		segments = append(segments, block)
	}
	return canonical([]any{IntegritySchema, m["mediaId"], m["assetVersion"], m["renditionId"], m["keyVersion"], initial, segments, m["plaintextDigest"]})
}

func canonicalDigestBlock(raw []byte) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if _, e := decoder.Token(); e != nil {
		return nil, e
	}
	order := []string{}
	values := map[string]any{}
	for decoder.More() {
		token, e := decoder.Token()
		if e != nil {
			return nil, e
		}
		key := token.(string)
		var value any
		if e = decoder.Decode(&value); e != nil {
			return nil, e
		}
		if _, exists := values[key]; !exists {
			order = append(order, key)
		}
		values[key] = value
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, key := range order {
		if i > 0 {
			b.WriteByte(',')
		}
		encodedKey, _ := canonical(key)
		b.WriteString(encodedKey)
		b.WriteByte(':')
		value := values[key]
		if n, ok := value.(json.Number); ok {
			f, e := n.Float64()
			if e != nil {
				return nil, e
			}
			value = int64(f)
		}
		encoded, e := canonical(value)
		if e != nil {
			return nil, e
		}
		b.WriteString(encoded)
	}
	b.WriteByte('}')
	return json.RawMessage(b.String()), nil
}
func MeshBlobStatus(status int) (string, string) {
	switch status {
	case 200:
		return "HIT", "accept"
	case 400:
		return "INVALID_DIGEST", "fail"
	case 401:
		return "INVALID_LEASE", "fail"
	case 403:
		return "DIGEST_NOT_AUTHORIZED", "fail"
	case 404:
		return "MISS", "next-node"
	case 410:
		return "EXPIRED", "next-node"
	case 429:
		return "THROTTLED", "retry-same"
	case 503:
		return "DRAINING", "next-node"
	}
	return "", "fail"
}

// VerifyMeshBlobResponse validates a successful mesh-blob response before any
// decryption or media parsing. Non-200 statuses are handled by MeshBlobStatus
// and therefore return nil here. The body must match the requested raw
// ciphertext SHA-256 and the authoritative byte-count header.
func VerifyMeshBlobResponse(status int, responseDigest, responseBytes, requestedDigest string, body []byte) error {
	if status != 200 {
		return nil
	}
	if !hex64.MatchString(requestedDigest) || responseDigest != requestedDigest {
		return errors.New("INVALID_BLOB_RESPONSE")
	}
	if responseBytes == "" {
		return errors.New("INVALID_BLOB_RESPONSE")
	}
	var declared uint64
	for _, c := range responseBytes {
		if c < '0' || c > '9' {
			return errors.New("INVALID_BLOB_RESPONSE")
		}
		if declared > (uint64(^uint(0)>>1)-uint64(c-'0'))/10 {
			return errors.New("INVALID_BLOB_RESPONSE")
		}
		declared = declared*10 + uint64(c-'0')
	}
	if declared == 0 || declared > MeshBlobMaxBytes || declared != uint64(len(body)) || len(body) == 0 || len(body) > MeshBlobMaxBytes {
		return errors.New("INVALID_BLOB_RESPONSE")
	}
	digest := sha256.Sum256(body)
	if hex.EncodeToString(digest[:]) != requestedDigest {
		return errors.New("INVALID_BLOB_RESPONSE")
	}
	return nil
}
