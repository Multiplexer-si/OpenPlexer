package agentcli

import (
	"bufio"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

func CodexArgs(project, state, model string, hooks []string) []string {
	args := []string{"exec", "--json", "--ephemeral", "--skip-git-repo-check",
		"--ignore-user-config", "--ignore-rules", "--dangerously-bypass-hook-trust",
		"--disable", "plugins", "--disable", "remote_plugin", "--disable", "apps", "--disable", "shell_snapshot",
		"-m", model, "-c", `model_reasoning_effort="low"`,
		"-s", "workspace-write",
		"-c", "sandbox_workspace_write.network_access=false",
		"-c", "sandbox_workspace_write.exclude_tmpdir_env_var=true",
		"-c", "sandbox_workspace_write.exclude_slash_tmp=true",
		"-c", `approval_policy="never"`,
		"-c", "sqlite_home=" + strconv.Quote(state),
		"-c", "log_dir=" + strconv.Quote(filepath.Join(state, "log")),
		"-C", project}
	return append(args, hooks...)
}

// Ignore numeric values without converting them to float64.
var ignoreCodexJSONNumbers = jsonv2.WithUnmarshalers(jsonv2.UnmarshalFromFunc(func(dec *jsontext.Decoder, _ *float64) error {
	_, err := dec.ReadToken()
	return err
}))

var codexASCIIEscape = regexp.MustCompile(`\\u00[0-7][0-9a-fA-F]`)

// CheckCodexHookSources rejects mentions of hook or config files outside content items.
func CheckCodexHookSources(output io.Reader) error {
	lines := bufio.NewScanner(output)
	lines.Buffer(nil, 16<<20)
	for lines.Scan() {
		line := lines.Bytes()
		var value any
		if err := jsonv2.Unmarshal(line, &value, ignoreCodexJSONNumbers); err != nil {
			if errors.Is(err, jsontext.ErrDuplicateName) {
				return errors.New("check Codex hook diagnostics: duplicate JSON member")
			}
			// Plain diagnostics can include escaped JSON fragments. Check both spellings.
			raw := string(line)
			decoded := codexASCIIEscape.ReplaceAllStringFunc(raw, func(escape string) string {
				code, _ := strconv.ParseUint(escape[4:], 16, 8)
				return string(rune(code))
			})
			value = []any{raw, decoded}
		} else if event, ok := value.(map[string]any); ok {
			switch event["type"] {
			case "item.started", "item.updated", "item.completed":
				item, _ := event["item"].(map[string]any)
				switch item["type"] {
				case "agent_message", "command_execution":
					delete(event, "item")
				}
			}
		}
		for _, name := range []string{"hooks.json", "config.toml"} {
			if codexOutputMentions(value, name) {
				return fmt.Errorf("Codex output mentioned %s", name)
			}
		}
	}
	if err := lines.Err(); err != nil {
		return fmt.Errorf("check Codex hook diagnostics: %w", err)
	}
	return nil
}

func codexOutputMentions(value any, name string) bool {
	switch value := value.(type) {
	case string:
		return strings.Contains(value, name)
	case []any:
		for _, child := range value {
			if codexOutputMentions(child, name) {
				return true
			}
		}
	case map[string]any:
		for key, child := range value {
			if strings.Contains(key, name) || codexOutputMentions(child, name) {
				return true
			}
		}
	}
	return false
}
