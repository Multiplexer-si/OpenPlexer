package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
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
	emit := func(event string) string { return "printf '%s\\n' " + shellQuote(event) + "\n" }
	errorItem := func(eventType, id, message string) string {
		return emit(fmt.Sprintf(`{"type":%q,"item":{"id":%q,"type":"error","message":%q}}`, eventType, id, message))
	}
	const hookNotice = "`--dangerously-bypass-hook-trust` is enabled. Enabled hooks may run without review for this invocation."
	const modelNotice = "Model metadata for `gpt-6-luna` not found. Defaulting to fallback metadata; this can degrade performance and cause issues."
	const initFailure = "Failed to initialize hook processing."
	thread := emit(`{"type":"thread.started","thread_id":"canary"}`)
	turn := emit(`{"type":"turn.started"}`)
	failed := emit(`{"type":"turn.failed","error":{"message":"initialization failed"}}`)
	startupError := emit(`{"type":"error","message":"initialization failed"}`)
	const retryMessage = "Reconnecting... waiting for network (Connection failed: error sending request)"
	reconnecting := emit(fmt.Sprintf(`{"type":"error","message":%q}`, retryMessage))
	hook0 := errorItem("item.completed", "item_0", hookNotice)
	hook1 := errorItem("item.completed", "item_1", hookNotice)
	model := errorItem("item.completed", "item_2", modelNotice)
	notices := hook0 + hook1 + model
	progress := thread + notices + turn
	// Codex 0.172.0 with the canary's unreachable provider.
	codexStartup := progress + reconnecting + reconnecting
	const markers = "/usr/bin/touch session-start.marker user-prompt-submit.marker\n"
	const stayAlive = "exec /bin/sleep 60\n"
	control := progress + "/usr/bin/touch session-start.marker\n/bin/sleep 0.05\n/usr/bin/touch user-prompt-submit.marker\n" + stayAlive
	for _, tc := range []struct {
		name, control, isolated string
		wantExit                int
		wantIsolated            bool
	}{
		{"stops both arms at checkpoint", control, progress + reconnecting + stayAlive, 0, true},
		{"known startup error items", codexStartup + markers + stayAlive, codexStartup + stayAlive, 0, true},
		{"wrong model notice", thread + hook0 + hook1 + errorItem("item.completed", "item_2", strings.Replace(modelNotice, codexModel, "other-model", 1)) + turn + markers + stayAlive, progress + stayAlive, 1, false},
		{"isolated item.started error", control, thread + errorItem("item.started", "item_0", initFailure) + notices + turn + stayAlive, 1, true},
		{"isolated item.updated error", control, thread + errorItem("item.updated", "item_0", initFailure) + notices + turn + stayAlive, 1, true},
		{"isolated unknown item event", control, thread + errorItem("item.warning", "item_0", initFailure) + notices + turn + stayAlive, 1, true},
		{"isolated unknown non-item event", control, thread + emit(`{"type":"service.notice","details":[{"item":{"type":"error"}}]}`) + notices + turn + stayAlive, 1, true},
		{"isolated pre-turn command", control, thread + emit(`{"type":"item.completed","item":{"type":"command_execution"}}`) + notices + turn + stayAlive, 1, true},
		{"isolated error on turn start", control, thread + notices + emit(`{"type":"turn.started","item":{"type":"error","message":"failure"}}`) + stayAlive, 1, true},
		{"isolated error on retry", control, progress + emit(fmt.Sprintf(`{"type":"error","message":%q,"item":{"type":"error","message":"failure"}}`, retryMessage)) + stayAlive, 1, true},
		{"isolated nested error on thread start", control, emit(`{"type":"thread.started","extra":[{"it\u0065m":{"type":"error"}}]}`) + notices + turn + stayAlive, 1, true},
		{"isolated unexpected notice member", control, thread + emit(fmt.Sprintf(`{"type":"item.completed","item":{"type":"error","message":%q,"extra":[{"item":{"type":"error"}}]}}`, hookNotice)) + hook1 + model + turn + stayAlive, 1, true},
		{"isolated malformed final write", control, progress + `printf '%s' '{!}'` + "\n" + stayAlive, 1, true},
		{"isolated duplicate event type", control, thread + notices + emit(`{"type":"error","type":"turn.started"}`) + stayAlive, 1, true},
		{"isolated wrong case member", control, thread + notices + emit(`{"type":"turn.started","Item":{"type":"error"}}`) + stayAlive, 1, true},
		{"isolated unexpected turn completion", control, progress + emit(`{"type":"turn.completed"}`) + stayAlive, 1, true},
		{"isolated late hook notice", control, progress + hook0 + stayAlive, 1, true},
		{"isolated late model notice", control, progress + model + stayAlive, 1, true},
		{"isolated late error without newline", control, progress + `printf '%s' '{"type":"item.completed","item":{"type":"error","message":"failure"}}'` + "\n" + stayAlive, 1, true},
		{"isolated partial final write", control, progress + `printf '%s' '{"typ'` + "\n" + stayAlive, 0, true},
		{"isolated missing notice", control, thread + hook0 + model + turn + stayAlive, 1, true},
		{"isolated reordered notices", control, thread + model + hook0 + hook1 + turn + stayAlive, 1, true},
		{"isolated extra hook notice", control, thread + notices + hook0 + turn + stayAlive, 1, true},
		{"isolated extra unrelated notice", control, thread + notices + errorItem("item.completed", "item_3", initFailure) + turn + stayAlive, 1, true},
		{"isolated prefixed model notice", control, thread + hook0 + hook1 + errorItem("item.completed", "item_2", "unexpected "+modelNotice) + turn + stayAlive, 1, true},
		{"isolated suffixed hook notice", control, thread + errorItem("item.completed", "item_0", hookNotice+" unexpected") + hook1 + model + turn + stayAlive, 1, true},
		{"isolated pre-turn top-level error", control, thread + notices + reconnecting + turn + stayAlive, 1, true},
		{"control nonzero before checkpoint", thread + "exit 9\n", progress + stayAlive, 1, false},
		{"control deadline before checkpoint", markers + thread + stayAlive, progress + stayAlive, 1, false},
		{"control startup error", startupError + markers + progress, progress + stayAlive, 1, false},
		{"control without markers", progress, progress + stayAlive, 1, false},
		{"control exits before stop", markers + progress, progress + stayAlive, 1, false},
		{"isolated failed after progress", control, progress + failed + "exit 1\n", 1, true},
		{"isolated failed before progress", control, failed + progress, 1, true},
		{"isolated missing thread", control, turn, 1, true},
		{"isolated unexpected exit", control, progress + "exit 9\n", 1, true},
		{"isolated exits before stop", control, progress, 1, true},
		{"isolated self SIGTERM", control, progress + "kill -TERM $$\n", 1, true},
		{"isolated self SIGKILL", control, progress + "kill -KILL $$\n", 1, true},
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
	notices := [...]string{hookTrustNotice, hookTrustNotice, modelMetadataNotice}
	lines := bufio.NewScanner(stdout)
	lines.Buffer(nil, 16<<20)
	lines.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		// Stopping Codex can interrupt a final JSON line.
		if atEOF && bytes.IndexByte(data, '\n') < 0 {
			if _, err := jsontext.NewDecoder(bytes.NewReader(data)).ReadValue(); errors.Is(err, io.ErrUnexpectedEOF) {
				return len(data), nil, nil
			}
		}
		return bufio.ScanLines(data, atEOF)
	})
	decode := func(event any) bool {
		return jsonv2.Unmarshal(lines.Bytes(), event, jsonv2.RejectUnknownMembers(true)) == nil
	}
	for index := 0; lines.Scan(); index++ {
		switch {
		case index == 0:
			var event struct {
				Type     string `json:"type"`
				ThreadID string `json:"thread_id"`
			}
			if !decode(&event) || event.Type != "thread.started" {
				return errors.New("expected Codex thread start")
			}
		case index <= len(notices):
			var event struct {
				Type string `json:"type"`
				Item struct {
					ID      string `json:"id"`
					Type    string `json:"type"`
					Message string `json:"message"`
				} `json:"item"`
			}
			expected := notices[index-1]
			if !decode(&event) || event.Type != "item.completed" || event.Item.Type != "error" || event.Item.Message != expected {
				return fmt.Errorf("expected Codex startup notice %d", index)
			}
		case index == len(notices)+1:
			var event struct {
				Type string `json:"type"`
			}
			if !decode(&event) || event.Type != "turn.started" {
				return errors.New("expected Codex turn start")
			}
			close(progress)
		default:
			var event struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			}
			if !decode(&event) || event.Type != "error" || !strings.HasPrefix(event.Message, "Reconnecting... ") {
				return errors.New("expected Codex reconnect error")
			}
		}
	}
	if err := lines.Err(); err != nil {
		return fmt.Errorf("read Codex events: %w", err)
	}
	return nil
}
