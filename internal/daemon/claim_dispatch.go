package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/multiplexer-si/openplexer/internal/projects"
)

func (j claimJob) valid(binding ClaimBinding, name string) bool {
	if j.Binding != binding || binding.Epoch == "" || !claimIdentity(j.Vendor, j.Session) ||
		!claimPath(j.Path) || !filepath.IsAbs(j.Source.Root) || !filepath.IsAbs(j.WriteSource.Root) || j.LastWrite.IsZero() || j.name() != name {
		return false
	}
	if j.Lease != nil && (!hubID.MatchString(j.Lease.ID) || j.Lease.ExpiresAt.IsZero()) {
		return false
	}
	for _, prior := range j.Prior {
		if !hubID.MatchString(prior.Lease.ID) || prior.Lease.ExpiresAt.IsZero() || !filepath.IsAbs(prior.Source.Root) {
			return false
		}
	}
	if j.Pending == nil {
		return true
	}
	if !hubID.MatchString(j.Pending.RequestID) || j.Pending.CreatedAt.IsZero() {
		return false
	}
	switch j.Pending.Type {
	case claimCreate:
		return j.Lease == nil
	case claimRenew, claimRelease:
		return j.Lease != nil
	}
	return false
}

func flushClaims(ctx context.Context, home, user string, now func() time.Time) error {
	dir := filepath.Join(home, claimDir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var firstError error
	for _, entry := range entries {
		if ctx.Err() != nil {
			break
		}
		if entry.Type() != 0 || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if err := dispatchClaim(ctx, home, user, path, now); err != nil && firstError == nil {
			firstError = err
		}
	}
	return firstError
}

// withClaimJob takes the registry lock before the home lock on both sides
// of the request. No network work runs under either lock.
func withClaimJob(ctx context.Context, home, user, path string, use func(claimJob, claimSession) error) error {
	return projects.WithSessionRegistry(ctx, user, func(dir string) error {
		unlock, err := lockHomeFile(ctx, home, lockFile)
		if err != nil {
			return err
		}
		defer unlock()
		var job claimJob
		err = readClaimState(path, &job)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		binding, err := ReadClaimBinding(home)
		if err != nil {
			return err
		}
		if !job.valid(binding, filepath.Base(path)) {
			return os.Remove(path)
		}
		record, _, err := readClaimSession(dir, job.Vendor, job.Session)
		if err != nil {
			return err
		}
		if !slices.Contains(record.Homes, home) {
			return os.Remove(path)
		}
		return use(job, record)
	})
}

func dispatchClaim(ctx context.Context, home, user, path string, now func() time.Time) error {
	var sent claimJob
	var client hubClient
	err := withClaimJob(ctx, home, user, path, func(job claimJob, record claimSession) error {
		pending := job.Pending
		if !job.prepare(record.Ended, now().UTC()) {
			if job.Pending != pending {
				return saveClaimJob(path, job)
			}
			return nil
		}
		cfg, err := readConfig(home)
		if err != nil {
			return err
		}
		client, err = cfg.client()
		if err != nil {
			return err
		}
		job.Pending.Dispatched = true
		if err := saveClaimJob(path, job); err != nil {
			return err
		}
		sent = job
		return nil
	})
	if err != nil || sent.Pending == nil {
		return err
	}
	requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	lease, sentErr := client.sendClaim(requestCtx, sent)
	cancel()
	// The dispatched marker leaves an uncertain create recoverable if
	// shutdown prevents the result from being saved.
	return withClaimJob(ctx, home, user, path, func(job claimJob, record claimSession) error {
		if job.Binding != sent.Binding || job.Pending == nil || *job.Pending != *sent.Pending {
			return nil
		}
		job.finish(record.Ended, now().UTC(), lease, sentErr)
		return saveClaimJob(path, job)
	})
}

func (j *claimJob) prepare(ended bool, now time.Time) bool {
	if j.Pending != nil && j.Pending.Type == claimCreate && now.Sub(j.Pending.CreatedAt) >= claimReceiptLifetime {
		j.Pending = nil
		// A later write can use a new key once the old receipt is unavailable.
		if !ended && j.recent(now) {
			j.queueCreate(now)
		}
	}
	if ended {
		if j.Pending != nil && j.Pending.Type == claimCreate && j.Pending.Dispatched {
			return true
		}
		if j.Lease == nil {
			j.Pending = nil
			if len(j.Prior) == 0 {
				return false
			}
			prior := j.Prior[len(j.Prior)-1]
			j.Prior = j.Prior[:len(j.Prior)-1]
			j.Lease, j.Source = &prior.Lease, prior.Source
		}
		if j.Pending == nil || j.Pending.Type != claimRelease {
			j.queue(claimRelease, now)
		}
		return true
	}
	if j.Pending == nil {
		return false
	}
	if !j.recent(now) {
		if !j.Pending.Dispatched {
			j.Pending = nil
		}
		return false
	}
	return true
}

func (j claimJob) recent(now time.Time) bool {
	return now.Sub(j.LastWrite) < claimLifetime
}

func (j *claimJob) finish(ended bool, now time.Time, lease issuedClaim, err error) {
	var status hubStatus
	if err != nil && (!errors.As(err, &status) || status == http.StatusTooManyRequests || status >= 500) {
		return
	}
	operation := *j.Pending
	j.Pending = nil
	switch operation.Type {
	case claimCreate:
		if err == nil {
			j.Lease = &lease
			if !ended && j.LastWrite.After(operation.CreatedAt) && j.recent(now) {
				switch {
				case !lease.ExpiresAt.After(now):
					j.queueCreate(now)
				case lease.ExpiresAt.Sub(j.LastWrite) <= claimRenewWindow:
					j.queue(claimRenew, now)
				}
			}
		}
	case claimRenew:
		if err == nil {
			j.Lease = &lease
		}
		if status == http.StatusNotFound {
			j.Lease = nil
			if !ended && j.recent(now) {
				j.queueCreate(now)
			}
		}
	case claimRelease:
		j.Lease = nil
	}
}

func saveClaimJob(path string, job claimJob) error {
	if job.Pending == nil && job.Lease == nil && len(job.Prior) == 0 {
		return os.Remove(path)
	}
	return writeJSON(filepath.Dir(path), filepath.Base(path), job)
}

type claimAgentReply struct {
	ID     string `json:"id"`
	Vendor string `json:"vendor"`
	Parent string `json:"parent,omitempty"`
}

type claimLeaseReply struct {
	ID        string          `json:"id"`
	Room      string          `json:"room"`
	Member    string          `json:"on_behalf_of"`
	Agent     claimAgentReply `json:"agent"`
	Paths     []string        `json:"paths"`
	Intent    string          `json:"intent"`
	Mode      string          `json:"mode"`
	ExpiresAt time.Time       `json:"expires_at"`
}

func (h hubClient) sendClaim(ctx context.Context, job claimJob) (issuedClaim, error) {
	const intent = "editing this path"
	path, key := h.roomPath("claims"), ""
	var body any
	switch job.Pending.Type {
	case claimCreate:
		key = job.Pending.RequestID
		body = map[string]any{
			"agent": map[string]string{"id": job.Session, "vendor": job.Vendor},
			"item":  "hook write", "paths": []string{job.Path}, "intent": intent, "mode": "shared",
			"implicit": true, "ttl_seconds": int(claimLifetime / time.Second),
		}
	case claimRenew:
		path += "/" + job.Lease.ID + "/renew"
		body = map[string]any{"session_id": job.Session, "ttl_seconds": int(claimLifetime / time.Second)}
	case claimRelease:
		path += "/" + job.Lease.ID + "/release"
		body = map[string]string{"session_id": job.Session, "outcome": "session_end"}
	}
	text, err := json.Marshal(body)
	if err != nil {
		return issuedClaim{}, err
	}
	response, err := h.request(ctx, http.MethodPost, path, bytes.NewReader(text), "application/json", key)
	if err != nil {
		return issuedClaim{}, err
	}
	if job.Pending.Type == claimRelease {
		response.Body.Close()
		return issuedClaim{}, nil
	}
	data, err := readResponse(response, 1<<20)
	if err != nil {
		return issuedClaim{}, err
	}
	var lease claimLeaseReply
	if job.Pending.Type == claimCreate {
		var receipt struct {
			Granted   claimLeaseReply  `json:"granted"`
			Event     jsontext.Value   `json:"event"`
			Conflicts []jsontext.Value `json:"conflicts"`
		}
		err = jsonv2.Unmarshal(data, &receipt, jsonv2.RejectUnknownMembers(true))
		lease = receipt.Granted
	} else {
		err = jsonv2.Unmarshal(data, &lease, jsonv2.RejectUnknownMembers(true))
	}
	if err != nil || !hubID.MatchString(lease.ID) || lease.Room != h.project || lease.Member != h.member ||
		lease.Agent != (claimAgentReply{ID: h.member + "/" + job.Session, Vendor: job.Vendor}) ||
		!slices.Equal(lease.Paths, []string{job.Path}) || lease.Intent != intent || lease.Mode != "shared" || lease.ExpiresAt.IsZero() ||
		(job.Lease != nil && lease.ID != job.Lease.ID) {
		return issuedClaim{}, errors.New("invalid hub claim receipt")
	}
	return issuedClaim{ID: lease.ID, ExpiresAt: lease.ExpiresAt.UTC()}, nil
}

func pollClaims(ctx context.Context, home string, now func() time.Time, report func(error)) {
	user, err := os.UserHomeDir()
	if err != nil {
		return
	}
	home, _, err = projects.Directory(home)
	if err != nil {
		return
	}
	tick := time.NewTicker(RoomOutboxInterval)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if err := flushClaims(ctx, home, user, now); err != nil && ctx.Err() == nil {
				report(errors.New("could not process the Room claim outbox"))
			}
		case <-ctx.Done():
			return
		}
	}
}
