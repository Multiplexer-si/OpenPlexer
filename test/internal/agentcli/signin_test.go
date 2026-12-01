package agentcli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexSignInUsesSavedLogin(t *testing.T) {
	for _, tc := range []struct {
		name, help, status string
		customHome         bool
		wantError          string
	}{
		{name: "default home", help: "  status  Show login status", status: "0"},
		{name: "custom home", help: "  status  Show login status", status: "0", customHome: true},
		{name: "older CLI", help: "  help  Print this message", status: "99"},
		{name: "logged out", help: "  status  Show login status", status: "1", wantError: "codex login status"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, state := t.TempDir(), t.TempDir()
			t.Setenv("HOME", root)
			t.Setenv("CODEX_HOME", "")
			t.Setenv("CODEX_API_KEY", "")
			userHome := filepath.Join(root, ".codex")
			if tc.customHome {
				userHome = filepath.Join(root, "custom")
				t.Setenv("CODEX_HOME", userHome)
			}
			if err := os.Mkdir(userHome, 0o700); err != nil {
				t.Fatal(err)
			}
			auth := filepath.Join(userHome, "auth.json")
			// A metadata-only fixture. Neither the harness nor the CLI stub reads it.
			if err := os.WriteFile(auth, nil, 0); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"hooks.json", "config.toml", "profile.toml"} {
				if err := os.WriteFile(filepath.Join(userHome, name), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Mkdir(filepath.Join(userHome, "profiles"), 0o700); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(root, "login-status-ran")
			bin := filepath.Join(root, "codex")
			script := `#!/bin/sh
set -eu
[ -L "$CODEX_HOME/auth.json" ]
[ ! -e "$CODEX_HOME/hooks.json" ]
case "$*" in
  'login --help')
    [ "$CODEX_HOME" = "$EXPECTED_HOME" ]
    : > "$CODEX_HOME/config.toml"
    printf 'Commands:\n%s\n' "$LOGIN_HELP"
    ;;
  'login status')
    [ "$CODEX_HOME" != "$EXPECTED_HOME" ]
    [ ! -e "$CODEX_HOME/config.toml" ]
    : > "$STATUS_MARKER"
    exit "$LOGIN_STATUS"
    ;;
  *) exit 99 ;;
esac
`
			if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			env := []string{"CODEX_HOME=" + state, "EXPECTED_HOME=" + state, "STATUS_MARKER=" + marker,
				"LOGIN_HELP=" + tc.help, "LOGIN_STATUS=" + tc.status}
			err := CheckSignIn(t.Context(), "codex", bin, root, env)
			if tc.wantError == "" {
				if err != nil {
					t.Fatalf("saved login rejected: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("want %q, got %v", tc.wantError, err)
			}
			_, err = os.Stat(marker)
			if tc.name == "older CLI" {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatal("older CLI must skip login status")
				}
			} else if err != nil {
				t.Fatal("login status did not run")
			}
			entries, err := os.ReadDir(state)
			if err != nil || len(entries) != 2 || entries[0].Name() != "auth.json" || entries[1].Name() != "config.toml" {
				t.Fatalf("want only the help command's files in its home, got %v (%v)", entries, err)
			}
			if target, err := os.Readlink(filepath.Join(state, "auth.json")); err != nil || target != auth {
				t.Fatalf("want a symlink to the user's auth.json, got %q (%v)", target, err)
			}
		})
	}
}

func TestLinkCodexAuthRequiresEmptyHome(t *testing.T) {
	caller, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", caller)
	t.Setenv("CODEX_HOME", caller)
	if err := os.WriteFile(filepath.Join(caller, "auth.json"), nil, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "hooks.json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := LinkCodexAuth(home); err == nil || !strings.Contains(err.Error(), "must be empty") {
		t.Errorf("want a non-empty home error, got %v", err)
	}
	if _, err := os.Lstat(filepath.Join(home, "auth.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("auth link in non-empty home: %v", err)
	}
}

func TestCodexSignInRejectsMissingOrNonregularAuth(t *testing.T) {
	for _, kind := range []string{"missing", "directory", "symlink to directory", "dangling symlink"} {
		t.Run(kind, func(t *testing.T) {
			root, state := t.TempDir(), t.TempDir()
			t.Setenv("HOME", root)
			t.Setenv("CODEX_HOME", root)
			auth := filepath.Join(root, "auth.json")
			switch kind {
			case "directory":
				if err := os.Mkdir(auth, 0o700); err != nil {
					t.Fatal(err)
				}
			case "symlink to directory":
				if err := os.Symlink(root, auth); err != nil {
					t.Fatal(err)
				}
			case "dangling symlink":
				if err := os.Symlink(filepath.Join(root, "absent"), auth); err != nil {
					t.Fatal(err)
				}
			}
			bin := filepath.Join(root, "no-codex-binary")
			env := []string{"CODEX_HOME=" + state, "CODEX_API_KEY=offline-placeholder"}
			err := CheckSignIn(t.Context(), "codex", bin, root, env)
			if err == nil || !strings.Contains(err.Error(), "auth.json") || !strings.Contains(err.Error(), "codex login") {
				t.Fatalf("want an instruction to sign in when auth.json is %s, got %v", kind, err)
			}
			if _, err := os.Lstat(filepath.Join(state, "auth.json")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("preflight created a link for an unusable auth file")
			}
		})
	}
}
