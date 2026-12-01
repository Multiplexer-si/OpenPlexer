package agentcli

import (
	"bufio"
	"bytes"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io"
	"path/filepath"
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

// CheckCodexHookSources rejects mentions of hook or config files outside content events.
func CheckCodexHookSources(output io.Reader) error {
	lines := bufio.NewScanner(output)
	lines.Buffer(nil, 16<<20)
	for lines.Scan() {
		line := lines.Bytes()
		var name string
		switch {
		case bytes.Contains(line, []byte("hooks.json")):
			name = "hooks.json"
		case bytes.Contains(line, []byte("config.toml")):
			name = "config.toml"
		default:
			continue
		}
		var event struct {
			Type string `json:"type"`
			Item struct {
				Type string `json:"type"`
			} `json:"item"`
		}
		if jsonv2.Unmarshal(line, &event) == nil && strings.HasPrefix(event.Type, "item.") {
			switch event.Item.Type {
			case "agent_message", "command_execution":
				continue
			}
		}
		return fmt.Errorf("Codex output mentioned %s", name)
	}
	if err := lines.Err(); err != nil {
		return fmt.Errorf("check Codex hook diagnostics: %w", err)
	}
	return nil
}
