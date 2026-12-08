//go:build unix

package daemon

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/multiplexer-si/openplexer/internal/projects"
)

func TestClaimSessionEndSurvivesEndDirectoryContention(t *testing.T) {
	for _, tc := range []struct {
		name           string
		registryLocked bool
	}{
		{name: "end directory"},
		{name: "end directory and registry", registryLocked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const vendor, session = "codex", "session"
			home, user := t.TempDir(), t.TempDir()
			now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
			if err := writeJSON(home, configFile, map[string]any{
				"hub_url": "https://hub.example", "project_id": "demo", "member_id": "ana",
				"token": strings.Repeat("A", 43), "room_context": true, "room_context_epoch": "epoch",
			}); err != nil {
				t.Fatal("could not seed hub home")
			}
			binding, err := ReadClaimBinding(home)
			if err != nil {
				t.Fatal("could not read the claim binding")
			}
			ctx := t.Context()
			queue := func(path string) error {
				return QueueImplicitClaims(ctx, user, vendor, session, binding, ClaimSource{Root: user, Scope: "."}, []string{path}, now)
			}
			if err := queue("unsent.go"); err != nil {
				t.Fatal("could not queue initial write")
			}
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

			end := func() {
				endCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
				defer cancel()
				if err := EndClaimSession(endCtx, user, vendor, session); err != nil {
					t.Errorf("SessionEnd under contention returned %v", err)
				}
			}
			name := tupleName(vendor, session)
			if tc.registryLocked {
				if err := projects.WithSessionRegistry(ctx, user, func(string) error {
					end()
					var marked bool
					if err := readClaimState(filepath.Join(ends, name), &marked); err != nil || !marked {
						t.Error("SessionEnd returned without a durable marker while both locks were held")
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			} else {
				end()
			}
			if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
				t.Fatal(err)
			}

			old := hubHTTP
			t.Cleanup(func() { hubHTTP = old })
			hubHTTP = &http.Client{Transport: claimTransport(func(*http.Request) (*http.Response, error) {
				t.Error("daemon sent a claim request after SessionEnd")
				return &http.Response{StatusCode: http.StatusBadRequest, Body: http.NoBody}, nil
			})}
			if err := flushClaims(ctx, home, user, func() time.Time { return now }); err != nil {
				t.Fatal("could not drain the claim outbox")
			}
			var record claimSession
			if err := readClaimState(filepath.Join(registry, "room-claim-sessions", name), &record); err != nil || !record.Ended {
				t.Error("drain did not persist ended=true")
			}
			if err := queue("later.go"); err != nil {
				t.Fatal("could not check later writes")
			}
			if entries, err := os.ReadDir(filepath.Join(home, claimDir)); err != nil || len(entries) != 0 {
				t.Error("ended session left queued work after drain and a later write")
			}
		})
	}
}
