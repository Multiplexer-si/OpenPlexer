//go:build unix

package main

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/multiplexer-si/openplexer/internal/daemon"
	"github.com/multiplexer-si/openplexer/internal/room"
)

func TestClaimHookSessionEndSurvivesEndDirectoryContention(t *testing.T) {
	bin := prebuiltCLI
	if bin == "" {
		bin = filepath.Join(t.TempDir(), "openplexer")
		build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".")
		if output, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build openplexer: %v\n%s", err, output)
		}
	}
	const vendor, session = "codex", "session"
	c, user, home, _, cwd := claimHookFixture(t, vendor)
	c.now = time.Now()
	c.stdin = claimHookPayload(t, cwd, session, "PostToolUse", "apply_patch",
		map[string]string{"command": "*** Begin Patch\n*** Add File: changed\n+local\n*** End Patch"},
		"Exit code: 0\nWall time: 0 seconds\nOutput:\nSuccess. Updated the following files:\nA changed\n")
	c.must(exitOK, "hook", vendor, "post-tool", "--project-home")
	jobs := filepath.Join(home, "room-claims")
	if entries, err := readClaimJobFiles(jobs); err != nil || len(entries) != 1 {
		t.Fatal("expected one unsent claim before SessionEnd")
	}
	c.bin = bin
	// Exclude the first launch of a freshly built binary from the hook timing.
	c.must(exitOK, "--version")

	registry := filepath.Join(user, ".openplexer")
	ends := filepath.Join(registry, "room-claim-ends")
	if err := os.Mkdir(ends, 0700); err != nil {
		t.Fatal(err)
	}
	lock, err := os.Open(ends)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	c.stdin = claimHookPayload(t, cwd, session, "SessionEnd", "", nil, nil)
	started := time.Now()
	status, stdout, stderr := c.run("hook", vendor, "session-end", "--project-home")
	if elapsed := time.Since(started); elapsed >= 750*time.Millisecond {
		t.Errorf("SessionEnd took %v with the end directory locked, want under 750ms", elapsed)
	}
	if status != exitOK || stdout != "" || stderr != "" {
		t.Errorf("SessionEnd exit %d, want exit 0 with empty output", status)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}

	var posts atomic.Int32
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	http.DefaultTransport = claimRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost {
			posts.Add(1)
			return &http.Response{StatusCode: http.StatusBadRequest, Body: http.NoBody}, nil
		}
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	done := make(chan error, 1)
	go func() {
		done <- daemon.Run(ctx, home, func() time.Time { return c.now }, func(room.Event) error { return nil }, func(error) {})
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error("claim daemon stopped with an error")
		}
	}()
	for {
		entries, err := readClaimJobFiles(jobs)
		if err != nil {
			t.Fatal("could not read the claim outbox")
		}
		if len(entries) == 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("daemon did not drain the unsent claim")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if got := posts.Load(); got != 0 {
		t.Errorf("next drain sent %d POSTs, want zero", got)
	}
	records := filepath.Join(registry, "room-claim-sessions")
	entries, err := os.ReadDir(records)
	if err != nil || len(entries) != 1 {
		t.Fatal("missing private session record")
	}
	var record struct{ Ended bool }
	readJSON(t, filepath.Join(records, entries[0].Name()), &record)
	if !record.Ended {
		t.Error("next drain did not persist ended=true")
	}
}
