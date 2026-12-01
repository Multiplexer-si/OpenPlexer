package agentcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

func CheckSignIn(ctx context.Context, name, bin, dir string, env []string) error {
	switch name {
	case "claude":
	case "codex":
		return checkCodexSignIn(ctx, bin, dir, env)
	default:
		return fmt.Errorf("unknown agent %s", name)
	}
	cmd := exec.CommandContext(ctx, bin, "auth", "status")
	cmd.Dir, cmd.Env = dir, env
	out, runErr := cmd.Output()
	var status struct {
		LoggedIn bool `json:"loggedIn"`
	}
	err := errors.Join(runErr, json.Unmarshal(out, &status))
	if !status.LoggedIn && err == nil {
		err = errors.New("no sign-in reported")
	}
	if err != nil {
		return fmt.Errorf("claude auth status failed (%w). Run `claude auth login` in a plain terminal", errors.Join(err, ctx.Err()))
	}
	return nil
}

// CodexAuthPath returns the caller's saved login path.
func CodexAuthPath() (string, error) {
	userHome := os.Getenv("CODEX_HOME")
	if userHome == "" {
		var err error
		userHome, err = os.UserHomeDir()
		if err != nil {
			return "", err
		}
		userHome = filepath.Join(userHome, ".codex")
	}
	return filepath.Abs(filepath.Join(userHome, "auth.json"))
}

// LinkCodexAuth shares only saved login with a fresh run-local Codex home.
func LinkCodexAuth(home string) error {
	entries, err := os.ReadDir(home)
	if err != nil {
		return fmt.Errorf("read run-local Codex home: %w", err)
	}
	if len(entries) != 0 {
		return fmt.Errorf("run-local Codex home %s must be empty", home)
	}
	auth, err := CodexAuthPath()
	if err != nil {
		return err
	}
	info, err := os.Stat(auth)
	if err != nil {
		return fmt.Errorf("Codex saved sign-in: %w. Run `codex login` in a plain terminal", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("Codex saved sign-in: %s is not a regular file. Run `codex login` in a plain terminal", auth)
	}
	return os.Symlink(auth, filepath.Join(home, "auth.json"))
}

func checkCodexSignIn(ctx context.Context, bin, dir string, env []string) (checkErr error) {
	var home string
	for _, entry := range slices.Backward(env) {
		if value, ok := strings.CutPrefix(entry, "CODEX_HOME="); ok {
			home = value
			break
		}
	}
	if !filepath.IsAbs(home) {
		return errors.New("Codex sign-in check requires an absolute run-local CODEX_HOME")
	}
	if err := LinkCodexAuth(home); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, bin, "login", "--help")
	cmd.Dir, cmd.Env = dir, env
	help, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("codex login --help: %w", errors.Join(err, ctx.Err()))
	}
	for line := range strings.Lines(string(help)) {
		fields := strings.Fields(line)
		if len(fields) != 0 && fields[0] == "status" {
			statusHome, err := os.MkdirTemp(home, "status-")
			if err != nil {
				return err
			}
			defer func() { checkErr = errors.Join(checkErr, os.RemoveAll(statusHome)) }()
			if err := LinkCodexAuth(statusHome); err != nil {
				return err
			}
			cmd := exec.CommandContext(ctx, bin, "login", "status")
			cmd.Dir = dir
			cmd.Env = append(slices.Clone(env), "CODEX_HOME="+statusHome)
			// Keep login status output private. The exit code is enough.
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("codex login status failed (%w). Run `codex login` in a plain terminal", errors.Join(err, ctx.Err()))
			}
			return nil
		}
	}
	// Older versions have no status command. LinkCodexAuth checked the target.
	return nil
}
