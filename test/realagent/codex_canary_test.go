package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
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

func TestCodexCanaryRequiresWorkingArms(t *testing.T) {
	testBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const thread = `printf '%s\n' '{"type":"thread.started","thread_id":"canary"}'` + "\n"
	const turn = `printf '%s\n' '{"type":"turn.started"}'` + "\n"
	const completed = `printf '%s\n' '{"type":"turn.completed"}'` + "\n"
	const failed = `printf '%s\n' '{"type":"turn.failed","error":{"message":"initialization failed"}}'` + "\n"
	const startupError = `printf '%s\n' '{"type":"error","message":"initialization failed"}'` + "\n"
	const providerFailure = `printf '%s\n' '{"type":"error","message":"Connection failed: error sending request"}' '{"type":"turn.failed","error":{"message":"Connection failed: error sending request"}}'` + "\n"
	const markers = "/usr/bin/touch session-start.marker user-prompt-submit.marker\n"
	const success = thread + turn + completed
	const unreachable = thread + turn + providerFailure + "exit 1\n"
	for _, tc := range []struct {
		name, control, isolated string
		wantExit                int
		wantIsolated            bool
	}{
		{"successful arms", markers + success, success, 0, true},
		{"unreachable provider", markers + unreachable, unreachable, 0, true},
		{"isolated failed turn", markers + success, thread + turn + failed + "exit 9\n", 1, true},
		{"isolated failed after progress", markers + success, thread + turn + failed + "exit 1\n", 1, true},
		{"isolated failed before progress", markers + success, failed + success, 1, true},
		{"isolated missing thread", markers + success, turn + completed, 1, true},
		{"isolated unexpected exit", markers + success, success + "exit 9\n", 1, true},
		{"isolated startup stderr", markers + success, "printf '%s\\n' 'Error: initialization failed' >&2\n" + unreachable, 1, true},
		{"control startup error", startupError + markers + success, success, 1, false},
		{"control without markers", success, success, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			attempt := filepath.Join(root, "isolated-attempt")
			stub := "#!/bin/sh\nif [ \"$CODEX_HOME\" = \"$HOME/.codex\" ]; then\n" + tc.control +
				"else\n/usr/bin/touch " + shellQuote(attempt) + "\n" + tc.isolated + "fi\n"
			if err := os.WriteFile(filepath.Join(root, "codex"), []byte(stub), 0o700); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), testBin, "-test.run=^TestCodexHookIsolationCanary$", "-test.v")
			cmd.Env = []string{"HOME=" + root, "TMPDIR=" + root, "PATH=" + root, "OPENPLEXER_CODEX_CANARY=1"}
			out, err := cmd.CombinedOutput()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.wantExit {
				t.Errorf("want canary exit %d, got %v\n%s", tc.wantExit, err, out)
			}
			_, err = os.Stat(attempt)
			if (tc.wantIsolated && err != nil) || (!tc.wantIsolated && !errors.Is(err, os.ErrNotExist)) {
				t.Errorf("want isolated arm attempted = %t, marker stat = %v", tc.wantIsolated, err)
			}
		})
	}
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
		"-c", "model_providers.canary.request_max_retries=0",
		"-c", "model_providers.canary.stream_max_retries=0",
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
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second
	stdout, runErr := cmd.Output()
	if ctx.Err() != nil || cmd.ProcessState == nil {
		t.Fatalf("Codex execution: %v (context: %v)", runErr, ctx.Err())
	}
	for line := range strings.Lines(stderr.String()) {
		line = strings.ToLower(strings.TrimSpace(line))
		if strings.HasPrefix(line, "error:") || strings.HasPrefix(line, "error ") || strings.HasPrefix(line, "failed to ") {
			t.Fatalf("Codex reported a startup error on stderr (exit: %v)", runErr)
		}
	}

	// The unreachable provider can fail only after Codex attempts the model request.
	const connectionFailure = "Connection failed: error sending request"
	var threadStarted, turnStarted bool
	var terminal string
	lines := bufio.NewScanner(bytes.NewReader(stdout))
	lines.Buffer(nil, 16<<20)
	for lines.Scan() {
		var event struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Error   struct {
				Message string `json:"message"`
			} `json:"error"`
			Item struct {
				Type string `json:"type"`
			} `json:"item"`
		}
		if jsonv2.Unmarshal(lines.Bytes(), &event) != nil || event.Type == "" {
			t.Fatalf("Codex produced an invalid JSON event (exit: %v)", runErr)
		}
		switch event.Type {
		case "thread.started":
			threadStarted = true
		case "turn.started":
			if !threadStarted {
				t.Fatalf("Codex started a turn before a thread (exit: %v)", runErr)
			}
			turnStarted = true
		case "error":
			if !turnStarted || !strings.HasPrefix(event.Message, connectionFailure) {
				t.Fatalf("Codex reported an unexpected error (turn started: %t, exit: %v)", turnStarted, runErr)
			}
		case "item.completed":
			if !turnStarted && event.Item.Type == "error" {
				t.Fatalf("Codex reported an error item before the turn (exit: %v)", runErr)
			}
		case "turn.failed", "turn.completed":
			if !turnStarted || terminal != "" || (event.Type == "turn.failed" && !strings.HasPrefix(event.Error.Message, connectionFailure)) {
				t.Fatalf("Codex reported an unexpected turn result (turn started: %t, exit: %v)", turnStarted, runErr)
			}
			terminal = event.Type
		}
	}
	if err := lines.Err(); err != nil {
		t.Fatalf("read Codex events: %v (exit: %v)", err, runErr)
	}
	var exitErr *exec.ExitError
	switch {
	case terminal == "turn.completed" && runErr == nil:
	case terminal == "turn.failed" && errors.As(runErr, &exitErr) && exitErr.ExitCode() == 1:
	default:
		t.Fatalf("Codex did not finish the probe as expected (thread started: %t, turn started: %t, result: %q, exit: %v)", threadStarted, turnStarted, terminal, runErr)
	}
}
