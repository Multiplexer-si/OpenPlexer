package daemon

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/multiplexer-si/openplexer/internal/projects"
)

const (
	claimDir             = "room-claims"
	claimLifetime        = 600 * time.Second
	claimRenewWindow     = 120 * time.Second
	claimReceiptLifetime = 24 * time.Hour
	claimCreate          = "create"
	claimRenew           = "renew"
	claimRelease         = "release"
)

// ClaimBinding ties saved claim work to its home and Room context.
type ClaimBinding struct {
	Home string `json:"home"`
	RoomContext
}

// ClaimSource holds the write-time resolution of the hook-input directory.
type ClaimSource struct {
	Root  string `json:"root"`
	Scope string `json:"scope"`
}

type claimOperation struct {
	Type       string    `json:"type"`
	RequestID  string    `json:"request_id"`
	CreatedAt  time.Time `json:"created_at"`
	Dispatched bool      `json:"dispatched,omitempty"`
}

type issuedClaim struct {
	ID        string    `json:"id"`
	ExpiresAt time.Time `json:"expires_at"`
}

type priorClaim struct {
	Lease  issuedClaim `json:"lease"`
	Source ClaimSource `json:"source"`
}

type claimJob struct {
	Binding     ClaimBinding    `json:"binding"`
	Source      ClaimSource     `json:"source"`
	WriteSource ClaimSource     `json:"write_source"`
	Vendor      string          `json:"vendor"`
	Session     string          `json:"session_id"`
	Path        string          `json:"path"`
	LastWrite   time.Time       `json:"last_write"`
	Pending     *claimOperation `json:"pending,omitempty"`
	Lease       *issuedClaim    `json:"lease,omitempty"`
	Prior       []priorClaim    `json:"prior,omitempty"`
}

type claimSession struct {
	Homes []string `json:"homes"`
	Ended bool     `json:"ended"`
}

type claimTouches struct {
	Paths     []string  `json:"paths"`
	LastTouch time.Time `json:"last_touch"`
}

// ReadClaimBinding reads local Room metadata. A disabled home has no epoch.
func ReadClaimBinding(home string) (ClaimBinding, error) {
	cfg, err := readConfig(home)
	if err != nil {
		return ClaimBinding{}, err
	}
	// Keep the home and routing metadata available for disabled Room context.
	binding := RoomBinding{Member: cfg.MemberID}
	if cfg.hasHubSettings() {
		client, err := cfg.client()
		if err != nil {
			return ClaimBinding{}, err
		}
		binding = client.roomBinding()
		if room, err := cfg.roomContext(binding); err == nil {
			return ClaimBinding{Home: home, RoomContext: room}, nil
		}
	}
	return ClaimBinding{Home: home, RoomContext: RoomContext{RoomBinding: binding}}, nil
}

func tupleName(parts ...string) string {
	// The tuple contains only strings and can always be encoded.
	text, _ := json.Marshal(parts)
	return fmt.Sprintf("%x.json", sha256.Sum256(text))
}

func (j claimJob) name() string {
	return tupleName(j.Binding.Epoch, j.Vendor, j.Session, j.Path)
}

func (j *claimJob) queue(kind string, now time.Time) {
	j.Pending = &claimOperation{Type: kind, RequestID: rand.Text(), CreatedAt: now.UTC()}
}

func (j *claimJob) queueCreate(now time.Time) {
	if j.Lease != nil {
		j.Prior = append(j.Prior, priorClaim{Lease: *j.Lease, Source: j.Source})
		j.Lease = nil
	}
	j.Source = j.WriteSource
	j.queue(claimCreate, now)
}

func claimIdentity(vendor, session string) bool {
	return (vendor == "claude-code" || vendor == "codex") && safeID(session)
}

func claimPath(path string) bool {
	return path != "." && len(path) <= 4096 && safeRelativePath(path) && !strings.ContainsAny(path, "*?[")
}

func readClaimState(path string, into any) error {
	text, err := projects.ReadPrivateState(path, 1<<20)
	if err != nil {
		return err
	}
	if json.Unmarshal(text, into, json.RejectUnknownMembers(true)) != nil {
		return errors.New("invalid local claim state")
	}
	return nil
}

func readClaimSession(dir, vendor, session string) (claimSession, string, error) {
	name := tupleName(vendor, session)
	records := filepath.Join(dir, "room-claim-sessions")
	var record claimSession
	if err := readClaimState(filepath.Join(records, name), &record); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return record, name, err
	}
	// The caller holds the registry lock. Writers publish markers atomically
	// without that lock. Once the record is ended, another marker for the
	// same session is redundant.
	path := filepath.Join(dir, projects.SessionEndDirectory, name)
	var ended bool
	if err := readClaimState(path, &ended); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return record, name, nil
		}
		return record, name, err
	}
	if !ended {
		return record, name, errors.New("invalid local session end")
	}
	if !record.Ended {
		record.Ended = true
		if err := writeJSON(records, name, record); err != nil {
			return record, name, err
		}
	}
	_ = os.Remove(path)
	return record, name, nil
}

// QueueImplicitClaims records successful writes under the registry and home
// locks. It performs no network I/O.
func QueueImplicitClaims(ctx context.Context, user, vendor, session string, binding ClaimBinding, source ClaimSource, paths []string, now time.Time) error {
	if binding.Epoch == "" || !claimIdentity(vendor, session) || !filepath.IsAbs(source.Root) {
		return nil
	}
	var eligible []string
	for _, path := range paths {
		if claimPath(path) && !slices.Contains(eligible, path) {
			eligible = append(eligible, path)
		}
	}
	if len(eligible) == 0 {
		return nil
	}
	return projects.WithSessionRegistry(ctx, user, func(dir string) error {
		unlock, err := lockHomeFile(ctx, binding.Home, lockFile)
		if err != nil {
			return err
		}
		defer unlock()
		current, err := ReadClaimBinding(binding.Home)
		if err != nil || current != binding {
			return err
		}
		record, name, err := readClaimSession(dir, vendor, session)
		if err != nil || record.Ended {
			return err
		}
		// Relevance describes writes that already happened. Publish it before
		// the participating home and any jobs that depend on it.
		now = now.UTC()
		if err := saveClaimTouches(binding, source, vendor, session, eligible, now); err != nil {
			return err
		}
		if !slices.Contains(record.Homes, binding.Home) {
			record.Homes = append(record.Homes, binding.Home)
			slices.Sort(record.Homes)
			if err := writeJSON(filepath.Join(dir, "room-claim-sessions"), name, record); err != nil {
				return err
			}
		}
		return saveClaimWrites(ctx, binding, source, vendor, session, eligible, now)
	})
}

func saveClaimWrites(ctx context.Context, binding ClaimBinding, source ClaimSource, vendor, session string, paths []string, now time.Time) error {
	dir := filepath.Join(binding.Home, claimDir)
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		job := claimJob{Binding: binding, Source: source, Vendor: vendor, Session: session, Path: path}
		name := job.name()
		var saved claimJob
		switch err := readClaimState(filepath.Join(dir, name), &saved); {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return err
		case saved.valid(binding, name):
			job = saved
		default:
			return errors.New("invalid local claim job")
		}
		job.LastWrite, job.WriteSource = now, source
		if job.Pending == nil {
			switch {
			case job.Lease == nil || !job.Lease.ExpiresAt.After(now):
				job.queueCreate(now)
			case job.Lease.ExpiresAt.Sub(now) <= claimRenewWindow:
				job.queue(claimRenew, now)
			}
		}
		if err := writeJSON(dir, name, job); err != nil {
			return err
		}
	}
	return nil
}

func saveClaimTouches(binding ClaimBinding, source ClaimSource, vendor, session string, paths []string, now time.Time) error {
	dir := filepath.Join(binding.Home, "room-sessions")
	name := tupleName(binding.Epoch, source.Root, vendor, session)
	var previous claimTouches
	err := readClaimState(filepath.Join(dir, name), &previous)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	result := claimTouches{LastTouch: now}
	for _, path := range paths {
		if len(result.Paths) == 128 {
			break
		}
		result.Paths = append(result.Paths, path)
	}
	if now.Sub(previous.LastTouch) < 24*time.Hour {
		for _, path := range previous.Paths {
			if len(result.Paths) == 128 {
				break
			}
			if claimPath(path) && !slices.Contains(result.Paths, path) {
				result.Paths = append(result.Paths, path)
			}
		}
	}
	return writeJSON(dir, name, result)
}

// EndClaimSession marks the session ended before the next daemon dispatch.
// Its saved home list stays authoritative across checkout changes.
func EndClaimSession(ctx context.Context, user, vendor, session string) error {
	if !claimIdentity(vendor, session) {
		return nil
	}
	ends, err := projects.PrepareSessionEndDirectory(user)
	if err != nil {
		return err
	}
	if err := writeJSON(ends, tupleName(vendor, session), true); err != nil {
		return err
	}
	// A contended registry can merge the durable end on its next access.
	err = projects.WithSessionRegistry(ctx, user, func(dir string) error {
		_, _, err := readClaimSession(dir, vendor, session)
		return err
	})
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return nil
	}
	return err
}
