package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/multiplexer-si/openplexer/internal/adapter"
	"github.com/multiplexer-si/openplexer/internal/daemon"
	"github.com/multiplexer-si/openplexer/internal/projects"
	"github.com/multiplexer-si/openplexer/internal/room"
)

type claimRoundTrip func(*http.Request) (*http.Response, error)

func (send claimRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return send(r) }

func TestClaimSessionEndKeepsIssuedBindingAfterNestedRegistration(t *testing.T) {
	const vendor = "codex"
	c, user, home, root, cwd := claimHookFixture(t, vendor)
	cwd = filepath.Join(cwd, "inner")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal("could not create the working directory")
	}
	agent, _ := adapter.Lookup(vendor)
	entries, err := roomStartupEntries(agent, cwd, user)
	if err != nil {
		t.Fatal("could not read installed startup entry")
	}
	env := roomEnvironment{UserHome: user}
	before, err := Resolve(agent, entries, cwd, env)
	if err != nil || before.Source.Root != root || before.Source.Scope != "src/inner" {
		t.Fatal("initial resolution did not select the outer root and scope")
	}

	const claimsPath = "/api/v1/rooms/demo/claims"
	type outbound struct {
		origin, path string
		fields       map[string]any
	}
	requests := make(chan outbound, 10)
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = claimRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
		}
		var fields map[string]any
		if json.NewDecoder(r.Body).Decode(&fields) != nil {
			t.Error("invalid outgoing claim JSON")
		}
		requests <- outbound{r.URL.Scheme + "://" + r.URL.Host, r.URL.Path, fields}
		body := http.NoBody
		if r.URL.Path == claimsPath {
			issued := `{"granted":{"id":"issued-lease","room":"demo","on_behalf_of":"ana",
				"agent":{"id":"ana/session","vendor":"codex"},"paths":["src/inner/changed"],
				"intent":"editing this path","mode":"shared","expires_at":"` + c.now.Add(10*time.Minute).Format(time.RFC3339Nano) + `"},"conflicts":[],"event":null}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(issued))}, nil
		}
		return &http.Response{StatusCode: 200, Body: body}, nil
	})

	payload := func(event string) string {
		if event == "SessionEnd" {
			return claimHookPayload(t, cwd, "session", event, "", nil, nil)
		}
		return claimHookPayload(t, cwd, "session", event, "apply_patch",
			map[string]string{"command": "*** Begin Patch\n*** Add File: changed\n+local\n*** End Patch"},
			"Exit code: 0\nWall time: 0 seconds\nOutput:\nSuccess. Updated the following files:\nA changed\n")
	}
	c.stdin = payload("PostToolUse")
	c.must(exitOK, "hook", vendor, "post-tool", "--project-home")
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	done := make(chan error, 1)
	go func() {
		done <- daemon.Run(ctx, home, func() time.Time { return c.now }, func(room.Event) error { return nil }, func(error) {})
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error("claim daemon stopped with an error")
		}
	})
	next := func() outbound {
		t.Helper()
		select {
		case req := <-requests:
			return req
		case <-ctx.Done():
			t.Fatal("timed out waiting for a claim request")
			return outbound{}
		}
	}
	create := next()
	if create.path != claimsPath || create.origin != "https://hub.example" {
		t.Fatal("create did not use the resolved Room binding")
	}
	jobs := filepath.Join(home, "room-claims")
	files, err := os.ReadDir(jobs)
	if err != nil || len(files) != 1 {
		t.Fatal("expected one queued claim job")
	}
	path := filepath.Join(jobs, files[0].Name())
	for {
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), "issued-lease") {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("daemon did not persist the issued lease")
		case <-time.After(10 * time.Millisecond):
		}
	}

	nested := filepath.Dir(cwd)
	if err := projects.Register(user, nested, home, daemon.ValidateConfiguredHome); err != nil {
		t.Fatal("could not register the nested root for the same home")
	}
	after, err := Resolve(agent, entries, cwd, env)
	if err != nil || after.Binding != before.Binding || after.Source.Root != nested || after.Source.Scope != "inner" {
		t.Fatal("nested registration did not change only the resolved root and scope")
	}
	c.stdin = payload("SessionEnd")
	c.must(exitOK, "hook", vendor, "session-end", "--project-home")
	release := next()
	if release.origin != create.origin || release.path != claimsPath+"/issued-lease/release" ||
		len(release.fields) != 2 || release.fields["session_id"] != "session" || release.fields["outcome"] != "session_end" {
		t.Fatal("SessionEnd did not release the exact issued lease in its saved Room")
	}
	c.stdin = payload("PostToolUse")
	c.must(exitOK, "hook", vendor, "post-tool", "--project-home")
	select {
	case <-requests:
		t.Fatal("the ended session issued another claim operation")
	case <-time.After(1250 * time.Millisecond):
	}
}
