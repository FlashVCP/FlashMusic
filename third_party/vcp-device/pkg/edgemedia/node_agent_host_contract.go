package edgemedia

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

const NodeAgentHostProtocolVersion = "node-agent.v1"

var ErrNodeAgentHostProtocolInvalid = errors.New("NODE_AGENT_PROTOCOL_INVALID")
var nodeAgentHostID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]{0,127}$`)

type NodeAgentHostCommand struct {
	ProtocolVersion string             `json:"protocolVersion"`
	ID              string             `json:"id"`
	Type            string             `json:"type"`
	HostLeaseID     string             `json:"hostLeaseId,omitempty"`
	HostContext     *HostSourceContext `json:"hostContext,omitempty"`
	Input           json.RawMessage    `json:"input,omitempty"`
}

func ParseNodeAgentHostCommand(raw []byte) (NodeAgentHostCommand, error) {
	if len(raw) == 0 || len(raw) > 64*1024 {
		return NodeAgentHostCommand{}, ErrNodeAgentHostProtocolInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var command NodeAgentHostCommand
	if err := decoder.Decode(&command); err != nil || command.ProtocolVersion != NodeAgentHostProtocolVersion || !nodeAgentHostID.MatchString(command.ID) {
		return NodeAgentHostCommand{}, ErrNodeAgentHostProtocolInvalid
	}
	if command.Type != "attach" && command.Type != "start" && command.Type != "stop" && command.Type != "revoke" && command.Type != "snapshot" && command.Type != "inspectEvidence" {
		return NodeAgentHostCommand{}, ErrNodeAgentHostProtocolInvalid
	}
	if command.HostContext == nil || ValidateHostSourceContext(*command.HostContext) != nil {
		return NodeAgentHostCommand{}, ErrNodeAgentHostProtocolInvalid
	}
	if (command.Type == "start" || command.Type == "stop" || command.Type == "revoke") && !nodeAgentHostID.MatchString(command.HostLeaseID) {
		return NodeAgentHostCommand{}, ErrNodeAgentHostProtocolInvalid
	}
	if containsForbiddenHostField(raw) {
		return NodeAgentHostCommand{}, ErrNodeAgentHostProtocolInvalid
	}
	return command, nil
}

func containsForbiddenHostField(raw []byte) bool {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return true
	}
	return forbiddenHostValue(value)
}

func forbiddenHostValue(value any) bool {
	forbidden := map[string]struct{}{"privatekey": {}, "access_token": {}, "accesstoken": {}, "receipt": {}, "bill": {}}
	switch item := value.(type) {
	case map[string]any:
		for key, child := range item {
			if _, exists := forbidden[strings.ToLower(strings.ReplaceAll(key, "-", ""))]; exists {
				return true
			}
			if forbiddenHostValue(child) {
				return true
			}
		}
	case []any:
		for _, child := range item {
			if forbiddenHostValue(child) {
				return true
			}
		}
	}
	return false
}
