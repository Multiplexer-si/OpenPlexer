package claudecode

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"path/filepath"

	"github.com/multiplexer-si/openplexer/internal/adapter/hook"
)

// Claude Code emits structured results for these tools. NotebookEdit can
// report an error within a structured result, while a failed file tool
// can arrive as plain text.
func postSuccess(call hook.Call, response []byte) bool {
	var result map[string]jsontext.Value
	if json.Unmarshal(response, &result) != nil || result == nil {
		return false
	}
	if _, failed := result["error"]; failed {
		return false
	}
	stringField := func(field string) string {
		var value string
		_ = json.Unmarshal(result[field], &value)
		return value
	}
	inputPath, outputPath := "file_path", "filePath"
	switch call.Tool {
	case "Write":
		switch stringField("type") {
		case "create", "update":
		default:
			return false
		}
	case "Edit":
		if !validEditPatch(result["structuredPatch"]) {
			return false
		}
	case "NotebookEdit":
		inputPath, outputPath = "notebook_path", "notebook_path"
		switch stringField("edit_mode") {
		case "insert", "replace", "delete":
		default:
			return false
		}
		if result["updated_file"].Kind() != '"' {
			return false
		}
	default:
		return false
	}
	before, err := call.Text(inputPath)
	after := stringField(outputPath)
	if err != nil || before == "" || after == "" {
		return false
	}
	// Accept an absolute result for a relative input. Avoid lexical cleaning,
	// which could equate different paths when a symlink precedes "..".
	absolute := func(path string) string {
		if filepath.IsAbs(path) {
			return path
		}
		return call.Cwd + string(filepath.Separator) + path
	}
	return absolute(before) == absolute(after)
}

func validEditPatch(raw jsontext.Value) bool {
	var hunks []struct {
		OldStart *int      `json:"oldStart"`
		OldLines *int      `json:"oldLines"`
		NewStart *int      `json:"newStart"`
		NewLines *int      `json:"newLines"`
		Lines    []*string `json:"lines"`
	}
	if json.Unmarshal(raw, &hunks, json.RejectUnknownMembers(true)) != nil || len(hunks) == 0 {
		return false
	}
	for _, hunk := range hunks {
		for _, number := range []*int{hunk.OldStart, hunk.OldLines, hunk.NewStart, hunk.NewLines} {
			if number == nil || *number < 0 {
				return false
			}
		}
		if len(hunk.Lines) == 0 {
			return false
		}
		for _, line := range hunk.Lines {
			if line == nil {
				return false
			}
		}
	}
	return true
}
