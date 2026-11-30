package agentcli

import (
	"bufio"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io"
	"os"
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

const pathPart = "[^/[:space:]\"'`<>\\[\\]{}(),;:=!?|]+"
const configName = "(?:hooks\\.json|config\\.toml)"

var codexConfigPath = regexp.MustCompile("[\"'`]((?:~?/|\\.\\.?/)(?:[^\"'`\r\n]*/)?" + configName + ")[\"'`]|" +
	"(?:^|[[:space:]\"'`<>\\[({,;:=!?|])" +
	"((?:~?/|" + pathPart + "/)(?:" + pathPart + "(?:[ \t]+" + pathPart + ")*/)*" + configName + ")")

// CheckCodexHookSources checks the JSON events that Codex emits for hook diagnostics.
func CheckCodexHookSources(output io.Reader, runDir, project string) error {
	lines := bufio.NewScanner(output)
	lines.Buffer(nil, 16<<20)
	for lines.Scan() {
		message := codexDiagnostic(lines.Bytes())
		for _, match := range codexConfigPath.FindAllStringSubmatchIndex(message, -1) {
			var path string
			if match[2] >= 0 {
				path = message[match[2]:match[3]]
			} else {
				path = message[match[4]:match[5]]
				end := strings.TrimLeft(message[match[5]:], ".")
				if end != "" && !strings.ContainsRune(" \t\r\n\"'`<>[]{}(),;:=!?|", rune(end[0])) {
					continue
				}
			}
			switch {
			case strings.HasPrefix(path, "~/"):
				home, err := os.UserHomeDir()
				if err != nil {
					return err
				}
				path = filepath.Join(home, path[2:])
			case !filepath.IsAbs(path):
				path = filepath.Join(project, path)
			}
			rel, err := filepath.Rel(runDir, path)
			if err != nil || !filepath.IsLocal(rel) {
				return fmt.Errorf("Codex reported a %s outside the run directory", filepath.Base(path))
			}
		}
	}
	if err := lines.Err(); err != nil {
		return fmt.Errorf("check Codex hook diagnostics: %w", err)
	}
	return nil
}

func codexDiagnostic(line []byte) string {
	strict := jsonv2.RejectUnknownMembers(true)
	var event struct {
		Type    string         `json:"type"`
		Message jsontext.Value `json:"message"`
		Item    jsontext.Value `json:"item"`
		Error   jsontext.Value `json:"error"`
	}
	if jsonv2.Unmarshal(line, &event, strict) != nil {
		return ""
	}
	switch event.Type {
	case "error", "warning":
		var message string
		if event.Item == nil && event.Error == nil && jsonv2.Unmarshal(event.Message, &message, strict) == nil {
			return message
		}
	case "item.started", "item.updated", "item.completed":
		var item struct {
			ID      string `json:"id"`
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		if event.Message == nil && event.Error == nil && jsonv2.Unmarshal(event.Item, &item, strict) == nil &&
			(item.Type == "error" || item.Type == "warning") {
			return item.Message
		}
	case "turn.failed":
		var failure struct {
			Message string `json:"message"`
		}
		if event.Item == nil && event.Message == nil && jsonv2.Unmarshal(event.Error, &failure, strict) == nil {
			return failure.Message
		}
	}
	return ""
}
