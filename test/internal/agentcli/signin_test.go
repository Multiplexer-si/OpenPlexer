package agentcli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexSignInUsesEnvironment(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("CODEX_API_KEY", "")
	missing := filepath.Join(dir, "no-codex-binary")
	if err := CheckSignIn(t.Context(), "codex", missing, dir, nil); err == nil || !strings.Contains(err.Error(), "set CODEX_API_KEY") {
		t.Error("expected an instruction to set CODEX_API_KEY when it is empty")
	}
	t.Setenv("CODEX_API_KEY", "offline-placeholder")
	if err := CheckSignIn(t.Context(), "codex", missing, dir, nil); err != nil {
		t.Error("expected Codex to accept environment auth without invoking login status")
	}
}
