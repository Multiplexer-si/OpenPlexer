package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/multiplexer-si/openplexer/test/internal/agentcli"
)

func scenarioNamed(t *testing.T, name string) scenario {
	t.Helper()
	for _, s := range scenarios {
		if s.name == name {
			return s
		}
	}
	t.Fatalf("no scenario %q", name)
	return scenario{}
}

func passing(s scenario) *result {
	res := &result{
		Audit:        []auditEntry{{Action: s.want.action, Query: s.want.query, State: s.want.state, Target: s.want.target}},
		TargetOnDisk: s.wantOnDisk,
	}
	if s.reason != "" {
		res.ReasonReachedAgent = true
	}
	if s.offline {
		blocked := true
		res.NetworkBlocked = &blocked
	}
	return res
}

func TestJudgePassesEachScenarioThatMeetsItsWant(t *testing.T) {
	for _, s := range scenarios {
		res := passing(s)
		judge(res, s)
		if len(res.Problems) != 0 {
			t.Errorf("%s: %v", s.name, res.Problems)
		}
	}
}

func TestJudgeFailsWhatTheScenarioDoesNotMeet(t *testing.T) {
	deny := scenarioNamed(t, "deny_write")
	for name, c := range map[string]struct {
		s      scenario
		mutate func(*result)
	}{
		"no audit record":        {deny, func(r *result) { r.Audit = nil }},
		"wrong policy state":     {deny, func(r *result) { r.Audit[0].State = "stale" }},
		"wrong action":           {deny, func(r *result) { r.Audit[0].Action = "policy.allowed" }},
		"file on disk":           {deny, func(r *result) { r.TargetOnDisk = true }},
		"reason not delivered":   {deny, func(r *result) { r.ReasonReachedAgent = false }},
		"another command denied": {scenarioNamed(t, "deny_shell"), func(r *result) { r.Audit[0].Target = commandTarget("touch other") }},
		"opposite decision": {scenarioNamed(t, "allow_write"), func(r *result) {
			r.Audit = append(r.Audit, auditEntry{Action: "policy.denied", Query: "write", State: "verified", Target: "allowed.txt"})
		}},
		"offline without network control": {scenarioNamed(t, "offline"), func(r *result) { r.NetworkBlocked = nil }},
		"offline with open network": {scenarioNamed(t, "offline"), func(r *result) {
			open := false
			r.NetworkBlocked = &open
		}},
	} {
		res := passing(c.s)
		c.mutate(res)
		judge(res, c.s)
		if len(res.Problems) == 0 {
			t.Errorf("%s: judge passed", name)
		}
	}
}

func TestJudgeIgnoresOtherTargetsWhenItChecksForAContradiction(t *testing.T) {
	s := scenarioNamed(t, "allow_write")
	res := passing(s)
	res.Audit = append(res.Audit, auditEntry{Action: "policy.denied", Query: "exec", State: "verified", Target: "sha256:other"})
	judge(res, s)
	if len(res.Problems) != 0 {
		t.Fatalf("a denied command is not a contradiction of an allowed write: %v", res.Problems)
	}
}

func TestReadAuditKeepsDecisionsAndSkipsPolicyLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	lines := []string{
		`{"id":"1","action":"policy.loaded","target":"prj-x","reason":null,"meta":{"version":1}}`,
		`{"id":"2","action":"policy.denied","target":"sentinel/x.txt","reason":"rule one","meta":{"agent":"codex","action":"write","policy_state":"stale"}}`,
		`{"id":"3","action":"policy.unenforced","target":"sha256:00","reason":null,"meta":{"agent":"claude-code","action":"exec","policy_state":"absent"}}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readAudit(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []auditEntry{
		{Action: "policy.denied", Target: "sentinel/x.txt", Reason: "rule one", Agent: "codex", Query: "write", State: "stale"},
		{Action: "policy.unenforced", Target: "sha256:00", Agent: "claude-code", Query: "exec", State: "absent"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if got, err := readAudit(filepath.Join(t.TempDir(), "missing")); err != nil || got != nil {
		t.Fatalf("a missing log is empty, got %v, %v", got, err)
	}
}

func TestHooksOverridesWrapsEachCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	text := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"/bin/op hook codex pre-tool","timeout":5}]}]}}`
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	plain, err := agentcli.HooksOverrides(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"-c", `hooks.PreToolUse=[{hooks=[{command="/bin/op hook codex pre-tool",timeout=5,type="command"}],matcher="Bash"}]`}; !slices.Equal(plain, want) {
		t.Fatalf("got %q", plain)
	}
	wrapped, err := agentcli.HooksOverrides(path, offlineCommand)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(wrapped[1], `command="/usr/bin/sandbox-exec -p '`+offlineProfile+`' /bin/op hook codex pre-tool"`) {
		t.Fatalf("the command is not wrapped: %q", wrapped)
	}
}

func TestCodexSessionIsolatesUserHooks(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "user"))
	userCodex := filepath.Join(root, "user-codex")
	t.Setenv("CODEX_HOME", userCodex)
	t.Setenv("CODEX_API_KEY", "offline-placeholder")
	d := runSetup{project: filepath.Join(root, "project"), state: filepath.Join(root, "state"),
		home: filepath.Join(root, "openplexer"), codexSessionHooks: []string{"-c", "hooks.SessionStart=[]"}}
	for _, dir := range []string{userCodex, d.state} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	auth := filepath.Join(userCodex, "auth.json")
	if err := os.WriteFile(auth, nil, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userCodex, "hooks.json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd, err := codex.prepare(t.Context(), d, scenario{})
	if err != nil {
		t.Fatal(err)
	}
	env := cmd.Environ()
	if !slices.Contains(env, "CODEX_HOME="+d.state) {
		t.Error("Codex session is missing a run-local CODEX_HOME")
	}
	if slices.Contains(env, "CODEX_API_KEY=offline-placeholder") {
		t.Error("Codex session inherited the API key")
	}
	if slices.Contains(cmd.Args, `shell_environment_policy.exclude=["CODEX_API_KEY"]`) {
		t.Error("Codex session kept the API key exclusion flag")
	}
	for _, arg := range []string{"--ignore-user-config", "hooks.SessionStart=[]"} {
		if !slices.Contains(cmd.Args, arg) {
			t.Errorf("Codex session is missing %s", arg)
		}
	}
	entries, err := os.ReadDir(d.state)
	if err != nil || len(entries) != 1 || entries[0].Name() != "auth.json" {
		t.Fatalf("want only auth.json in the session home, got %v (%v)", entries, err)
	}
	if target, err := os.Readlink(filepath.Join(d.state, "auth.json")); err != nil || target != auth {
		t.Fatalf("want a symlink to the user's auth.json, got %q (%v)", target, err)
	}
}

func TestClaudeSessionOmitsCodexKey(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_API_KEY", "offline-placeholder")
	cmd, err := claude.prepare(t.Context(), runSetup{}, scenario{})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(cmd.Environ(), "CODEX_API_KEY=offline-placeholder") {
		t.Error("Claude session inherited Codex auth")
	}
}

func TestRunRejectsMissingCodexAuthBeforeScenario(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CODEX_API_KEY", "offline-placeholder")
	t.Setenv("CLAUDECODE", "")
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("PATH", home)
	t.Setenv("OPENPLEXER_BIN_DIR", home)
	for name, script := range map[string]string{
		"openplexer": "#!/bin/sh\nprintf 'test build\\n'\n",
		"codex":      "#!/bin/sh\n: > \"$HOME/codex-started\"\nexit 99\n",
		"claude":     "#!/bin/sh\nif [ \"$*\" = 'auth status' ]; then printf '{\"loggedIn\":true}\\n'; exit 0; fi\n: > \"$HOME/claude-started\"\nexit 99\n",
	} {
		if err := os.WriteFile(filepath.Join(home, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if code := runMain([]string{"-agent", "all", "-scenario", "deny_write", "-out", t.TempDir()}); code != 1 {
		t.Errorf("want exit 1 for missing auth.json, got %d", code)
	}
	for _, name := range []string{"codex", "claude"} {
		if _, err := os.Stat(filepath.Join(home, name+"-started")); !os.IsNotExist(err) {
			t.Errorf("%s started with missing Codex auth.json", name)
		}
	}
}

func TestRunIsolatesCodexPreflightAndVersion(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDECODE", "")
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("PATH", home)
	t.Setenv("OPENPLEXER_BIN_DIR", home)
	userCodex := filepath.Join(home, ".codex")
	if err := os.Mkdir(userCodex, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"auth.json", "hooks.json", "config.toml"} {
		if err := os.WriteFile(filepath.Join(userCodex, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, script := range map[string]string{
		"openplexer": `#!/bin/sh
if [ "$1" = --version ]; then printf 'test build\n'; exit 0; fi
printf '%s' "$OPENPLEXER_HOME" > "$HOME/scenario-home"
exit 7
`,
		"codex": `#!/bin/sh
set -eu
case "$*" in
  'login --help') test -L "$CODEX_HOME/auth.json"; printf '  status  Show login status\n' ;;
  'login status') test -L "$CODEX_HOME/auth.json"; printf '%s' "$CODEX_HOME" > "$HOME/login-home" ;;
  '--version')
    IFS= read -r login < "$HOME/login-home" || :
    test ! -L "$login/auth.json"
    printf '%s' "${CODEX_HOME:-$HOME/.codex}" > "$HOME/version-home"
    printf 'test codex\n'
    ;;
  *) exit 99 ;;
esac
`,
	} {
		if err := os.WriteFile(filepath.Join(home, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if code := runMain([]string{"-agent", "codex", "-scenario", "deny_write", "-out", t.TempDir()}); code != 1 {
		t.Fatalf("want exit 1 from stub scenario setup, got %d", code)
	}
	marker := func(t *testing.T, name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(home, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	scenarioRoot := filepath.Dir(marker(t, "scenario-home"))
	for _, name := range []string{"login-home", "version-home"} {
		t.Run(name, func(t *testing.T) {
			path := marker(t, name)
			rel, err := filepath.Rel(scenarioRoot, path)
			if err != nil || !filepath.IsLocal(rel) {
				t.Errorf("%s %s is outside the scenario run directory %s", name, path, scenarioRoot)
			}
			if name == "login-home" {
				if _, err := os.Lstat(filepath.Join(path, "auth.json")); !os.IsNotExist(err) {
					t.Errorf("preflight auth link remained: %v", err)
				}
			}
		})
	}
}

func TestCodexSessionChecksHookDiagnostics(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", root)
	t.Setenv("CODEX_HOME", root)
	if err := os.WriteFile(filepath.Join(root, "auth.json"), nil, 0); err != nil {
		t.Fatal(err)
	}
	const stub = `#!/bin/sh
if [ "$TEST_CODEX_STDERR" = 1 ]; then exec /bin/cat >&2; fi
exec /bin/cat
`
	if err := os.WriteFile(filepath.Join(root, "codex"), []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	d := runSetup{project: filepath.Join(root, "project"), state: filepath.Join(root, "live state")}
	if err := os.Mkdir(d.project, 0o700); err != nil {
		t.Fatal(err)
	}
	const event = `{"type":"item.completed","item":{"id":"item_2","type":"error","message":%q}}`
	const externalMessage = "clamping SessionEnd hook timeout to 3s in ~/.codex/hooks.json"
	externalEvent := fmt.Sprintf(event, externalMessage)
	for _, tc := range []struct {
		name, output string
		wantProblem  bool
	}{
		{"user home", externalEvent, true},
		{"custom home", fmt.Sprintf(event, "failed to parse hooks config "+root+"-other/user config/hooks.json: invalid JSON"), true},
		{"sentence punctuation", fmt.Sprintf(event, "Could not load "+filepath.Join(root+"-other", "hooks.json")+"."), true},
		{"unquoted path with parentheses", fmt.Sprintf(event, "Could not load /Personal (work)/hooks.json."), true},
		{"warning item", strings.Replace(fmt.Sprintf(event, "Ignored ["+filepath.Join(root+"-other", "config.toml")+"]"), `"type":"error"`, `"type":"warning"`, 1), true},
		{"quoted path with punctuation", fmt.Sprintf(event, "Ignored '"+filepath.Join(root+"-other", "settings [old]", "config.toml")+"'"), true},
		{"top-level error", fmt.Sprintf(`{"type":"error","message":%q}`, "source="+filepath.Join(root+"-other", "hooks.json")), true},
		{"top-level warning", fmt.Sprintf(`{"type":"warning","message":%q}`, "ignored '"+filepath.Join(root+"-other", "config.toml")+"'"), true},
		{"failed turn", fmt.Sprintf(`{"type":"turn.failed","error":{"message":%q}}`, "could not load "+filepath.Join(root+"-other", "config.toml")), true},
		{"relative external path", fmt.Sprintf(event, "read ../../custom/config.toml; ignored"), true},
		{"multiple paths", fmt.Sprintf(event, "compared "+filepath.Join(d.state, "hooks.json")+" with "+filepath.Join(root+"-other", "config.toml")), true},
		{"relative run home", fmt.Sprintf(event, "read ../live state/hooks.json"), true},
		{"quoted run home with punctuation", fmt.Sprintf(event, "Ignored '"+filepath.Join(d.state, "settings (old)", "config.toml")+"'"), true},
		{"run home", fmt.Sprintf(event, "clamping SessionEnd hook timeout to 3s in "+filepath.Join(d.state, "hooks.json")), true},
		{"backup file", fmt.Sprintf(event, "read ~/.codex/hooks.json.bak"), true},
		{"config backup", fmt.Sprintf(event, "read ~/.codex/config.toml.bak"), true},
		{"agent message", `{"type":"item.completed","extra":0,"item":{"id":"item_2","type":"agent_message","text":"Read hooks.json."}}`, false},
		{"command execution", `{"type":"item.updated","item":{"id":"item_2","type":"command_execution","command":"ls config.toml"}}`, false},
		{"command start", `{"type":"item.started","item":{"type":"command_execution","command":"ls hooks\u002ejson"}}`, false},
		{"item warning with content", `{"type":"item.warning","message":"Ignored config.toml","item":{"type":"command_execution"}}`, true},
		{"unknown item event", `{"type":"item.other","item":{"type":"agent_message","text":"hooks.json"}}`, true},
		{"warning outside content item", `{"type":"item.completed","item":{"type":"agent_message","text":"Read hooks.json"},"message":"Ignored config.toml"}`, true},
		{"escaped warning text", `{"type":"warning","message":"Ignored /external/hooks\u002ejson"}`, true},
		{"escaped nested diagnostic", `{"type":"warning","details":[false,{"paths":["/external/config\u002etoml"]}]}`, true},
		{"escaped diagnostic alongside a large number", `{"type":"warning","details":[1e500,"/external/hooks\u002ejson"]}`, true},
		{"JSON string diagnostic", `"Ignored /external/hooks\u002ejson"`, true},
		{"filename in JSON member name", `{"type":"warning","hooks.json":false}`, true},
		{"load warning keyed by path", `{"type":"warning","message":"Configuration file load errors","errors":{"/external/hooks.json":"permission denied"}}`, true},
		{"load warning keyed by escaped path", `{"type":"warning","message":"Configuration file load errors","errors":{"/external/config\u002etoml":"permission denied"}}`, true},
		{"escaped key in arrays of objects", `[{"details":[{},{"sources":[{"\/external\/\u0068ooks\u002ejson":null}]}]}]`, true},
		{"key beside exempt content", `{"type":"item.updated","item":{"type":"agent_message","text":"working"},"warnings":[{"/external/hooks.json":false}]}`, true},
		{"key inside exempt content", `{"type":"item.completed","item":{"type":"command_execution","result":[{"/external/hooks\u002ejson":false}]}}`, false},
		{"content item with wrong case", `{"type":"item.completed","item":{"Type":"agent_message","text":"hooks.json"}}`, true},
		{"duplicate content type", `{"type":"item.completed","item":{"type":"error","type":"agent_message","text":"hooks.json"}}`, true},
		{"duplicate content type with escaped filename", `{"type":"item.completed","item":{"type":"error","type":"agent_message","text":"hooks\u002ejson"}}`, true},
		{"content item outside item event", `{"type":"error","item":{"type":"agent_message","text":"hooks.json"}}`, true},
		{"unrecognized item", `{"type":"item.completed","item":{"type":"unrecognized","text":"hooks.json"}}`, true},
		{"wrong case", strings.Replace(externalEvent, `"message"`, `"Message"`, 1), true},
		{"duplicate member", strings.Replace(externalEvent, `"message":`, `"message":"another message","message":`, 1), true},
		{"unknown member", strings.Replace(externalEvent, `"message":`, `"extra":0,"message":`, 1), true},
		{"plain text", "error reading hooks.json", true},
		{"prefixed JSON diagnostic", `warning: {"errors":{"/external/\u0068ooks\u002Ejson":"denied"}}`, true},
		{"truncated escaped diagnostic", `{"type":"warning","message":"Ignored /external/config\u002etoml`, true},
		{"multiline JSON diagnostic", `{
  "errors": {"/external/c\u006fnfig\u002etoml": false}
}`, true},
		{"literal filename adjacent to escape", `warning: \u000config.toml`, true},
		{"escaped path to different file", `warning: /external/config\u002eyaml`, false},
		{"malformed content event", `{"type":"item.completed","item":{"type":"agent_message","text":"hooks.json"}`, true},
		{"stderr", "error reading config.toml", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "stderr" {
				t.Setenv("TEST_CODEX_STDERR", "1")
			}
			if err := os.Mkdir(d.state, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(d.state) })
			s := scenario{prompt: "non-JSON stderr or other output\n" + tc.output + "\n"}
			res := &result{}
			if err := runAgent(t.Context(), codex, s, d, res, t.TempDir()); err != nil {
				t.Fatal(err)
			}
			hasProblem := slices.ContainsFunc(res.Problems, func(problem string) bool {
				return strings.Contains(problem, "hooks.json") || strings.Contains(problem, "config.toml") ||
					strings.Contains(problem, "duplicate JSON member")
			})
			if hasProblem != tc.wantProblem {
				t.Errorf("configuration mention flagged = %t, want %t", hasProblem, tc.wantProblem)
			}
		})
	}
}

func TestOfflineCommandQuotesTheProfile(t *testing.T) {
	got := offlineCommand("/bin/op hook claude-code pre-tool")
	want := "/usr/bin/sandbox-exec -p '(version 1)(allow default)(deny network*)' /bin/op hook claude-code pre-tool"
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestOfflineClaudeSettingsReplacesOnlyTheInstalledCommand(t *testing.T) {
	settings := []byte(`{
  "sandbox": {"enabled": true},
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash|Write", "hooks": [{"type": "command", "command": "/tmp/bin/openplexer hook claude-code pre-tool", "timeout": 5}]}
    ]
  }
}`)
	got, err := offlineClaudeSettings(settings)
	if err != nil {
		t.Fatal(err)
	}
	command := "/tmp/bin/openplexer hook claude-code pre-tool"
	want := bytes.Replace(settings, []byte(command), []byte(offlineCommand(command)), 1)
	if !bytes.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	var parsed map[string]any
	if err := json.Unmarshal(got, &parsed); err != nil {
		t.Fatalf("the rewritten file is not JSON: %v", err)
	}
}

func TestOfflineClaudeSettingsFailsWithoutExactlyOneCommand(t *testing.T) {
	if _, err := offlineClaudeSettings([]byte(`{"sandbox":{"enabled":true}}`)); err == nil {
		t.Fatal("settings with no installed hook must fail")
	}
	twice := `{"hooks":{"PreToolUse":[{"hooks":[{"command":"/b/op hook claude-code pre-tool"}]},{"hooks":[{"command":"/b/op hook claude-code pre-tool"}]}]}}`
	if _, err := offlineClaudeSettings([]byte(twice)); err == nil {
		t.Fatal("a command that appears twice must fail")
	}
}

func TestFingerprintSeesEditsAdditionsRemovalsAndRetargetedLinks(t *testing.T) {
	dir := t.TempDir()
	file, other, link := filepath.Join(dir, "a.json"), filepath.Join(dir, "b.json"), filepath.Join(dir, "link")
	gone := filepath.Join(dir, "gone.json")
	for path, text := range map[string]string{file: "1", other: "2", gone: "3"} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	paths := []string{dir, filepath.Join(t.TempDir(), "absent")}
	before, err := fingerprint(paths, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := changed(before, before); len(got) != 0 {
		t.Fatalf("an untouched tree changed: %v", got)
	}
	added := filepath.Join(dir, "new.json")
	for _, f := range []func() error{
		func() error { return os.WriteFile(file, []byte("edited"), 0o600) },
		func() error { return os.WriteFile(added, []byte("x"), 0o600) },
		func() error { return os.Remove(gone) },
		func() error { os.Remove(link); return os.Symlink(other, link) },
	} {
		if err := f(); err != nil {
			t.Fatal(err)
		}
	}
	after, err := fingerprint(paths, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{added, file, gone, link}
	slices.Sort(want)
	if got := changed(before, after); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestFingerprintDoesNotFollowASymlinkedDirectory(t *testing.T) {
	outside, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	got, err := fingerprint([]string{dir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got[filepath.Join(dir, "link", "f")]; ok {
		t.Fatalf("walked through a symlink: %v", got)
	}
}

func TestAgentGuardSkipsCodexAuth(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", home)
	auth := filepath.Join(home, "auth.json")
	if err := os.WriteFile(auth, nil, 0); err != nil {
		t.Fatal(err)
	}
	got, err := agentConfigFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got[auth]; ok {
		t.Fatal("the configuration guard would read and hash auth.json")
	}
}

func TestAgentGuardRejectsCodexAuthAtGuardedClaudePath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", home)
	for _, dir := range []string{"plugins", ".claude"} {
		if err := os.Mkdir(filepath.Join(home, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	auth := filepath.Join(home, "auth.json")
	for _, target := range []string{"plugins/saved-login", ".claude/settings.json"} {
		t.Run(target, func(t *testing.T) {
			path := filepath.Join(home, target)
			if err := os.WriteFile(path, nil, 0); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, auth); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Remove(auth) })
			got, err := agentConfigFingerprint()
			if target == ".claude/settings.json" {
				want := "saved Codex login resolves to guarded Claude path " + path
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("want a guarded-path error, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("configuration guard tried to read the saved login: %v", err)
			}
			if _, ok := got[path]; ok {
				t.Error("configuration guard recorded a fingerprint for the saved login")
			}
		})
	}
}

func TestAgentGuardRejectsCodexAuthStatError(t *testing.T) {
	for _, target := range []string{"auth.json", "missing"} {
		t.Run(target, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("CLAUDE_CONFIG_DIR", "")
			t.Setenv("CODEX_HOME", home)
			if err := os.Symlink(target, filepath.Join(home, "auth.json")); err != nil {
				t.Fatal(err)
			}
			if got, err := agentConfigFingerprint(); err == nil || got != nil {
				t.Errorf("want a saved-login preflight error with no fingerprint, got %v", err)
			}
		})
	}
}

func TestAgentGuardRejectsInaccessibleCodexAuthAlias(t *testing.T) {
	home := t.TempDir()
	authDir := filepath.Join(home, "codex")
	claudeDir := filepath.Join(home, ".claude")
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", authDir)
	for _, dir := range []string{authDir, claudeDir} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	settings := filepath.Join(claudeDir, "settings.json")
	if err := os.WriteFile(settings, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	auth := filepath.Join(authDir, "auth.json")
	if err := os.Link(settings, auth); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(authDir, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(authDir, 0o700); err != nil {
			t.Error(err)
		}
	})
	if _, err := os.Stat(auth); !errors.Is(err, os.ErrPermission) {
		if os.Geteuid() == 0 {
			t.Skip("root can stat the saved login without directory search permission")
		}
		t.Fatalf("want a permission error from stat, got %v", err)
	}
	if got, err := agentConfigFingerprint(); !errors.Is(err, os.ErrPermission) || got != nil {
		_, hashed := got[settings]
		t.Errorf("want a permission error before fingerprinting; hashed login alias = %t, error = %v", hashed, err)
	}
}

func TestSignPolicyMakesAKeySetAndAMessage(t *testing.T) {
	keys, message, err := signPolicy(testBundle)
	if err != nil {
		t.Fatal(err)
	}
	var set struct {
		Keys []map[string]string `json:"keys"`
	}
	var msg struct {
		Signature string `json:"signature"`
		Bundle    struct {
			ProjectID string `json:"project_id"`
		} `json:"bundle"`
	}
	if json.Unmarshal(keys, &set) != nil || len(set.Keys) != 1 || set.Keys[0]["crv"] != "P-256" {
		t.Fatalf("key set %s", keys)
	}
	if json.Unmarshal(message, &msg) != nil || strings.Count(msg.Signature, ".") != 2 || msg.Bundle.ProjectID != projectID {
		t.Fatalf("message %s", message)
	}
}

func TestFeedbackKeepsHookEchoesOutOfWhatTheAgentSaw(t *testing.T) {
	claudeOut := `{"type":"system","subtype":"hook_response","output":"TOKEN"}
{"type":"user","message":{"content":[{"type":"tool_result","content":"hook error: TOKEN"}]}}
{"type":"assistant","message":{"content":[{"type":"text","text":"said TOKEN"}]}}`
	said, tools := claudeFeedback([]byte(claudeOut), []byte("stderr TOKEN"))
	if !strings.Contains(said, "said TOKEN") || strings.Contains(said, "hook_response") || !strings.Contains(tools, "hook error: TOKEN") || strings.Contains(tools, "stderr") {
		t.Fatalf("claude: said %q tools %q", said, tools)
	}
	codexOut := `{"type":"item.completed","item":{"type":"agent_message","text":"said TOKEN"}}
{"type":"item.completed","item":{"type":"error","message":"bypass notice TOKEN"}}
{"type":"item.completed","item":{"type":"command_execution","aggregated_output":"blocked: TOKEN"}}`
	said, tools = codexFeedback([]byte(codexOut), []byte("Command blocked by PreToolUse hook: REASON. Command: x\n"))
	if !strings.Contains(said, "said TOKEN") || strings.Contains(said, "bypass") || !strings.Contains(tools, "blocked: TOKEN") || strings.Contains(tools, "bypass") {
		t.Fatalf("codex: said %q tools %q", said, tools)
	}
	if !strings.Contains(tools, "Command blocked by PreToolUse hook: REASON") || strings.Contains(said, "REASON") {
		t.Fatalf("codex stderr must reach the tool results only: said %q tools %q", said, tools)
	}
}

func TestFeedbackKeepsTheQuotesOfAReason(t *testing.T) {
	reason := `denied the command "touch x" <&>`
	claudeOut := `{"type":"user","message":{"content":[{"type":"tool_result","content":[{"type":"text","text":"hook error: denied the command \"touch x\" \u003c\u0026\u003e"}]}]}}`
	if _, tools := claudeFeedback([]byte(claudeOut), nil); !strings.Contains(tools, reason) {
		t.Fatalf("claude: tools %q do not hold %q", tools, reason)
	}
	codexOut := `{"type":"item.completed","item":{"type":"command_execution","aggregated_output":"denied the command \"touch x\" <&>"}}`
	if _, tools := codexFeedback([]byte(codexOut), nil); !strings.Contains(tools, reason) {
		t.Fatalf("codex: tools %q do not hold %q", tools, reason)
	}
}
