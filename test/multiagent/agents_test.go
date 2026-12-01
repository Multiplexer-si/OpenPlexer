package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/multiplexer-si/openplexer/test/internal/agentcli"
)

func TestAgentEnvironmentIsolatesCodexHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USER", "tester")
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "other-claude-home")
	t.Setenv("CODEX_HOME", "other-codex-home")
	t.Setenv("CODEX_API_KEY", "offline-placeholder")
	t.Setenv("UNRELATED_ENV", "do not inherit")
	r := run{dir: t.TempDir()}
	for _, name := range []string{"claude", "codex"} {
		p := r.newParticipant(name, name, "model", name, "")
		if err := p.prepare(); err != nil {
			t.Fatal(err)
		}
		want := []string{"HOME=" + home, "USER=tester", "PATH=/usr/bin:/bin", "SHELL=/bin/sh",
			"TMPDIR=" + os.Getenv("TMPDIR"), "OPENPLEXER_HOME=" + p.home}
		if name == "claude" {
			want = append(want, "CLAUDE_CODE_TMPDIR="+p.path("state"), "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1")
		} else {
			want = append(want, "CODEX_HOME="+p.path("state"))
		}
		if !slices.Equal(p.env, want) {
			t.Errorf("%s environment differs from the expected home and auth settings", name)
		}
	}
}

func TestPreflightRejectsMissingCodexAuth(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CODEX_API_KEY", "offline-placeholder")
	t.Setenv("PATH", home)
	for name, script := range map[string]string{
		"claude": "#!/bin/sh\nprintf '{\"loggedIn\":true}\\n'\n",
		"codex":  "#!/bin/sh\n: > \"$HOME/codex-started\"\nexit 99\n",
	} {
		if err := os.WriteFile(filepath.Join(home, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	r := run{hubURL: "https://worker.example"}
	t.Cleanup(func() {
		if r.dir != "" {
			os.RemoveAll(r.dir)
		}
	})
	err := r.prepare(t.Context(), newReport())
	if err == nil || !strings.Contains(err.Error(), "auth.json") {
		t.Errorf("want missing auth.json to fail preflight, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "codex-started")); !errors.Is(err, os.ErrNotExist) {
		t.Error("Codex started with missing auth.json")
	}
}

func TestMultiagentRemovesCodexAuthOnFailure(t *testing.T) {
	if os.Getenv("TEST_MULTIAGENT_EXIT") == "1" {
		os.Args = []string{"multiagent", "-hub-url", "https://worker.example", "-lead-token-file", "missing-lead"}
		os.Exit(mainExit())
	}
	for _, tc := range []struct {
		name, statusCommand, wantFailure string
	}{
		{"rejected login", "exit 9", "codex login status failed"},
		{"version setup failure", "exit 0", "exit status 7"},
		{"interrupted login", `kill -TERM "$PPID"; exec /bin/sleep 60`, "context canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			if err := os.MkdirAll(filepath.Join(home, "test", "multiagent"), 0o700); err != nil {
				t.Fatal(err)
			}
			writeFake(t, filepath.Join(home, "test", "multiagent", "README.md"), nil)
			writeFake(t, filepath.Join(home, "auth.json"), nil)
			for name, script := range map[string]string{
				"claude": "#!/bin/sh\nprintf '{\"loggedIn\":true}\\n'\n",
				"codex": `#!/bin/sh
set -eu
case "$*" in
  'login --help')
    test -L "$CODEX_HOME/auth.json"
    printf '%s\n' "$CODEX_HOME" > "$HOME/login-home"
    printf '  status  Show login status\n'
    ;;
  'login status') test -L "$CODEX_HOME/auth.json"; ` + tc.statusCommand + ` ;;
  '--version')
    IFS= read -r login < "$HOME/login-home"
    test "$CODEX_HOME" != "$login"
    test ! -e "$login/auth.json"
    test -d "$CODEX_HOME"
    test ! -e "$CODEX_HOME/auth.json"
    exit 7
    ;;
  *) exit 99 ;;
esac
`,
			} {
				if err := os.WriteFile(filepath.Join(home, name), []byte(script), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, self, "-test.run=^TestMultiagentRemovesCodexAuthOnFailure$")
			cmd.Dir = home
			cmd.Env = []string{"HOME=" + home, "TMPDIR=" + home, "PATH=" + home, "CODEX_HOME=" + home,
				"TEST_MULTIAGENT_EXIT=1"}
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(string(output), tc.wantFailure) {
				t.Fatalf("want controlled %s, got %v: %s", tc.name, err, output)
			}
			runs, err := filepath.Glob(filepath.Join(home, "openplexer-multiagent-*"))
			if err != nil || len(runs) != 1 {
				t.Fatalf("want one preserved run directory, got %v (%v)", runs, err)
			}
			if _, err := os.Lstat(filepath.Join(runs[0], "dev-b", "state", "auth.json")); !os.IsNotExist(err) {
				t.Errorf("saved login link remained after %s: %v", tc.name, err)
			}
			if _, err := os.Lstat(filepath.Join(runs[0], "dev-b", "signin")); !os.IsNotExist(err) {
				t.Errorf("sign-in home remained after %s: %v", tc.name, err)
			}
			if _, err := os.Stat(filepath.Join(home, "auth.json")); err != nil {
				t.Errorf("saved login was removed: %v", err)
			}
		})
	}
}

func TestCodexSessionRejectsExternalHooks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", home)
	writeFake(t, filepath.Join(home, "auth.json"), nil)
	r := run{dir: t.TempDir()}
	stub := filepath.Join(r.dir, "codex")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\n/bin/cat\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	p := r.newParticipant("codex", "codex", "model", "dev-b", stub)
	if err := p.prepare(); err != nil {
		t.Fatal(err)
	}
	hooks := filepath.Join(p.project, ".codex", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(hooks), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFake(t, hooks, []byte(`{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"true"}]}]}}`))
	const output = `{"type":"item.completed","item":{"id":"item_2","type":"error","message":"Could not load /Personal (work)/hooks.json."}}` + "\n"
	if err := r.runAgent(t.Context(), p, "deny", output); err == nil || !strings.Contains(err.Error(), "hooks.json") {
		t.Fatalf("expected a failure for external hooks, got %v", err)
	}
}

func TestMultiagentCodexSessionRequiresFreshHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", home)
	writeFake(t, filepath.Join(home, "auth.json"), nil)
	r := run{dir: t.TempDir()}
	stub := filepath.Join(r.dir, "codex")
	const script = `#!/bin/sh
: > "$HOME/codex-started"
test -L "$CODEX_HOME/auth.json"
`
	if err := os.WriteFile(stub, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	p := r.newParticipant("codex", "codex", "model", "dev-b", stub)
	if err := p.prepare(); err != nil {
		t.Fatal(err)
	}
	hooks := []byte(`{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"true"}]}]}}`)
	projectHooks := filepath.Join(p.project, ".codex", "hooks.json")
	if err := os.Mkdir(filepath.Dir(projectHooks), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFake(t, projectHooks, hooks)
	stale := p.path("state", "hooks.json")
	writeFake(t, stale, hooks)
	if err := r.runAgent(t.Context(), p, "dirty", "test"); err == nil || !strings.Contains(err.Error(), "must be empty") {
		t.Errorf("want a non-empty home error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "codex-started")); !errors.Is(err, os.ErrNotExist) {
		t.Error("Codex started with a non-empty session home")
	}
	if err := os.Remove(stale); err != nil {
		t.Fatal(err)
	}
	if err := r.runAgent(t.Context(), p, "clean", "test"); err != nil {
		t.Fatalf("clean Codex session: %v", err)
	}
}

func TestClaudeSessionPathsAreGuardedAndCleaned(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := run{dir: dir, session: agentcli.NewSessionID()}
	stub := filepath.Join(r.dir, "claude")
	const script = `#!/bin/sh
set -eu
slug=$(printf '%s' "$PWD" | tr -c 'A-Za-z0-9' '-')
mkdir -p "$HOME/.claude/projects/$slug" "$HOME/.claude/session-env/$3"
exit 3
`
	if err := os.WriteFile(stub, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	p := r.newParticipant("claude", "claude-code", "haiku", "dev-a", stub)
	if err := p.prepare(); err != nil {
		t.Fatal(err)
	}
	leftovers := agentcli.ClaudeLeftovers(filepath.Join(home, ".claude"), p.project, r.session)
	for _, path := range leftovers {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		sibling := filepath.Join(filepath.Dir(path), "existing")
		writeFake(t, sibling, []byte("keep"))
		err := r.runAgent(t.Context(), p, "claim", "test")
		if err == nil || !strings.Contains(err.Error(), path+" already exists") {
			t.Fatalf("run with existing path %s: %v", path, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	err = r.runAgent(t.Context(), p, "claim", "test")
	if err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("stub session: %v", err)
	}
	for _, path := range leftovers {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("session path %s after failure: %v", path, err)
		}
		sibling := filepath.Join(filepath.Dir(path), "existing")
		if data, err := os.ReadFile(sibling); err != nil || string(data) != "keep" {
			t.Fatalf("existing file %s changed: %q, %v", sibling, data, err)
		}
	}
}
