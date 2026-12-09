package codex

import (
	"errors"

	"github.com/multiplexer-si/openplexer/internal/adapter/hook"
)

// Agent is Codex 0.167.1. A shell command reaches its hook as `Bash`, and a
// file edit as `apply_patch`. Codex has no option that blocks a call when the
// hook fails.
var Agent = hook.Agent{
	Name: "codex",
	Tools: hook.Tools{
		"Bash":        hook.ShellTool,
		"apply_patch": applyPatch,
	},
	PostTools:    []string{"apply_patch"},
	PostSuccess:  postSuccess,
	UserDirEnv:   "CODEX_HOME",
	ConfigDir:    ".codex",
	HookFile:     "hooks.json",
	GuardedFiles: []string{"hooks.json", "config.toml"},
	Timeout:      5,
	NextStep:     "Start codex and type /hooks to review and trust the hook. Codex skips a new or changed hook until you trust it, and runs the hooks of a project only in a trusted project.",
}

var errUnreadablePatch = errors.New("this apply_patch could not be checked: it is not a patch that the gate can read (*** Begin Patch, then Add, Update, or Delete File hunks, then *** End Patch)")

func applyPatch(call hook.Call) (hook.Effect, error) {
	text, err := call.Text("command")
	if err != nil {
		return hook.Effect{}, err
	}
	if call.ProjectHome {
		patch, ok := parsePatch(text)
		if !ok {
			return hook.Effect{}, errUnreadablePatch
		}
		return hook.Effect{Targets: patch.targets}, nil
	}
	paths, ok := ParsePatch(text)
	if !ok {
		return hook.Effect{}, errUnreadablePatch
	}
	return hook.Effect{Writes: paths}, nil
}
