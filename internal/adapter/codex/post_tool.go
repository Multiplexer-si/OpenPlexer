package codex

import (
	json "encoding/json/v2"
	"regexp"
	"strings"

	"github.com/multiplexer-si/openplexer/internal/adapter/hook"
)

var patchSuccess = regexp.MustCompile(`^Exit code: 0\nWall time: [0-9]+(\.[0-9]+)? seconds\nOutput:\nSuccess\. Updated the following files:\n([AMD] [^\n\r]+\n)*[AMD] [^\n\r]+$`)

// Codex 0.169.0 exposes the successful apply_patch output as a string. The
// result includes an exit code and the patch summary. For a move the summary
// lists the destination, while the patch parser supplies both entry paths.
func postSuccess(call hook.Call, response []byte) bool {
	var result string
	if call.Tool != "apply_patch" || json.Unmarshal(response, &result) != nil {
		return false
	}
	return patchSuccess.MatchString(strings.TrimSuffix(result, "\n"))
}
