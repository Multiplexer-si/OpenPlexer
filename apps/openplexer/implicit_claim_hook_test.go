package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/multiplexer-si/openplexer/internal/adapter"
	"github.com/multiplexer-si/openplexer/internal/projects"
)

const codexClaimSummary = "Exit code: 0\nWall time: 0 seconds\nOutput:\nSuccess. Updated the following files:\n"

func TestClaimHookRejectsAmbiguousCodexResults(t *testing.T) {
	const add = "*** Begin Patch\n*** Add File: intended\n+local\n*** End Patch"
	const move = "*** Begin Patch\n*** Update File: old\n*** Move to: new\n@@\n-old\n+new\n*** End Patch"
	for _, test := range []struct{ name, patch, summary string }{
		{"different path", add, "A different-file\n"},
		{"wrong operation", add, "D intended\n"},
		{"different spelling", add, "A ./intended\n"},
		{"ambiguous whitespace", strings.Replace(add, "File: intended", "File:  intended", 1), "A intended\n"},
		{"extra summary entry", add, "A intended\nM extra\n"},
		{"duplicate summary entry", add, "A intended\nA intended\n"},
		{"missing patch entry", strings.Replace(add, "*** End Patch", "*** Delete File: other\n*** End Patch", 1), "A intended\n"},
		{"move source instead of destination", move, "M old\n"},
		{"explicit environment", strings.Replace(add, "*** Add File", "*** Environment ID: remote\n*** Add File", 1), "A intended\n"},
		{"wrapped explicit environment", "<<'EOF'\n" + strings.Replace(add, "*** Add File", "*** Environment ID: remote\n*** Add File", 1) + "\nEOF", "A intended\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, _, home, _, cwd := claimHookFixture(t, "codex")
			c.stdin = claimHookPayload(t, cwd, "session", "PostToolUse", "apply_patch", map[string]string{"command": test.patch}, codexClaimSummary+test.summary)
			c.must(exitOK, "hook", "codex", "post-tool", "--project-home")
			if _, err := os.Stat(filepath.Join(home, "room-claims")); !os.IsNotExist(err) {
				t.Fatal("ambiguous Codex result queued a local claim")
			}
		})
	}
}

func TestClaimHookRejectsUnknownCodexFields(t *testing.T) {
	c, _, home, _, cwd := claimHookFixture(t, "codex")
	const patch = "*** Begin Patch\n*** Add File: intended\n+local\n*** End Patch"
	c.stdin = claimHookPayload(t, cwd, "session", "PostToolUse", "apply_patch", map[string]string{"command": patch}, codexClaimSummary+"A intended\n")
	c.stdin = `{"executor":"remote",` + c.stdin[1:]
	c.must(exitOK, "hook", "codex", "post-tool", "--project-home")
	if _, err := os.Stat(filepath.Join(home, "room-claims")); !os.IsNotExist(err) {
		t.Fatal("Codex hook input with an unknown executor field queued a claim")
	}
}

func TestClaimHookClaudeRecordingRequired(t *testing.T) {
	c, _, home, root, cwd := claimHookFixture(t, "claude-code")
	agent, _ := adapter.Lookup("claude-code")
	settings := agent.ProjectFile(root)
	// Simulate a project that installed a managed matcher before the recording gate.
	var doc struct{ Hooks map[string]json.RawMessage }
	readJSON(t, settings, &doc)
	doc.Hooks["PostToolUse"] = json.RawMessage(`[{"matcher":"Edit|NotebookEdit|Write","hooks":[{"type":"command","command":"openplexer hook claude-code post-tool --project-home","timeout":2},{"type":"command","command":"other-hook","timeout":2}]}]`)
	old, err := json.Marshal(map[string]any{"hooks": doc.Hooks})
	if err != nil {
		t.Fatal("could not construct the older hook settings")
	}
	writeFile(t, settings, string(old))
	c.must(exitOK, "install", "claude-code", "--project", root)
	installed := readFile(t, settings)
	if strings.Contains(installed, "openplexer hook claude-code post-tool") || !strings.Contains(installed, "other-hook") {
		t.Error("reinstall did not remove only the unrecorded managed matcher")
	}
	c.stdin = claimHookPayload(t, cwd, "session", "PostToolUse", "Write", map[string]string{"file_path": "changed"}, map[string]string{"filePath": "changed", "type": "create"})
	c.must(exitOK, "hook", "claude-code", "post-tool", "--project-home")
	if _, err := os.Stat(filepath.Join(home, "room-claims")); !os.IsNotExist(err) {
		t.Fatal("unrecorded Claude Code matcher queued a claim through a direct invocation")
	}
}

func TestClaimHookInstallAndRemove(t *testing.T) {
	for _, vendor := range []string{"claude-code", "codex"} {
		t.Run(vendor, func(t *testing.T) {
			c := newCLI(t)
			t.Setenv("HOME", t.TempDir())
			root := project(t)
			c.must(exitOK, "configure", "--member", "ana")
			c.must(exitOK, "install", vendor, "--project", root, "--portable")
			agent, _ := adapter.Lookup(vendor)
			path := agent.ProjectFile(root)
			var doc struct {
				Hooks map[string][]struct {
					Matcher string `json:"matcher"`
					Hooks   []struct {
						Command string `json:"command"`
						Timeout int    `json:"timeout"`
					} `json:"hooks"`
				} `json:"hooks"`
			}
			readJSON(t, path, &doc)
			for event, stage := range map[string]string{"PostToolUse": "post-tool", "SessionEnd": "session-end"} {
				groups := doc.Hooks[event]
				if stage == "post-tool" && vendor == "claude-code" {
					if len(groups) != 0 {
						t.Error("installer enabled unrecorded Claude Code post-tool matchers")
					}
					continue
				}
				if len(groups) != 1 || len(groups[0].Hooks) != 1 {
					t.Errorf("%s did not have one managed handler", event)
					continue
				}
				group := groups[0]
				handler := group.Hooks[0]
				if handler.Command != "openplexer hook "+vendor+" "+stage+" --project-home" ||
					handler.Timeout != 2 || strings.Contains(group.Matcher, "Bash") {
					t.Errorf("%s matcher, timeout or command did not match the claim hook contract", event)
				}
			}
			before := readFile(t, path)
			c.must(exitOK, "install", vendor, "--project", root)
			if readFile(t, path) != before {
				t.Error("reinstall changed the managed lifecycle entries")
			}
			c.must(exitOK, "uninstall", vendor, "--project", root)
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Error("uninstall left managed lifecycle entries behind")
			}
		})
	}
}

func TestClaimHookPayloads(t *testing.T) {
	for _, vendor := range []string{"claude-code", "codex"} {
		t.Run(vendor, func(t *testing.T) {
			c, user, home, root, cwd := claimHookFixture(t, vendor)
			writeFile(t, filepath.Join(root, "referent"), "local file")
			if err := os.Symlink("../referent", filepath.Join(cwd, "link")); err != nil {
				t.Fatal("could not set up a symlink target")
			}
			post := func(tool string, input map[string]string, response any) {
				t.Helper()
				c.stdin = claimHookPayload(t, cwd, "session", "PostToolUse", tool, input, response)
				if code, out, err := c.run("hook", vendor, "post-tool", "--project-home"); code != 0 || out != "" || err != "" {
					t.Errorf("post-tool hook must exit silently, got %d", code)
				}
			}
			want := map[string]bool{}
			const private = "fixture-private-text"
			if vendor == "claude-code" {
				post("Write", map[string]string{"file_path": "link", "content": private}, map[string]any{"filePath": "link", "type": "update"})
				post("Edit", map[string]string{"file_path": "edit"}, map[string]any{"filePath": "edit", "structuredPatch": []any{}})
				post("NotebookEdit", map[string]string{"notebook_path": "note.ipynb"}, map[string]any{
					"notebook_path": "note.ipynb", "edit_mode": "delete", "updated_file": private,
				})
				post("NotebookEdit", map[string]string{"notebook_path": "bad.ipynb"}, map[string]any{
					"notebook_path": "bad.ipynb", "edit_mode": "delete", "updated_file": private, "error": "operation failed",
				})
				post("Write", map[string]string{"file_path": "other"}, "operation failed")
				post("Write", map[string]string{"file_path": "guess"}, map[string]string{"filePath": "different", "type": "create"})
				post("Write", map[string]string{"file_path": "../.claude/settings.json"}, map[string]string{
					"filePath": "../.claude/settings.json", "type": "update",
				})
				post("Write", map[string]string{"file_path": "notes[1]"}, map[string]string{"filePath": "notes[1]", "type": "create"})
				post("Write", map[string]string{"file_path": filepath.Join(user, "outside")}, map[string]string{
					"filePath": filepath.Join(user, "outside"), "type": "create",
				})
			} else {
				summary := "Wall time: 0 seconds\nOutput:\nSuccess. Updated the following files:\nM moved\nM link\nD removed\nD removed-link\n"
				patch := "*** Begin Patch\n*** Update File: old-link\n*** Move to: moved\n@@\n-a\n+" + private +
					"\n*** Update File: link\n@@\n-a\n+b\n*** Delete File: removed\n*** Delete File: removed-link\n*** End Patch"
				post("apply_patch", map[string]string{"command": patch}, "Exit code: 0\n"+summary)
				post("apply_patch", map[string]string{"command": "*** Begin Patch\n*** Delete File: other\n*** End Patch"}, "Exit code: 1\n"+summary)
				for _, path := range []string{"src/old-link", "src/moved", "referent", "src/removed", "src/removed-link"} {
					want[path] = true
				}
			}
			post("Bash", map[string]string{"command": "touch shell-created"}, map[string]string{"stdout": ""})
			dir := filepath.Join(home, "room-claims")
			items, err := readClaimJobFiles(dir)
			if err != nil && !(os.IsNotExist(err) && len(want) == 0) || len(items) != len(want) {
				t.Fatalf("got %d queued claims, want %d covered successful writes", len(items), len(want))
			}
			for _, item := range items {
				path := filepath.Join(dir, item.Name())
				raw := readFile(t, path)
				if strings.Contains(raw, private) || strings.Contains(raw, "*** Begin Patch") {
					t.Error("queued data contained raw tool input or output")
				}
				var job struct{ Path string }
				if json.Unmarshal([]byte(raw), &job) != nil || !want[job.Path] {
					t.Error("queued an unexpected target")
				}
				delete(want, job.Path)
				info, err := item.Info()
				if err != nil || info.Mode().Perm() != 0600 {
					t.Error("claim job must be owner-only")
				}
			}
			c.stdin = claimHookPayload(t, cwd, "session", "SessionEnd", "", nil, nil)
			if code, out, err := c.run("hook", vendor, "session-end", "--project-home"); code != 0 || out != "" || err != "" {
				t.Errorf("session-end hook must exit silently, got %d", code)
			}
			recordDir := filepath.Join(user, ".openplexer", "room-claim-sessions")
			records, err := os.ReadDir(recordDir)
			if err != nil || len(records) != 1 {
				t.Fatal("missing private session record")
			}
			var record struct{ Ended bool }
			readJSON(t, filepath.Join(recordDir, records[0].Name()), &record)
			if !record.Ended {
				t.Fatal("SessionEnd did not mark the saved session ended")
			}
		})
	}
}

func readClaimJobFiles(dir string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(dir)
	return slices.DeleteFunc(entries, func(entry os.DirEntry) bool {
		return entry.Type() != 0 || filepath.Ext(entry.Name()) != ".json"
	}), err
}

func claimHookFixture(t *testing.T, vendor string) (cli, string, string, string, string) {
	t.Helper()
	c := newCLI(t)
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(user, ".claude"))
	t.Setenv("CODEX_HOME", filepath.Join(user, ".codex"))
	home := os.Getenv("OPENPLEXER_HOME")
	root := project(t)
	cwd := filepath.Join(root, "src")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal("could not make a nested write directory")
	}
	c.must(exitOK, "configure", "--member", "ana")
	c.must(exitOK, "install", vendor, "--project", root, "--portable")
	writeFile(t, filepath.Join(home, "config.json"), `{"member_id":"ana","hub_url":"https://hub.example","project_id":"demo","token":"`+
		strings.Repeat("A", 43)+`","room_context":true,"room_context_epoch":"epoch"}`)
	user, _, _ = projects.Directory(user)
	home, _, _ = projects.Directory(home)
	root, _, _ = projects.Directory(root)
	cwd, _, _ = projects.Directory(cwd)
	return c, user, home, root, cwd
}

func claimHookPayload(t *testing.T, cwd, session, event, tool string, input map[string]string, response any) string {
	t.Helper()
	payload := map[string]any{"hook_event_name": event, "session_id": session, "cwd": cwd, "transcript_path": nil}
	if tool != "" {
		payload["tool_name"], payload["tool_input"], payload["tool_response"] = tool, input, response
	} else {
		payload["reason"] = "other"
	}
	text, err := json.Marshal(payload)
	if err != nil {
		t.Fatal("could not encode synthetic hook payload")
	}
	return string(text)
}
