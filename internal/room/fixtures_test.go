package room

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"
)

const specDir = "../../spec/room/v1"

type fixtureFile struct {
	Operation string        `json:"operation"`
	Schema    string        `json:"schema"`
	Cases     []fixtureCase `json:"cases"`
}

type fixtureCase struct {
	Name     string          `json:"name"`
	Input    json.RawMessage `json:"input"`
	Expected json.RawMessage `json:"expected"`
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func decodeStrict(t *testing.T, text []byte, into any) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(text))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		t.Fatalf("%s: %v", text, err)
	}
}

var validators = map[string]func(text []byte) error{
	"urn:openplexer:spec:room:v1:room-event": func(text []byte) error { _, err := ParseEvent(text); return err },
	"urn:openplexer:spec:room:v1:envelope":   validateEnvelope,
	"urn:openplexer:spec:room:v1:resume":     func(text []byte) error { _, err := parse(text, (*reader).resume); return err },
	"urn:openplexer:spec:room:v1:error":      func(text []byte) error { _, err := parse(text, (*reader).errorPayload); return err },
}

// The envelope schema checks the payload of an event and of no other message.
func validateEnvelope(text []byte) error {
	env, issues := readEnvelope(text)
	if len(issues) == 0 && env.typ == "event" {
		_, issues = env.event()
	}
	if len(issues) == 0 && !env.hasPayload {
		issues = []Issue{{Path: "payload", Reason: "is required"}}
	}
	if len(issues) > 0 {
		return &ValidationError{Issues: issues}
	}
	return nil
}

var operations = map[string]func(t *testing.T, file fixtureFile) func(t *testing.T, c fixtureCase){
	"validate": func(t *testing.T, file fixtureFile) func(*testing.T, fixtureCase) {
		validate, ok := validators[file.Schema]
		if !ok {
			t.Fatalf("no validator for the schema %s", file.Schema)
		}
		return func(t *testing.T, c fixtureCase) { runValidate(t, validate, c) }
	},
	"patterns-overlap":   func(*testing.T, fixtureFile) func(*testing.T, fixtureCase) { return runPatternsOverlap },
	"path-sets-overlap":  func(*testing.T, fixtureFile) func(*testing.T, fixtureCase) { return runPathSetsOverlap },
	"close-code":         func(*testing.T, fixtureFile) func(*testing.T, fixtureCase) { return runCloseCode },
	"deliver":            func(*testing.T, fixtureFile) func(*testing.T, fixtureCase) { return runDeliver },
	"decisions-in-force": func(*testing.T, fixtureFile) func(*testing.T, fixtureCase) { return runDecisionsInForce },
	"active-claims":      func(*testing.T, fixtureFile) func(*testing.T, fixtureCase) { return runActiveClaims },
	"validate-denial-time": func(*testing.T, fixtureFile) func(*testing.T, fixtureCase) {
		return runValidateDenialTime
	},
}

func TestFixtures(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join(specDir, "fixtures", "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("found no fixture under %s: %v", specDir, err)
	}
	for _, path := range paths {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			var file fixtureFile
			if err := json.Unmarshal(readFile(t, path), &file); err != nil || len(file.Cases) == 0 {
				t.Fatalf("%s: %d cases, %v", path, len(file.Cases), err)
			}
			prepare, ok := operations[file.Operation]
			if !ok {
				t.Fatalf("unknown operation %q", file.Operation)
			}
			run := prepare(t, file)
			for _, c := range file.Cases {
				t.Run(c.Name, func(t *testing.T) { run(t, c) })
			}
			t.Logf("%s: %d cases", name, len(file.Cases))
		})
	}
}

func runValidate(t *testing.T, validate func([]byte) error, c fixtureCase) {
	var expected struct {
		Valid *bool `json:"valid"`
	}
	decodeStrict(t, c.Expected, &expected)
	if expected.Valid == nil {
		t.Fatal("expected has no valid")
	}
	err := validate(c.Input)
	if valid := err == nil; valid != *expected.Valid {
		t.Fatalf("valid = %v, want %v (%v)", valid, *expected.Valid, err)
	}
	if err != nil {
		var invalid *ValidationError
		if !errors.As(err, &invalid) || len(invalid.Issues) == 0 {
			t.Fatalf("the error %q is not a ValidationError with an issue", err)
		}
		for _, issue := range invalid.Issues {
			if issue.Reason == "" {
				t.Errorf("the issue at %q has no reason", issue.Path)
			}
		}
	}
}

func runValidateDenialTime(t *testing.T, c fixtureCase) {
	var input struct {
		At   string          `json:"at"`
		Post json.RawMessage `json:"post"`
	}
	var expected struct{ Valid bool }
	decodeStrict(t, c.Input, &input)
	decodeStrict(t, c.Expected, &expected)
	received, err := time.Parse(TimestampLayout, input.At)
	if err != nil {
		t.Fatal(err)
	}
	post, err := ParseEventPost(input.Post)
	if err == nil {
		_, err = post.DenialDecidedAt(received)
	}
	if valid := err == nil; valid != expected.Valid {
		t.Fatalf("valid = %v, want %v (%v)", valid, expected.Valid, err)
	}
}

type overlapExpected struct {
	Overlap bool `json:"overlap"`
	Throws  bool `json:"throws"`
}

func (e overlapExpected) overlapsOrThrows() bool { return e.Overlap || e.Throws }

func runPatternsOverlap(t *testing.T, c fixtureCase) {
	var in struct{ A, B string }
	var want overlapExpected
	decodeStrict(t, c.Input, &in)
	decodeStrict(t, c.Expected, &want)
	if got := PatternsOverlap(in.A, in.B); got != want.overlapsOrThrows() {
		t.Errorf("PatternsOverlap = %v, want %v", got, want.overlapsOrThrows())
	}
	if got := PatternsOverlap(in.B, in.A); got != want.overlapsOrThrows() {
		t.Errorf("PatternsOverlap reversed = %v, want %v", got, want.overlapsOrThrows())
	}
}

func runPathSetsOverlap(t *testing.T, c fixtureCase) {
	var in struct{ A, B []string }
	var want overlapExpected
	decodeStrict(t, c.Input, &in)
	decodeStrict(t, c.Expected, &want)
	if got := PathsOverlap(in.A, in.B); got != want.overlapsOrThrows() {
		t.Errorf("PathsOverlap = %v, want %v", got, want.overlapsOrThrows())
	}
}

func runCloseCode(t *testing.T, c fixtureCase) {
	var in struct{ Code string }
	var want struct {
		CloseCode *int `json:"close_code"`
	}
	decodeStrict(t, c.Input, &in)
	decodeStrict(t, c.Expected, &want)
	keeps := 0
	if want.CloseCode == nil {
		want.CloseCode = &keeps
	}
	if got := ErrorCode(in.Code).CloseCode(); got != *want.CloseCode {
		t.Errorf("CloseCode = %d, want %d", got, *want.CloseCode)
	}
}

func statusEvent(t *testing.T, seq int64) Event {
	t.Helper()
	return mustEvent(t, `{"id":"evt","seq":`+strconv.FormatInt(seq, 10)+`,"mission":"mis","type":"status","agent":{"id":"a","vendor":"v"},"on_behalf_of":"m","at":"2026-01-15T12:00:00.000Z","body":{"summary":"s"}}`)
}

func runDeliver(t *testing.T, c fixtureCase) {
	var in struct {
		Since int64
		Steps []struct {
			Step string
			Seq  int64
		}
	}
	var want struct {
		LastSeq int64   `json:"last_seq"`
		Sent    []int64 `json:"sent"`
	}
	decodeStrict(t, c.Input, &in)
	decodeStrict(t, c.Expected, &want)
	s := Subscribe(in.Since)
	sent := []int64{}
	for _, step := range in.Steps {
		var out []Event
		switch step.Step {
		case "replay":
			out = s.Replay(statusEvent(t, step.Seq))
		case "live":
			out = s.Live(statusEvent(t, step.Seq))
		case "go-live":
			out = s.GoLive()
		default:
			t.Fatalf("unknown step %q", step.Step)
		}
		for _, ev := range out {
			sent = append(sent, ev.Seq())
		}
	}
	if !slices.Equal(sent, want.Sent) || s.LastSeq() != want.LastSeq {
		t.Errorf("sent %v, last_seq %d; want %v, %d", sent, s.LastSeq(), want.Sent, want.LastSeq)
	}
}

type claimRow struct {
	AgentSessionID string   `json:"agent_session_id"`
	AgentVendor    string   `json:"agent_vendor"`
	ClaimID        string   `json:"claim_id"`
	ExpiresAt      string   `json:"expires_at"`
	Intent         string   `json:"intent"`
	Paths          []string `json:"paths"`
}

func runActiveClaims(t *testing.T, c fixtureCase) {
	var in struct {
		Events     []json.RawMessage
		Now        string
		ReceivedAt []time.Time `json:"received_at"`
	}
	var want struct {
		Claims []claimRow `json:"claims"`
	}
	decodeStrict(t, c.Input, &in)
	decodeStrict(t, c.Expected, &want)
	now, err := time.Parse(time.RFC3339, in.Now)
	if err != nil {
		t.Fatal(err)
	}
	var events []ReceivedEvent
	for i, text := range in.Events {
		received := now
		if len(in.ReceivedAt) > 0 {
			received = in.ReceivedAt[i]
		}
		events = append(events, ReceivedEvent{Event: mustEvent(t, string(text)), ReceivedAt: received})
	}
	got := []claimRow{}
	for _, claim := range ActiveClaims(events, now) {
		got = append(got, claimRow{
			AgentSessionID: claim.AgentID,
			AgentVendor:    claim.Vendor,
			ClaimID:        claim.ClaimID,
			ExpiresAt:      claim.ExpiresAt.UTC().Format("2006-01-02T15:04:05.000Z"),
			Intent:         claim.Intent,
			Paths:          claim.Paths,
		})
	}
	if !reflect.DeepEqual(got, want.Claims) {
		t.Errorf("claims = %+v, want %+v", got, want.Claims)
	}
}

func runDecisionsInForce(t *testing.T, c fixtureCase) {
	var in struct {
		Events     []json.RawMessage
		ReceivedAt []time.Time `json:"received_at"`
	}
	var want struct {
		Decisions []Source `json:"decisions"`
	}
	decodeStrict(t, c.Input, &in)
	decodeStrict(t, c.Expected, &want)
	events := make([]ReceivedEvent, 0, len(in.Events))
	for i, text := range in.Events {
		var at time.Time
		if len(in.ReceivedAt) > 0 {
			at = in.ReceivedAt[i]
		}
		events = append(events, ReceivedEvent{Event: mustEvent(t, string(text)), ReceivedAt: at})
	}
	got := []Source{}
	for _, row := range DecisionsInForce(events) {
		got = append(got, row.Source)
	}
	if !slices.Equal(got, want.Decisions) {
		t.Errorf("decisions = %+v, want %+v", got, want.Decisions)
	}
}

func TestProjectionConversationAndRemovals(t *testing.T) {
	view := Projection{}
	at := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	add := func(seq int64, id, kind, body string) {
		t.Helper()
		event := mustEvent(t, fmt.Sprintf(`{"id":%q,"type":%q,"seq":%d,"mission":"mis","on_behalf_of":"member","agent":{"id":"wire","vendor":"codex"},"at":"bad","body":%s}`, id, kind, seq, body))
		view.Apply(ReceivedEvent{Event: event, ReceivedAt: at.Add(time.Duration(seq) * time.Second)})
	}
	add(1, "q", "question", `{"text":"Can we proceed?","ack_required":true,"addressed_to":"member"}`)
	add(2, "a", "answer", `{"text":"Yes","question_id":"q"}`)
	if len(view.Conversation) != 2 || !view.Conversation[0].Answered {
		t.Fatal("the question did not retain its answered bit")
	}
	for seq := int64(3); seq <= 129; seq++ {
		add(seq, fmt.Sprint(seq), "status", `{"summary":"working","unknown":"discard"}`)
	}
	if got := view.OpenQuestions("member", at.Add(time.Hour)); len(got) != 0 {
		t.Fatal("answered question served to hook")
	}
	if len(view.Conversation) != 128 || view.Conversation[0].ID == "q" {
		t.Fatal("conversation did not cap at 128 events")
	}
	add(130, "open", "question", `{"text":"Review?","ack_required":true,"addressed_to":"member"}`)
	add(131, "case", "question", `{"text":"Review?","ack_required":true,"addressed_to":"Member"}`)
	add(132, "no-ack", "question", `{"text":"Review?","addressed_to":"member"}`)
	add(133, "other", "answer", `{"text":"Yes","question_id":"different"}`)
	visible := view.OpenQuestions("member", at.Add(24*time.Hour+129*time.Second))
	if len(visible) != 1 || visible[0].ID != "open" || len(view.OpenQuestions("member", at.Add(24*time.Hour+130*time.Second))) != 0 {
		t.Fatal("question age or addressing did not match")
	}

	add(134, "old", "decision", `{"title":"old","detail":"detail","scope_paths":["src/**"]}`)
	add(135, "new", "decision", `{"title":"new","detail":"detail","supersedes":"old"}`)
	add(136, "claim-event", "claim", `{"claim_id":"","ttl_seconds":1,"item":"write","intent":"edit","paths":["src/x"],"mode":"shared","implicit":true}`)
	view.Advance(137)
	if len(view.Claims) != 1 || len(view.ClaimsAt(at.Add(137*time.Second))) != 0 {
		t.Fatal("expired claim should stay stored and leave the active view")
	}
	add(139, "release", "release", `{"claim_id":"","outcome":"expired"}`)
	if len(view.Claims) != 0 || len(view.Removals) != 2 || view.LastSeq != 139 {
		t.Fatal("replacement, counted skip, or release did not update view")
	}
	replaced, ended := view.Removals[0], view.Removals[1]
	if replaced.ID != "old" || replaced.Seq != 134 || replaced.Member != "member" || replaced.AgentID != "wire" ||
		replaced.ReplacementID != "new" || replaced.RemovalSeq != 135 || !slices.Equal(replaced.Paths, []string{"src/**"}) ||
		!replaced.RemovedAt.Equal(at.Add(135*time.Second)) {
		t.Fatal("replacement metadata does not match the prior decision")
	}
	if ended.ID != "claim-event" || ended.Seq != 136 || ended.RemovalSeq != 139 || ended.ClaimID == nil || *ended.ClaimID != "" ||
		ended.ExpiresAt == nil || !ended.ExpiresAt.Equal(at.Add(137*time.Second)) || !ended.RemovedAt.Equal(*ended.ExpiresAt) ||
		!slices.Equal(ended.Paths, []string{"src/x"}) {
		t.Fatal("release metadata does not match the prior claim and visible expiry")
	}
}
