package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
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
		runCodexCanary(t, bin, home, callerCodex, project, tmp, markers)
		for event, marker := range markers {
			if err := os.Remove(marker); err != nil {
				t.Errorf("%s control marker: %v", event, err)
			}
		}
	}) {
		return
	}
	t.Run("run-local home", func(t *testing.T) {
		runCodexCanary(t, bin, home, state, project, tmp, nil)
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
	const reconnecting = `printf '%s\n' '{"type":"error","message":"Reconnecting... 1/5"}'` + "\n"
	const codexStartup = `/bin/cat <<'EVENTS'
{"type":"thread.started"}
{"type":"item.completed","item":{"type":"error","message":"` + "`--dangerously-bypass-hook-trust`" + ` is enabled. Enabled hooks may run without review for this invocation."}}
{"type":"item.completed","item":{"type":"error","message":"` + "`--dangerously-bypass-hook-trust`" + ` is enabled. Enabled hooks may run without review for this invocation."}}
{"type":"item.completed","item":{"type":"error","message":"Model metadata for ` + "`" + codexModel + "`" + ` not found. Defaulting to fallback metadata; this can degrade performance and cause issues."}}
{"type":"turn.started"}
{"type":"error","message":"Reconnecting... waiting for network (Connection failed: error sending request)"}
{"type":"error","message":"Reconnecting... waiting for network (Connection failed: error sending request)"}
EVENTS
`
	const unknownItem = "printf '%s\\n' '{\"type\":\"item.completed\",\"item\":{\"type\":\"error\",\"message\":\"Model metadata for `other-model` not found. Defaulting to fallback metadata; this can degrade performance and cause issues.\"}}'\n"
	const markers = "/usr/bin/touch session-start.marker user-prompt-submit.marker\n"
	const stayAlive = "exec /bin/sleep 60\n"
	const progress = thread + turn
	const control = progress + "/usr/bin/touch session-start.marker\n/bin/sleep 0.05\n/usr/bin/touch user-prompt-submit.marker\n" + stayAlive
	for _, tc := range []struct {
		name, control, isolated string
		wantExit                int
		wantIsolated            bool
	}{
		{"stops both arms at checkpoint", control, progress + reconnecting + stayAlive, 0, true},
		{"known startup error items", codexStartup + markers + stayAlive, codexStartup + stayAlive, 0, true},
		{"unknown startup error item", thread + unknownItem + turn + markers + stayAlive, progress + stayAlive, 1, false},
		{"control nonzero before checkpoint", thread + "exit 9\n", progress + stayAlive, 1, false},
		{"control deadline before checkpoint", markers + thread + stayAlive, progress + stayAlive, 1, false},
		{"control startup error", startupError + markers + progress + completed, progress + stayAlive, 1, false},
		{"control without markers", progress + completed, progress + stayAlive, 1, false},
		{"control exits before stop", markers + progress + completed, progress + stayAlive, 1, false},
		{"isolated failed after progress", control, progress + failed + "exit 1\n", 1, true},
		{"isolated failed before progress", control, failed + progress + completed, 1, true},
		{"isolated missing thread", control, turn + completed, 1, true},
		{"isolated unexpected exit", control, progress + completed + "exit 9\n", 1, true},
		{"isolated exits before stop", control, progress + completed, 1, true},
		{"isolated startup stderr", control, "printf '%s\\n' 'Error: initialization failed' >&2\n" + progress + stayAlive, 1, true},
		{"isolated hook fires during grace", control, progress + "/bin/sleep 0.05\n" + markers + stayAlive, 1, true},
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

func runCodexCanary(t *testing.T, bin, home, codexHome, project, tmp string, markers map[string]string) {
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
	cmd := exec.Command(bin, agentcli.CodexArgs(project, codexHome, codexModel, overrides)...)
	cmd.Dir = project
	cmd.Env = []string{"HOME=" + home, "CODEX_HOME=" + codexHome, "TMPDIR=" + tmp,
		"PATH=" + os.Getenv("PATH"), "SHELL=/bin/sh", "HTTP_PROXY=" + deadProvider,
		"HTTPS_PROXY=" + deadProvider, "ALL_PROXY=" + deadProvider, "NO_PROXY=127.0.0.1",
	}
	cmd.Stdin = strings.NewReader("Hook isolation canary.")
	stdout, output := io.Pipe()
	defer stdout.Close()
	defer output.Close()
	cmd.Stdout = output
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		t.Fatalf("start Codex: %v", err)
	}
	waited := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		output.Close()
		waited <- err
	}()
	progress := make(chan struct{})
	eventsDone := make(chan struct{})
	var eventErr error
	go func() {
		eventErr = scanCodexCanaryEvents(stdout, progress)
		close(eventsDone)
		// Keep draining stdout if the parser stopped on an error.
		io.Copy(io.Discard, stdout)
	}()

	checkpointErr := waitForCodexCanaryCheckpoint(ctx, progress, eventsDone, markers)
	killErr := cmd.Process.Kill()
	runErr := <-waited
	<-eventsDone
	if eventErr != nil {
		t.Fatal(eventErr)
	}
	for line := range strings.Lines(stderr.String()) {
		line = strings.ToLower(strings.TrimSpace(line))
		if strings.HasPrefix(line, "error:") || strings.HasPrefix(line, "error ") || strings.HasPrefix(line, "failed to ") {
			t.Fatalf("Codex reported a startup error on stderr (exit: %v)", runErr)
		}
	}
	if checkpointErr != nil {
		t.Fatalf("Codex did not reach the hook checkpoint: %v (exit: %v)", checkpointErr, runErr)
	}
	status, _ := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if killErr != nil || status.Signal() != syscall.SIGKILL {
		t.Fatalf("Codex exited without the canary stop (stop: %v, exit: %v)", killErr, runErr)
	}
}

func waitForCodexCanaryCheckpoint(ctx context.Context, progress, eventsDone <-chan struct{}, markers map[string]string) error {
	exited := errors.New("Codex output closed")
	select {
	case <-progress:
	case <-eventsDone:
		return exited
	case <-ctx.Done():
		return ctx.Err()
	}

	interval := 10 * time.Millisecond
	if markers == nil {
		interval = 500 * time.Millisecond
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			allPresent := true
			for event, marker := range markers {
				if _, err := os.Stat(marker); errors.Is(err, os.ErrNotExist) {
					allPresent = false
				} else if err != nil {
					return fmt.Errorf("%s control marker: %w", event, err)
				}
			}
			if allPresent {
				return ctx.Err()
			}
		case <-eventsDone:
			return exited
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func scanCodexCanaryEvents(stdout io.Reader, progress chan<- struct{}) error {
	const hookTrustNotice = "`--dangerously-bypass-hook-trust` is enabled. Enabled hooks may run without review for this invocation."
	const modelMetadataNotice = "Model metadata for `" + codexModel + "` not found. Defaulting to fallback metadata; this can degrade performance and cause issues."
	var threadStarted, turnStarted bool
	lines := bufio.NewScanner(stdout)
	lines.Buffer(nil, 16<<20)
	lines.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		// Stopping Codex can interrupt a final JSON line.
		if atEOF && bytes.IndexByte(data, '\n') < 0 {
			return len(data), nil, nil
		}
		return bufio.ScanLines(data, atEOF)
	})
	for lines.Scan() {
		var event struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Item    struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"item"`
		}
		if jsonv2.Unmarshal(lines.Bytes(), &event) != nil || event.Type == "" {
			return errors.New("Codex produced an invalid JSON event")
		}
		switch event.Type {
		case "thread.started":
			threadStarted = true
		case "turn.started":
			if !threadStarted {
				return errors.New("Codex started a turn before a thread")
			}
			if !turnStarted {
				turnStarted = true
				close(progress)
			}
		case "error":
			// The dead provider may report connection errors while Codex retries.
			if !turnStarted || (!strings.HasPrefix(event.Message, "Connection failed: error sending request") && !strings.HasPrefix(event.Message, "Reconnecting... ")) {
				return fmt.Errorf("Codex reported an unexpected error (turn started: %t)", turnStarted)
			}
		case "item.completed":
			if !turnStarted && event.Item.Type == "error" &&
				event.Item.Message != hookTrustNotice && event.Item.Message != modelMetadataNotice {
				return errors.New("Codex reported an error item before the turn")
			}
		case "turn.failed":
			return errors.New("Codex reported a failed turn")
		case "turn.completed":
			if !turnStarted {
				return errors.New("Codex completed a turn before it started")
			}
		}
	}
	if err := lines.Err(); err != nil {
		return fmt.Errorf("read Codex events: %w", err)
	}
	return nil
}
