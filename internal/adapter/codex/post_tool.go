package codex

import (
	json "encoding/json/v2"
	"regexp"
	"slices"
	"strings"

	"github.com/multiplexer-si/openplexer/internal/adapter/hook"
)

var patchSuccess = regexp.MustCompile(`^Exit code: 0\nWall time: [0-9]+(\.[0-9]+)? seconds\nOutput:\nSuccess\. Updated the following files:\n`)

// Codex 0.169.0 exposes the successful apply_patch output as a string. The
// result includes an exit code and the patch summary. For a move the summary
// lists the destination, while the patch parser supplies both entry paths.
func postSuccess(call hook.Call, response []byte) bool {
	var result string
	if call.Tool != "apply_patch" || len(call.Input) != 1 || json.Unmarshal(response, &result) != nil {
		return false
	}
	header := patchSuccess.FindStringIndex(result)
	if header == nil {
		return false
	}
	text, err := call.Text("command")
	if err != nil {
		return false
	}
	patch, ok := parsePatch(text)
	if !ok || patch.explicitEnvironment || patch.ambiguousPath {
		return false
	}
	summary := strings.Split(strings.TrimSuffix(result[header[1]:], "\n"), "\n")
	slices.Sort(summary)
	slices.Sort(patch.summary)
	return slices.Equal(summary, patch.summary)
}
