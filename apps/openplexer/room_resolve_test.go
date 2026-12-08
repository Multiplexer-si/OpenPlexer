package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/multiplexer-si/openplexer/internal/adapter"
)

func TestClaimResolverPreservesUnrecognizedStartupEntries(t *testing.T) {
	for _, vendor := range []string{"claude-code", "codex"} {
		t.Run(vendor, func(t *testing.T) {
			c, user, _, root, cwd := claimHookFixture(t, vendor)
			agent, _ := adapter.Lookup(vendor)
			path := agent.ProjectFile(root)
			text := readFile(t, path)
			managed := "openplexer hook " + vendor + " session-start --project-home"
			for _, bad := range []string{
				"env OPENPLEXER_HOME=/other " + managed,
				managed + " ;",
				"./tools/" + managed,
				strings.Replace(managed, " hook", " --home=state hook", 1),
			} {
				writeFile(t, path, strings.Replace(text, managed, bad, 1))
				entries, err := roomStartupEntries(agent, cwd, user)
				if err != nil {
					t.Fatal("could not inspect startup entries")
				}
				if _, err := Resolve(agent, entries, cwd, roomEnvironment{UserHome: user}); err == nil ||
					!strings.Contains(err.Error(), "unrecognized startup entry in "+path) {
					t.Error("unrecognized startup entry must make Room resolution unavailable")
				}
				output := c.must(exitOK, "install", vendor, "--project", root)
				if !strings.Contains(output, path) || !strings.Contains(output, "unrecognized OpenPlexer") ||
					!strings.Contains(readFile(t, path), bad) {
					t.Error("install did not report and preserve the unrecognized entry")
				}
				output = c.must(exitOK, "uninstall", vendor, "--project", root)
				if !strings.Contains(output, "unrecognized OpenPlexer") || !strings.Contains(readFile(t, path), bad) {
					t.Error("uninstall did not report and preserve the unrecognized entry")
				}
			}
			for _, flag := range []string{"--home ", "--home="} {
				home := filepath.Join(user, "selected home")
				if err := writeCLIHome(t, home); err != nil {
					t.Fatal("could not prepare the legacy startup home")
				}
				command := "openplexer " + flag + "'" + home + "' hook " + vendor + " session-start"
				writeFile(t, path, strings.Replace(text, managed, command, 1))
				entries, err := roomStartupEntries(agent, cwd, user)
				if err != nil {
					t.Fatal("could not inspect the legacy startup entry")
				}
				resolved, err := Resolve(agent, entries, cwd, roomEnvironment{UserHome: user, Home: root})
				if err != nil || resolved.Binding.Home != home {
					t.Error("legacy startup did not resolve from its explicit home")
				}
				// Convert other portable entries to legacy before checking that
				// the explicit startup selection is preserved by reinstall.
				c.must(exitOK, "install", vendor, "--project", root, "--portable=false")
				if !strings.Contains(readFile(t, path), home) {
					t.Error("reinstall dropped the explicit startup home")
				}
				c.must(exitOK, "uninstall", vendor, "--project", root)
			}
		})
	}
}

func writeCLIHome(t *testing.T, home string) error {
	t.Helper()
	if err := os.MkdirAll(home, 0700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"member_id":"ana"}`), 0600)
}
