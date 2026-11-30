package agentcli

import (
	"bufio"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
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
		"-c", `shell_environment_policy.exclude=["CODEX_API_KEY"]`,
		"-c", `approval_policy="never"`,
		"-c", "sqlite_home=" + strconv.Quote(state),
		"-c", "log_dir=" + strconv.Quote(filepath.Join(state, "log")),
		"-C", project}
	return append(args, hooks...)
}

var hooksFile = regexp.MustCompile("(?:^|[[:space:]\"'`(])(~?/(?:[^\r\n]*?/)?hooks\\.json)(?:$|[[:space:]:,\"'`)\\]])")

// CheckCodexHookSources checks the JSON events that Codex emits for hook diagnostics.
func CheckCodexHookSources(output io.Reader, runDir string) error {
	lines := bufio.NewScanner(output)
	lines.Buffer(nil, 16<<20)
	for lines.Scan() {
		var event struct {
			Type string `json:"type"`
			Item struct {
				ID      string `json:"id"`
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"item"`
		}
		if jsonv2.Unmarshal(lines.Bytes(), &event, jsonv2.RejectUnknownMembers(true)) != nil ||
			event.Type != "item.completed" || event.Item.Type != "error" {
			continue
		}
		for _, match := range hooksFile.FindAllStringSubmatch(event.Item.Message, -1) {
			rel, err := filepath.Rel(runDir, match[1])
			if err != nil || !filepath.IsLocal(rel) {
				return errors.New("Codex reported a hooks.json outside the run directory")
			}
		}
	}
	if err := lines.Err(); err != nil {
		return fmt.Errorf("check Codex hook diagnostics: %w", err)
	}
	return nil
}
