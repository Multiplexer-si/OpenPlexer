package hook

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"slices"
)

// PostToolTargets translates a confirmed post-tool result with the same target
// parser used by the portable pre-tool check.
func (a Agent) PostToolTargets(input []byte, call Call) []WriteTarget {
	if call.Event != postToolEvent || !slices.Contains(a.PostTools, call.Tool) || a.PostSuccess == nil || a.Tools[call.Tool] == nil {
		return nil
	}
	// These are the fields in the recorded Codex PostToolUse envelope.
	var fields struct {
		Session        string         `json:"session_id"`
		Turn           string         `json:"turn_id"`
		AgentID        string         `json:"agent_id"`
		AgentType      string         `json:"agent_type"`
		Transcript     string         `json:"transcript_path"`
		Cwd            string         `json:"cwd"`
		Event          string         `json:"hook_event_name"`
		Model          string         `json:"model"`
		PermissionMode string         `json:"permission_mode"`
		Tool           string         `json:"tool_name"`
		ToolID         string         `json:"tool_use_id"`
		ToolInput      jsontext.Value `json:"tool_input"`
		ToolResponse   jsontext.Value `json:"tool_response"`
	}
	if json.Unmarshal(input, &fields, json.RejectUnknownMembers(true)) != nil || !a.PostSuccess(call, fields.ToolResponse) {
		return nil
	}
	call.ProjectHome = true
	effect, err := a.Tools[call.Tool](call)
	if err != nil {
		return nil
	}
	return effect.Targets
}
