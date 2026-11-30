package agentcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
)

func CheckSignIn(ctx context.Context, name, bin, dir string, env []string) error {
	switch name {
	case "claude":
	case "codex":
		// The isolated home has no saved login. Exec can use an API key
		// from the environment, which login status does not check.
		if env == nil {
			env = os.Environ()
		}
		for _, entry := range slices.Backward(env) {
			if value, ok := strings.CutPrefix(entry, "CODEX_API_KEY="); ok {
				if strings.TrimSpace(value) != "" {
					return nil
				}
				break
			}
		}
		return errors.New("set CODEX_API_KEY in the environment for the isolated Codex session")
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
