package daemon

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestClaimRecoveryTransitions(t *testing.T) {
	at := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	source := ClaimSource{Root: "/checkout", Scope: "src"}
	issued := issuedClaim{ID: "issued", ExpiresAt: at.Add(600 * time.Second)}
	t.Run("create in flight when session ends", func(t *testing.T) {
		job := claimJob{LastWrite: at, Source: source}
		job.queue(claimCreate, at)
		key := job.Pending.RequestID
		if !job.prepare(false, at) {
			t.Fatal("create was not dispatchable")
		}
		job.Pending.Dispatched = true
		job.finish(true, at, issuedClaim{}, errors.New("missing receipt"))
		if !job.prepare(true, at.Add(time.Second)) || job.Pending.RequestID != key {
			t.Fatal("ended session did not recover the uncertain create with its saved key")
		}
		job.finish(true, at, issued, nil)
		if !job.prepare(true, at) || job.Pending.Type != claimRelease || job.Lease.ID != issued.ID {
			t.Fatal("late create result was not scheduled for release")
		}
	})
	t.Run("unsent work and receipt horizon", func(t *testing.T) {
		job := claimJob{LastWrite: at, Source: source}
		job.queue(claimCreate, at)
		if job.prepare(true, at) || job.Pending != nil {
			t.Fatal("unsent create survived SessionEnd")
		}
		job.queue(claimCreate, at)
		if job.prepare(false, at.Add(600*time.Second)) || job.Pending != nil {
			t.Fatal("unsent create survived the write age limit")
		}
		job.queue(claimCreate, at)
		job.Pending.Dispatched = true
		if job.prepare(true, at.Add(24*time.Hour)) || job.Pending != nil {
			t.Fatal("expired receipt key was retried")
		}
	})
	t.Run("renew expiry race", func(t *testing.T) {
		laterSource := ClaimSource{Root: "/checkout/nested", Scope: "."}
		job := claimJob{Source: source, WriteSource: laterSource, LastWrite: issued.ExpiresAt.Add(-time.Second), Lease: &issued}
		job.queue(claimRenew, job.LastWrite)
		if !job.prepare(false, issued.ExpiresAt) {
			t.Fatal("near-expiry renew did not dispatch")
		}
		job.finish(false, issued.ExpiresAt, issuedClaim{}, hubStatus(http.StatusNotFound))
		if job.Pending == nil || job.Pending.Type != claimCreate || job.Lease != nil || job.Source != laterSource {
			t.Fatal("renewal race did not queue a new lease using the write-time scope")
		}
	})
	t.Run("expired receipt unwinds to a newer write", func(t *testing.T) {
		laterSource := ClaimSource{Root: "/checkout/nested", Scope: "."}
		job := claimJob{Source: source, WriteSource: laterSource, LastWrite: issued.ExpiresAt.Add(-time.Second)}
		job.queue(claimCreate, at)
		key := job.Pending.RequestID
		job.finish(false, issued.ExpiresAt, issued, nil)
		if job.Pending == nil || job.Pending.Type != claimCreate || job.Pending.RequestID == key ||
			job.Source != laterSource || len(job.Prior) != 1 || job.Prior[0].Lease.ID != issued.ID || job.Prior[0].Source != source {
			t.Fatal("expired receipt did not preserve the prior lease and the newer write")
		}
	})
	t.Run("live receipt preserves a near-expiry write", func(t *testing.T) {
		for _, test := range []struct {
			name      string
			left      time.Duration
			ended     bool
			wantRenew bool
		}{
			{name: "inside window", left: 107 * time.Second, wantRenew: true},
			{name: "window boundary", left: 120 * time.Second, wantRenew: true},
			{name: "outside window at write", left: 121 * time.Second},
			{name: "ended", left: 107 * time.Second, ended: true},
		} {
			t.Run(test.name, func(t *testing.T) {
				job := claimJob{LastWrite: at, Source: source}
				job.queue(claimCreate, at)
				key := job.Pending.RequestID
				job.Pending.Dispatched = true
				job.finish(false, at, issuedClaim{}, errors.New("missing receipt"))
				job.LastWrite = issued.ExpiresAt.Add(-test.left)
				job.WriteSource = ClaimSource{Root: "/checkout/nested", Scope: "."}
				replayAt := job.LastWrite.Add(time.Second)
				if !job.prepare(test.ended, replayAt) || job.Pending.RequestID != key {
					t.Fatal("create replay lost its original key")
				}
				job.finish(test.ended, replayAt, issued, nil)
				if job.Lease == nil || *job.Lease != issued || job.Source != source {
					t.Fatal("replay did not preserve the original lease and source")
				}
				if test.wantRenew && (job.Pending == nil || job.Pending.Type != claimRenew) {
					t.Fatal("live receipt swallowed the newer near-expiry write")
				}
				if !test.wantRenew && job.Pending != nil {
					t.Fatal("receipt queued work without an open, qualifying write")
				}
			})
		}
	})
}
