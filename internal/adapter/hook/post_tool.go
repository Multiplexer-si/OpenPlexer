package hook

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
)

// PostToolTargets translates a confirmed post-tool result with the same target
// parser used by the portable pre-tool check.
func (a Agent) PostToolTargets(input []byte, call Call) []WriteTarget {
	if call.Event != postToolEvent || a.PostSuccess == nil || a.Tools[call.Tool] == nil {
		return nil
	}
	var fields map[string]jsontext.Value
	if json.Unmarshal(input, &fields) != nil || !a.PostSuccess(call, fields["tool_response"]) {
		return nil
	}
	call.ProjectHome = true
	effect, err := a.Tools[call.Tool](call)
	if err != nil {
		return nil
	}
	return effect.Targets
}
