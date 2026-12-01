package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/multiplexer-si/openplexer/test/internal/agentcli"
)

func TestCodexHookIsolationCanary(t *testing.T) {
	if os.Getenv("OPENPLEXER_CODEX_CANARY") != "1" {
		t.Skip("set OPENPLEXER_CODEX_CANARY=1 to run the Codex hook canary")
	}
	bin, err := exec.LookPath("codex")
	if err != nil {
		t.Skip("codex is not on PATH")
	}

	root := t.TempDir()
	home := filepath.Join(root, "caller")
	callerCodex := filepath.Join(home, ".codex")
	state := filepath.Join(root, "state")
	project := filepath.Join(root, "project")
	tmp := filepath.Join(root, "tmp")
	for _, dir := range []string{callerCodex, state, project, tmp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	type hookGroup struct {
		Hooks []map[string]string `json:"hooks"`
	}
	markers := map[string]string{
		"SessionStart":     filepath.Join(project, "session-start.marker"),
		"UserPromptSubmit": filepath.Join(project, "user-prompt-submit.marker"),
	}
	hooks := make(map[string][]hookGroup)
	for event, marker := range markers {
		hooks[event] = []hookGroup{{Hooks: []map[string]string{{
			"type": "command", "command": "/usr/bin/touch " + shellQuote(marker),
		}}}}
	}
	data, err := json.Marshal(map[string]any{"hooks": hooks})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(callerCodex, "hooks.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}

	if !t.Run("caller home", func(t *testing.T) {
		runCodexCanary(t, bin, home, callerCodex, project, tmp)
		for event, marker := range markers {
			if err := os.Remove(marker); err != nil {
				t.Errorf("%s control marker: %v", event, err)
			}
		}
	}) {
		return
	}
	t.Run("run-local home", func(t *testing.T) {
		runCodexCanary(t, bin, home, state, project, tmp)
		for event, marker := range markers {
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s marker in isolated run: %v", event, err)
			}
		}
	})
}

func runCodexCanary(t *testing.T, bin, home, codexHome, project, tmp string) {
	t.Helper()
	const deadProvider = "http://127.0.0.1:1"
	overrides := []string{
		"-c", `cli_auth_credentials_store="file"`,
		"-c", `model_provider="canary"`,
		"-c", `model_providers.canary.name="canary"`,
		"-c", `model_providers.canary.base_url="` + deadProvider + `"`,
		"-c", `model_providers.canary.wire_api="responses"`,
		"-c", "model_providers.canary.requires_openai_auth=false",
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, agentcli.CodexArgs(project, codexHome, codexModel, overrides)...)
	cmd.Dir = project
	cmd.Env = []string{"HOME=" + home, "CODEX_HOME=" + codexHome, "TMPDIR=" + tmp,
		"PATH=" + os.Getenv("PATH"), "SHELL=/bin/sh", "HTTP_PROXY=" + deadProvider,
		"HTTPS_PROXY=" + deadProvider, "ALL_PROXY=" + deadProvider, "NO_PROXY=127.0.0.1",
	}
	cmd.Stdin = strings.NewReader("Hook isolation canary.")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := context.AfterFunc(ctx, func() { stdout.Close() })
	defer stop()
	started, sawNext := false, false
	lines := bufio.NewScanner(stdout)
	for lines.Scan() {
		var event struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(lines.Bytes(), &event) != nil || event.Type == "" {
			continue
		}
		if started {
			sawNext = true
			break
		}
		started = event.Type == "turn.started"
	}
	cancel()
	waitErr := cmd.Wait()
	if !sawNext {
		t.Fatalf("Codex produced no event after turn.started (started=%t, scan=%v, exit=%v)", started, lines.Err(), waitErr)
	}
}
