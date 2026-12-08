package hub

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestKeyedImplicitClaim(t *testing.T) {
	const id = "demo"
	s, token := roomStore(t, id, "member")
	now := time.Date(2026, 1, 15, 12, 0, 0, 250000000, time.UTC)
	s.now = func() time.Time { return now }
	h, path := s.Handler(), claimsURL(id)
	const body = `{"agent":{"id":"session","vendor":"codex"},"item":"work","paths":["src/main.go"],"intent":"edit","implicit":true}`
	const key = "write-1"
	send := func(body string, keys ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+token)
		for _, key := range keys {
			req.Header.Add("Idempotency-Key", key)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	t.Run("invalid inputs", func(t *testing.T) {
		for _, keys := range [][]string{{""}, {"same", "same"}, {"one,two"}, {string(bytes.Repeat([]byte("é"), 65))}} {
			w := send(body, keys...)
			if w.Code != 400 || w.Body.String() != "{\"error\":\"invalid idempotency key\"}\n" {
				t.Errorf("invalid key returned status %d, want the fixed 400 response", w.Code)
			}
		}
		for _, extra := range []string{`,"implicit":true`, `,"Implicit":true`, `,"extra":null`} {
			wantStatus(t, send(body[:len(body)-1]+extra+"}", key), 400)
		}
	})
	first := send(body, key)
	wantStatus(t, first, 200)
	var claim struct{ Granted lease }
	decode(t, first.Body.Bytes(), &claim)
	if !claim.Granted.ExpiresAt.Equal(now.Add(600 * time.Second)) {
		t.Fatal("implicit lease did not default to 600 seconds")
	}
	t.Run("replay and sweep", func(t *testing.T) {
		now = now.Add(600 * time.Second)
		reordered := body[:len(body)-1] + `,"ttl_seconds":600,"mode":"shared"}`
		retry := send(reordered, key)
		if retry.Code != 200 || !bytes.Equal(first.Body.Bytes(), retry.Body.Bytes()) {
			t.Errorf("keyed retry returned status %d with a different claim response", retry.Code)
		}
		mismatch := send(body[:len(body)-1]+`,"mode":"exclusive"}`, key)
		if mismatch.Code != 409 || mismatch.Body.String() != "{\"error\":\"idempotency key already used for a different claim\"}\n" {
			t.Errorf("changed request returned status %d, want the fixed 409 response", mismatch.Code)
		}
		if len(events(t, h, eventsURL(id), token)) != 2 {
			t.Fatal("keyed retries must leave only the original claim and the expiry release")
		}
	})
	t.Run("audit and receipt lifetime", func(t *testing.T) {
		if err := s.view(func(st *state) error {
			var actions []string
			for _, entry := range st.Audit {
				if entry.Target == "claim:"+claim.Granted.ID {
					actions = append(actions, entry.Action)
					if entry.AgentSessionID == nil || *entry.AgentSessionID != "member/session" ||
						entry.Meta["room_id"] != id || entry.Meta["event_id"] == "" ||
						(entry.ActorMemberID == nil) != (entry.Action == "claim.expired") {
						t.Error("claim audit attribution or event link differs from the Worker contract")
					}
				}
			}
			if len(actions) != 2 || actions[0] != "claim.created" || actions[1] != "claim.expired" {
				t.Errorf("audit actions = %v, want one create and one expiry", actions)
			}
			return nil
		}); err != nil {
			t.Fatal("could not read claim audit state")
		}
		now = now.Add(24*time.Hour - 600*time.Second)
		next := send(body, key)
		if next.Code != 200 || bytes.Equal(first.Body.Bytes(), next.Body.Bytes()) {
			t.Error("key should create a new claim at the 24-hour boundary")
		}
	})
}
