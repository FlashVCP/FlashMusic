package edgemedia

import (
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"time"
)

// Bindings of shared/media-node-authorization.ts. These pure checks do not
// establish signatures, parent authority, durable revocation or atomic budgets.
var meshNodeGrantFields = []string{"protocol", "grantId", "authorityDomainId", "environment", "regionEpoch", "leaseDigest", "parentGrantRef", "parentPermitDigest", "taskId", "attemptId", "nodeId", "bootId", "leaseId", "reservationId", "executionRef", "capability", "windowId", "startsAt", "expiresAt", "maxBytes", "bandwidthBps", "sessionRevocationVersion", "nodeRevocationVersion"}
var meshStatusFields = []string{"protocol", "authorityDomainId", "environment", "regionEpoch", "grantId", "leaseDigest", "nodeId", "bootId", "leaseId", "parentPermitDigest", "sessionId", "sessionRevocationVersion", "nodeRevocationVersion", "state", "issuedAt", "expiresAt"}
var meshCounter = regexp.MustCompile(`^(0|[1-9][0-9]{0,18})$`)

func meshCounterValid(v any, zero bool) bool {
	s, ok := v.(string)
	return ok && meshCounter.MatchString(s) && (zero || s != "0") && (len(s) < 19 || s <= "9223372036854775807")
}
func meshRefs(m map[string]any, fields ...string) bool {
	for _, f := range fields {
		if !ref.MatchString(text(m[f])) {
			return false
		}
	}
	return true
}
func meshEnvironment(v any) bool {
	return v == "test" || v == "development" || v == "preview" || v == "production"
}
func meshScope(m map[string]any) bool {
	return meshRefs(m, "authorityDomainId", "grantId", "nodeId", "bootId", "leaseId") && meshEnvironment(m["environment"]) && meshCounterValid(m["regionEpoch"], false) && meshCounterValid(m["sessionRevocationVersion"], false) && meshCounterValid(m["nodeRevocationVersion"], true) && hex64.MatchString(text(m["leaseDigest"])) && hex64.MatchString(text(m["parentPermitDigest"]))
}
func ValidateMeshNodeGrant(m map[string]any) string {
	if m == nil {
		return "MESH_GRANT_INVALID"
	}
	if !exact(m, meshNodeGrantFields) {
		return "MESH_GRANT_FIELDS"
	}
	if m["protocol"] != "mesh-node-grant-v1" || !meshScope(m) || !meshRefs(m, "parentGrantRef", "taskId", "attemptId", "reservationId", "executionRef", "windowId") || m["executionRef"] != m["parentGrantRef"] || m["capability"] != "MEDIA_SEGMENT_CACHE" || !integer(m["maxBytes"]) || !integer(m["bandwidthBps"]) {
		return "MESH_GRANT_INVALID"
	}
	start, a := publicationTime(m["startsAt"])
	end, b := publicationTime(m["expiresAt"])
	if !a || !b || !end.After(start) {
		return "MESH_GRANT_TIME"
	}
	return ""
}
func ValidateMeshStatus(m map[string]any) string {
	if m == nil {
		return "MESH_STATUS_INVALID"
	}
	if !exact(m, meshStatusFields) {
		return "MESH_STATUS_FIELDS"
	}
	if m["protocol"] != "mesh-status-v1" || !meshScope(m) || !meshRefs(m, "sessionId") || (m["state"] != "active" && m["state"] != "revoked") {
		return "MESH_STATUS_INVALID"
	}
	start, a := publicationTime(m["issuedAt"])
	end, b := publicationTime(m["expiresAt"])
	// Compare milliseconds rather than time.Duration, which overflows over centuries.
	if !a || !b || end.UnixMilli() <= start.UnixMilli() || end.UnixMilli()-start.UnixMilli() > MeshStatusMaxAge.Milliseconds() {
		return "MESH_STATUS_TIME"
	}
	return ""
}
func canonicalMeshObject(raw []byte, fields []string, domain, invalid string, validate func(map[string]any) string) (string, error) {
	m, err := uniqueJSONObject(raw, 16*1024)
	if err != nil {
		return "", errors.New(invalid)
	}
	if code := validate(m); code != "" {
		return "", errors.New(code)
	}
	values := []any{domain}
	for _, f := range fields {
		values = append(values, m[f])
	}
	encoded, err := json.Marshal(values)
	return string(encoded), err
}
func CanonicalMeshNodeGrant(raw []byte) (string, error) {
	return canonicalMeshObject(raw, meshNodeGrantFields, "flashmate.mesh.node-grant.v1", "MESH_GRANT_INVALID", ValidateMeshNodeGrant)
}
func CanonicalMeshStatus(raw []byte) (string, error) {
	return canonicalMeshObject(raw, meshStatusFields, "flashmate.mesh.status.v1", "MESH_STATUS_INVALID", ValidateMeshStatus)
}

func meshNowValid(nowMs float64) bool {
	return !math.IsNaN(nowMs) && !math.IsInf(nowMs, 0) && math.Abs(nowMs) <= 9007199254740991 && math.Trunc(nowMs) == nowMs
}

// MatchMeshStatusToGrant matches already authenticated originals only. A blank
// result is not delivery authorization. Callers still need signed v2 scope,
// current parent authority, durable watermarks/tombstones and atomic budgets.
func MatchMeshStatusToGrant(status, grant map[string]any, sessionID string, nowMs float64) string {
	if code := ValidateMeshNodeGrant(grant); code != "" {
		return code
	}
	if code := ValidateMeshStatus(status); code != "" {
		return code
	}
	for _, f := range []string{"authorityDomainId", "environment", "regionEpoch", "grantId", "leaseDigest", "nodeId", "bootId", "leaseId", "parentPermitDigest", "sessionRevocationVersion", "nodeRevocationVersion"} {
		if status[f] != grant[f] {
			return "MESH_STATUS_TARGET"
		}
	}
	if status["sessionId"] != sessionID {
		return "MESH_STATUS_TARGET"
	}
	if status["state"] != "active" {
		return "MESH_STATUS_REVOKED"
	}
	start, _ := publicationTime(status["issuedAt"])
	end, _ := publicationTime(status["expiresAt"])
	grantStart, _ := publicationTime(grant["startsAt"])
	grantEnd, _ := publicationTime(grant["expiresAt"])
	if !meshNowValid(nowMs) || nowMs < float64(start.UnixMilli()) || nowMs >= float64(end.UnixMilli()) || start.Before(grantStart) || end.After(grantEnd) {
		return "MESH_STATUS_TIME"
	}
	return ""
}

// Replaying a previously accepted status must never refresh its deadline.
const MeshStatusMaxAge = 30 * time.Second
