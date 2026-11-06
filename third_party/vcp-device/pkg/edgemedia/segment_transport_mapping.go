package edgemedia

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"slices"
	"strconv"
	"unicode/utf8"
)

// Read-only Go binding of shared edge-media-contracts/src/segment-transport-mapping.ts.
// Signatures and digests are external to this contract. ParentOffset is logical
// within the parent ciphertext, never a physical storage offset.
const (
	SegmentTransportMapProtocol     = "mesh-segment-transport-map-v1"
	SegmentTransportMapDomain       = "flashmate.mesh.segment-transport-map.v1"
	SegmentTransportMapMaxParents   = 20000
	SegmentTransportParentMaxBytes  = 64 * 1024 * 1024
	SegmentTransportParentMaxBlocks = 16
	SegmentTransportBlockMaxBytes   = 4194304
	SegmentTransportMapMaxRawBytes  = 4 * 1024 * 1024
)

type SegmentTransportBlock struct {
	BlockIndex   int64  `json:"blockIndex"`
	ParentOffset int64  `json:"parentOffset"`
	Length       int64  `json:"length"`
	CipherSHA256 string `json:"cipherSha256"`
}
type SegmentTransportParent struct {
	Kind         string                  `json:"kind"`
	Index        int64                   `json:"index"`
	DurationUs   int64                   `json:"durationUs"`
	CipherBytes  int64                   `json:"cipherBytes"`
	CipherSHA256 string                  `json:"cipherSha256"`
	IV           string                  `json:"iv"`
	Blocks       []SegmentTransportBlock `json:"blocks"`
}
type SegmentTransportMap struct {
	Protocol          string                   `json:"protocol"`
	AuthorityDomainID string                   `json:"authorityDomainId"`
	CloudEpisodeID    string                   `json:"cloudEpisodeId"`
	MediaID           string                   `json:"mediaId"`
	AssetVersion      string                   `json:"assetVersion"`
	RenditionID       string                   `json:"renditionId"`
	Codec             string                   `json:"codec"`
	Profile           string                   `json:"profile"`
	SourceVersion     string                   `json:"sourceVersion"`
	PolicyVersion     string                   `json:"policyVersion"`
	ContentKeyID      string                   `json:"contentKeyId"`
	KeyVersion        int64                    `json:"keyVersion"`
	Parents           []SegmentTransportParent `json:"parents"`
}

var segmentTransportMapFields = []string{"protocol", "authorityDomainId", "cloudEpisodeId", "mediaId", "assetVersion", "renditionId", "codec", "profile", "sourceVersion", "policyVersion", "contentKeyId", "keyVersion", "parents"}
var segmentTransportParentFields = []string{"kind", "index", "durationUs", "cipherBytes", "cipherSha256", "iv", "blocks"}
var segmentTransportBlockFields = []string{"blockIndex", "parentOffset", "length", "cipherSha256"}

func segmentTransportInteger(value any, min, max float64) bool {
	n := number(value)
	return !math.IsNaN(n) && !math.IsInf(n, 0) && math.Trunc(n) == n && n >= min && n <= max && !(n == 0 && math.Signbit(n))
}

// ValidateSegmentTransportMap returns the authoritative TS error code, or "".
// Objects/arrays use the standard encoding/json map[string]any / []any model;
// numeric values may also be Go int/int64, as in the other shared bindings.
func ValidateSegmentTransportMap(m map[string]any) string {
	const safe = 9007199254740991
	if !exact(m, segmentTransportMapFields) {
		return "SEGMENT_TRANSPORT_MAP_FIELDS"
	}
	if text(m["protocol"]) != SegmentTransportMapProtocol {
		return "INVALID_SEGMENT_TRANSPORT_MAP"
	}
	for _, field := range []string{"authorityDomainId", "cloudEpisodeId", "mediaId", "assetVersion", "renditionId", "sourceVersion", "policyVersion", "contentKeyId"} {
		if !mediaRef.MatchString(text(m[field])) {
			return "SEGMENT_TRANSPORT_MAP_IDENTITY"
		}
	}
	profile, codec := text(m["profile"]), text(m["codec"])
	if (profile != "full" && profile != "preview") || (codec != "h264" && codec != "hevc") || text(m["renditionId"]) != text(m["assetVersion"])+"/"+profile || !segmentTransportInteger(m["keyVersion"], 1, safe) {
		return "SEGMENT_TRANSPORT_MAP_IDENTITY"
	}
	parents, ok := m["parents"].([]any)
	if !ok || len(parents) < 2 || len(parents) > SegmentTransportMapMaxParents {
		return "SEGMENT_TRANSPORT_MAP_PARENTS"
	}
	for i, v := range parents {
		p, ok := v.(map[string]any)
		if !ok || !exact(p, segmentTransportParentFields) {
			return "SEGMENT_TRANSPORT_MAP_FIELDS"
		}
		kind, minDuration := "segment", float64(1)
		if i == 0 {
			kind, minDuration = "init", 0
		}
		if text(p["kind"]) != kind || !segmentTransportInteger(p["index"], -1, safe) || number(p["index"]) != float64(i-1) ||
			!segmentTransportInteger(p["durationUs"], minDuration, safe) || (i == 0 && number(p["durationUs"]) != 0) ||
			!segmentTransportInteger(p["cipherBytes"], 1, SegmentTransportParentMaxBytes) || int64(number(p["cipherBytes"]))%16 != 0 ||
			!hex64.MatchString(text(p["cipherSha256"])) || !hex32.MatchString(text(p["iv"])) {
			return "SEGMENT_TRANSPORT_MAP_PARENTS"
		}
		blocks, ok := p["blocks"].([]any)
		if !ok || len(blocks) < 1 || len(blocks) > SegmentTransportParentMaxBlocks {
			return "SEGMENT_TRANSPORT_MAP_BLOCKS"
		}
		offset := float64(0)
		for j, v := range blocks {
			b, ok := v.(map[string]any)
			if !ok || !exact(b, segmentTransportBlockFields) {
				return "SEGMENT_TRANSPORT_MAP_FIELDS"
			}
			if !segmentTransportInteger(b["blockIndex"], 0, safe) || number(b["blockIndex"]) != float64(j) ||
				!segmentTransportInteger(b["parentOffset"], 0, safe) || number(b["parentOffset"]) != offset ||
				!segmentTransportInteger(b["length"], 1, SegmentTransportBlockMaxBytes) || !hex64.MatchString(text(b["cipherSha256"])) {
				return "SEGMENT_TRANSPORT_MAP_BLOCKS"
			}
			offset += number(b["length"])
			if offset > number(p["cipherBytes"]) {
				return "SEGMENT_TRANSPORT_MAP_BLOCKS"
			}
		}
		if offset != number(p["cipherBytes"]) {
			return "SEGMENT_TRANSPORT_MAP_BLOCKS"
		}
	}
	if len(segmentTransportCanonical(segmentTransportTyped(m))) > SegmentTransportMapMaxRawBytes {
		return "SEGMENT_TRANSPORT_MAP_SIZE"
	}
	return ""
}

// Conversion happens only after validation; do not decode raw into structs, which
// would accept case-insensitive fields and would not normalize JS numeric syntax.
func segmentTransportTyped(m map[string]any) SegmentTransportMap {
	out := SegmentTransportMap{
		Protocol: text(m["protocol"]), AuthorityDomainID: text(m["authorityDomainId"]), CloudEpisodeID: text(m["cloudEpisodeId"]), MediaID: text(m["mediaId"]),
		AssetVersion: text(m["assetVersion"]), RenditionID: text(m["renditionId"]), Codec: text(m["codec"]), Profile: text(m["profile"]),
		SourceVersion: text(m["sourceVersion"]), PolicyVersion: text(m["policyVersion"]), ContentKeyID: text(m["contentKeyId"]), KeyVersion: int64(number(m["keyVersion"])),
	}
	for _, v := range m["parents"].([]any) {
		p := v.(map[string]any)
		parent := SegmentTransportParent{Kind: text(p["kind"]), Index: int64(number(p["index"])), DurationUs: int64(number(p["durationUs"])), CipherBytes: int64(number(p["cipherBytes"])), CipherSHA256: text(p["cipherSha256"]), IV: text(p["iv"])}
		for _, v := range p["blocks"].([]any) {
			b := v.(map[string]any)
			parent.Blocks = append(parent.Blocks, SegmentTransportBlock{BlockIndex: int64(number(b["blockIndex"])), ParentOffset: int64(number(b["parentOffset"])), Length: int64(number(b["length"])), CipherSHA256: text(b["cipherSha256"])})
		}
		out.Parents = append(out.Parents, parent)
	}
	return out
}

func segmentTransportCanonical(m SegmentTransportMap) string {
	parents := make([]any, 0, len(m.Parents))
	for _, p := range m.Parents {
		blocks := make([]any, 0, len(p.Blocks))
		for _, b := range p.Blocks {
			blocks = append(blocks, []any{b.BlockIndex, b.ParentOffset, b.Length, b.CipherSHA256})
		}
		parents = append(parents, []any{p.Kind, p.Index, p.DurationUs, p.CipherBytes, p.CipherSHA256, p.IV, blocks})
	}
	// Validation guarantees ASCII-only strings and safe integers, so Marshal is
	// byte-identical to JSON.stringify without HTML/string/float discrepancies.
	raw, _ := json.Marshal([]any{SegmentTransportMapDomain, m.Protocol, m.AuthorityDomainID, m.CloudEpisodeID, m.MediaID, m.AssetVersion, m.RenditionID, m.Codec, m.Profile, m.SourceVersion, m.PolicyVersion, m.ContentKeyID, m.KeyVersion, parents})
	return string(raw)
}

// DecodeSegmentTransportMap strictly parses and validates before exposing data.
func DecodeSegmentTransportMap(raw []byte) (SegmentTransportMap, error) {
	m, err := segmentTransportJSONObject(raw)
	if err != nil {
		return SegmentTransportMap{}, err
	}
	if code := ValidateSegmentTransportMap(m); code != "" {
		return SegmentTransportMap{}, errors.New(code)
	}
	return segmentTransportTyped(m), nil
}

// CanonicalSegmentTransportMap emits the fixed recursive array encoding. It does
// not hash, sign, authenticate, publish, or grant access to the map.
func CanonicalSegmentTransportMap(raw []byte) (string, error) {
	m, err := DecodeSegmentTransportMap(raw)
	if err != nil {
		return "", err
	}
	return segmentTransportCanonical(m), nil
}

// This small adapter follows uniqueJSONObject, but uses the TS depth limit (5)
// and JS Number conversion. In particular 1e400 parses to Infinity in TS and
// reaches schema validation; -0, -0.0, -0e0 and negative underflow retain sign.
// Existing shared JSON helpers keep their original behavior unchanged.
func segmentTransportJSONObject(raw []byte) (map[string]any, error) {
	invalid := errors.New("INVALID_SEGMENT_TRANSPORT_MAP_JSON")
	if len(raw) > SegmentTransportMapMaxRawBytes || !utf8.Valid(raw) || !json.Valid(raw) || !sessionJSONUnicodeValid(raw) {
		return nil, invalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value func(int) (any, error)
	value = func(depth int) (any, error) {
		if depth > 5 {
			return nil, invalid
		}
		token, err := decoder.Token()
		if err != nil {
			return nil, invalid
		}
		if d, ok := token.(json.Delim); ok {
			switch d {
			case '{':
				var fields []string
				switch depth {
				case 0:
					fields = segmentTransportMapFields
				case 2:
					fields = segmentTransportParentFields
				case 4:
					fields = segmentTransportBlockFields
				default:
					return nil, invalid
				}
				object := map[string]any{}
				for decoder.More() {
					name, err := decoder.Token()
					if err != nil {
						return nil, invalid
					}
					key, ok := name.(string)
					if !ok || !slices.Contains(fields, key) {
						return nil, invalid
					}
					if _, exists := object[key]; exists {
						return nil, invalid
					}
					item, err := value(depth + 1)
					if err != nil {
						return nil, err
					}
					object[key] = item
				}
				if _, err := decoder.Token(); err != nil {
					return nil, invalid
				}
				return object, nil
			case '[':
				items := []any{}
				for decoder.More() {
					item, err := value(depth + 1)
					if err != nil {
						return nil, err
					}
					items = append(items, item)
				}
				if _, err := decoder.Token(); err != nil {
					return nil, invalid
				}
				return items, nil
			default:
				return nil, invalid
			}
		}
		if n, ok := token.(json.Number); ok {
			parsed, err := strconv.ParseFloat(string(n), 64)
			// JSON grammar was checked above; ErrRange means JS +/-Infinity.
			if err != nil && !errors.Is(err, strconv.ErrRange) {
				return nil, invalid
			}
			return parsed, nil
		}
		return token, nil
	}
	input, err := value(0)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, invalid
	}
	object, _ := input.(map[string]any)
	// A syntactically valid non-object is a schema FIELDS error, not raw JSON.
	return object, nil
}
