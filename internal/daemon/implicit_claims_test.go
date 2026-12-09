package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/multiplexer-si/openplexer/internal/projects"
)

type claimTransport func(*http.Request) (*http.Response, error)

func (send claimTransport) RoundTrip(r *http.Request) (*http.Response, error) { return send(r) }

func TestImplicitClaimBindingNormalizesOrigin(t *testing.T) {
	home, user := t.TempDir(), t.TempDir()
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	configure := func(origin string) {
		t.Helper()
		if err := writeJSON(home, configFile, map[string]any{
			"hub_url": origin, "project_id": "demo", "member_id": "ana",
			"token": strings.Repeat("A", 43), "room_context": true, "room_context_epoch": "epoch",
		}); err != nil {
			t.Fatal("could not seed hub home")
		}
	}
	configure("https://Hub.Example/")
	binding, err := ReadClaimBinding(home)
	if err != nil {
		t.Fatal("could not read the claim binding")
	}
	viewContext, err := ReadRoomContext(home)
	if err != nil || binding.Home != home || binding.RoomContext != viewContext {
		t.Fatal("claim binding disagrees with the home's Room context")
	}
	ctx := t.Context()
	if err := QueueImplicitClaims(ctx, user, "codex", "session", binding,
		ClaimSource{Root: user, Scope: "."}, []string{"file.go"}, now); err != nil {
		t.Fatal("could not queue the write")
	}

	configure("https://hub.example:443")
	old := hubHTTP
	t.Cleanup(func() { hubHTTP = old })
	var sent int
	hubHTTP = &http.Client{Transport: claimTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/rooms/demo/claims" {
			sent++
		}
		return &http.Response{StatusCode: http.StatusBadRequest, Body: http.NoBody}, nil
	})}
	if err := flushClaims(ctx, home, user, func() time.Time { return now }); err != nil {
		t.Fatal("could not drain the claim outbox")
	}
	if sent != 1 {
		t.Fatalf("sent %d claim creates after an equivalent origin change, want 1", sent)
	}
}

func TestClaimSessionEndSurvivesRegistryContention(t *testing.T) {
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
		return QueueImplicitClaims(ctx, user, "codex", "session", binding,
			ClaimSource{Root: user, Scope: "."}, []string{path}, now)
	}
	if err := queue("unsent.go"); err != nil {
		t.Fatal("could not queue initial write")
	}
	var endErr error
	if err := projects.WithSessionRegistry(ctx, user, func(string) error {
		endCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		endErr = EndClaimSession(endCtx, user, "codex", "session")
		return nil
	}); err != nil {
		t.Fatal("could not hold the registry lock")
	}
	old := hubHTTP
	t.Cleanup(func() { hubHTTP = old })
	hubHTTP = &http.Client{Transport: claimTransport(func(*http.Request) (*http.Response, error) {
		t.Error("daemon tried to dispatch an unsent create after SessionEnd")
		return &http.Response{StatusCode: http.StatusBadRequest, Body: http.NoBody}, nil
	})}
	if err := flushClaims(ctx, home, user, func() time.Time { return now }); err != nil {
		t.Fatal("could not drain the claim outbox")
	}
	if endErr != nil {
		t.Errorf("SessionEnd returned without durably recording the end: %v", endErr)
	}
	if err := queue("later.go"); err != nil {
		t.Fatal("could not check later writes")
	}
	if entries, err := os.ReadDir(filepath.Join(home, claimDir)); err != nil || len(entries) != 0 {
		t.Fatal("ended session left queued work after drain and a later write")
	}
}

func TestImplicitClaimLifecycle(t *testing.T) {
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
	source := ClaimSource{Root: t.TempDir(), Scope: "src"}
	ctx := t.Context()
	queue := func() {
		t.Helper()
		if err := QueueImplicitClaims(ctx, user, "codex", "session", binding, source,
			[]string{"src/file.go", "src/file.go", "src/glob[1].go", "/outside"}, now); err != nil {
			t.Fatal("could not queue the write")
		}
	}
	end := func() {
		t.Helper()
		if err := EndClaimSession(ctx, user, "codex", "session"); err != nil {
			t.Fatal("could not end the session")
		}
	}
	type sent struct {
		path, key string
		body      map[string]any
	}
	var requests []sent
	var status = http.StatusOK
	var expiry time.Time
	var requestHook func()
	old := hubHTTP
	t.Cleanup(func() { hubHTTP = old })
	hubHTTP = &http.Client{Transport: claimTransport(func(r *http.Request) (*http.Response, error) {
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("claim request was not JSON")
		}
		requests = append(requests, sent{r.URL.Path, r.Header.Get("Idempotency-Key"), body})
		if requestHook != nil {
			requestHook()
		}
		if status == 0 {
			return nil, errors.New("connection ended without a receipt")
		}
		lease := map[string]any{"id": "lease", "room": "demo", "on_behalf_of": "ana",
			"agent": map[string]string{"id": "ana/session", "vendor": "codex"},
			"paths": []string{"src/file.go"}, "intent": "editing this path", "mode": "shared", "expires_at": expiry}
		var value any = lease
		if r.URL.Path == "/api/v1/rooms/demo/claims" {
			value = map[string]any{"granted": lease, "conflicts": []any{}, "event": nil}
		}
		text, _ := json.Marshal(value)
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(string(text)))}, nil
	})}
	drain := func(want int) {
		t.Helper()
		if err := flushClaims(ctx, home, user, func() time.Time { return now }); err != nil {
			t.Fatal("could not drain the claim outbox")
		}
		if len(requests) != want {
			t.Fatalf("sent %d requests, want %d", len(requests), want)
		}
	}
	queue()
	queue()
	entries, err := os.ReadDir(filepath.Join(home, "room-claims"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("queued %d claims, want one safe singleton", len(entries))
	}
	expiry = now.Add(600 * time.Second)
	drain(1)
	first := requests[0]
	if first.key == "" || first.path != "/api/v1/rooms/demo/claims" || !reflect.DeepEqual(first.body, map[string]any{
		"agent": map[string]any{"id": "session", "vendor": "codex"}, "paths": []any{"src/file.go"},
		"item": "hook write", "intent": "editing this path", "mode": "shared", "implicit": true, "ttl_seconds": float64(600),
	}) {
		t.Fatal("claim request differs from the permitted singleton fields")
	}
	now = expiry.Add(-121 * time.Second)
	queue()
	drain(1)
	now = expiry.Add(-120 * time.Second)
	queue()
	source.Scope = "different"
	queue()
	expiry = now.Add(600 * time.Second)
	drain(2)
	renewal := requests[1]
	if renewal.path != first.path+"/lease/renew" || renewal.key != "" ||
		!reflect.DeepEqual(renewal.body, map[string]any{"session_id": "session", "ttl_seconds": float64(600)}) {
		t.Fatal("renewal did not use the same lease and raw session")
	}
	now = now.Add(time.Second)
	queue()
	drain(2)
	end()
	status = http.StatusServiceUnavailable
	drain(3)
	status = http.StatusNotFound
	drain(4)
	release := requests[3]
	if release.path != first.path+"/lease/release" || !reflect.DeepEqual(release.body,
		map[string]any{"session_id": "session", "outcome": "session_end"}) {
		t.Fatal("release did not use the saved lease and raw session")
	}
	queue()
	drain(4)
}
