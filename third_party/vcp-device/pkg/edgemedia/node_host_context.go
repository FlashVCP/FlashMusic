package edgemedia

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
)

var ErrNodeHostContextInvalid = errors.New("EDGE_NODE_HOST_CONTEXT_INVALID")

type HostSourceContext struct {
	HostAppID         string `json:"hostAppId"`
	HostVersion       string `json:"hostVersion"`
	EcosystemSourceID string `json:"ecosystemSourceId"`
	ChannelID         string `json:"channelId"`
	OperatorSubjectID string `json:"operatorSubjectId,omitempty"`
}

var hostContextReference = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]{0,127}$`)
var hostContextVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_-]{0,63}$`)

func ValidateHostSourceContext(context HostSourceContext) error {
	if context.HostAppID != "flashmate-desktop" && context.HostAppID != "flashvcp-open-desktop" {
		return ErrNodeHostContextInvalid
	}
	if !hostContextVersion.MatchString(context.HostVersion) || !hostContextReference.MatchString(context.EcosystemSourceID) || !hostContextReference.MatchString(context.ChannelID) {
		return ErrNodeHostContextInvalid
	}
	if context.OperatorSubjectID != "" && !hostContextReference.MatchString(context.OperatorSubjectID) {
		return ErrNodeHostContextInvalid
	}
	return nil
}

func HostSourceContextDigest(context HostSourceContext) (string, error) {
	if err := ValidateHostSourceContext(context); err != nil {
		return "", err
	}
	raw, err := json.Marshal(context)
	if err != nil {
		return "", ErrNodeHostContextInvalid
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func sameHostSourceContext(expected, actual *HostSourceContext) bool {
	if expected == nil || actual == nil {
		return expected == nil && actual == nil
	}
	return *expected == *actual
}
