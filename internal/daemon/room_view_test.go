package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/multiplexer-si/openplexer/internal/policy"
	"github.com/multiplexer-si/openplexer/internal/room"
)

const viewTestRoom = "prj-shop"

func enableRoomView(t *testing.T, home string) {
	t.Helper()
	on := true
	configure(t, home, Settings{RoomContext: &on})
}

func viewTestEvent(t *testing.T, project string, seq int64, kind, body string) room.Event {
	t.Helper()
	return viewTestEventAt(t, project, seq, kind, "invalid", body)
}

func viewTestEventAt(t *testing.T, project string, seq int64, kind, wireAt, body string) room.Event {
	t.Helper()
	raw := fmt.Sprintf(`{"seq":%d,"id":"e%d","mission":%q,"type":%q,"agent":{"id":"mem-ana/s1","vendor":"codex"},"on_behalf_of":"mem-ana","at":%q,"body":%s}`,
		seq, seq, project, kind, wireAt, body)
	ev, err := room.ParseEvent([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

func viewTestFrame(t *testing.T, ev room.Event) string {
	t.Helper()
	data, err := json.Marshal(room.EventMessage(ev))
	if err != nil {
		t.Fatal(err)
	}
	return string(data) + "\n"
}

func viewTestStream(frames string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {roomStreamType}},
		Body: io.NopCloser(strings.NewReader(frames)),
	}
}

func useViewTestStream(t *testing.T, stream func(*http.Request) *http.Response) {
	t.Helper()
	useHubTransport(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/stream") {
			return stream(r), nil
		}
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
	}))
}

func runViewTestStream(t *testing.T, home string, now time.Time, frames string, resume int64, wantOutput ...int64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	useViewTestStream(t, func(r *http.Request) *http.Response {
		if want := fmt.Sprintf("last_seq=%d", resume); r.URL.RawQuery != want {
			t.Errorf("stream requested %s, want %s", r.URL.RawQuery, want)
		}
		return viewTestStream(frames)
	})
	last := wantOutput[len(wantOutput)-1]
	var printed []int64
	if err := Run(ctx, home, func() time.Time { return now }, func(ev room.Event) error {
		printed = append(printed, ev.Seq())
		if ev.Seq() == last {
			cancel()
		}
		return nil
	}, func(error) {}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(printed, wantOutput) || viewTestCursor(t, home) != last {
		t.Fatalf("printed %v, want %v and cursor %d", printed, wantOutput, last)
	}
}

func viewTestCursor(t *testing.T, home string) int64 {
	t.Helper()
	var cursor roomCursor
	decode(t, readFile(t, filepath.Join(home, roomCursorFile)), &cursor)
	return cursor.LastSeq
}

func viewTestSnapshot(t *testing.T, home string) RoomView {
	t.Helper()
	binding, err := ReadRoomContext(home)
	if err != nil {
		t.Fatal(err)
	}
	view, err := ReadRoomView(t.Context(), home, binding, loadedAt)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func TestRoomViewRebuildMatchesReplay(t *testing.T) {
	for _, start := range []string{"missing", "corrupt", "wrong epoch"} {
		t.Run(start, func(t *testing.T) {
			home := t.TempDir()
			serviceTestHome(t, home)
			enableRoomView(t, home)
			if err := writeJSON(home, roomCursorFile, roomCursor{LastSeq: 5}); err != nil {
				t.Fatal(err)
			}
			switch start {
			case "corrupt":
				if err := writeFile(home, "room-view.json", []byte("{")); err != nil {
					t.Fatal(err)
				}
			case "wrong epoch":
				if err := writeJSON(home, "room-view.json", map[string]any{
					"version": 1, "epoch": "old", "room": viewTestRoom, "view_id": "old",
					"last_seq": 5, "saved_at": loadedAt, "decisions": []any{}, "claims": []any{},
					"conversation": []any{}, "removals": []any{},
				}); err != nil {
					t.Fatal(err)
				}
			}

			old := viewTestEvent(t, viewTestRoom, 1, "decision", `{"title":"old","detail":"prior"}`)
			claim := viewTestEvent(t, viewTestRoom, 4, "claim", `{"ttl_seconds":3600,"item":"auth","intent":"edit","paths":["auth/**"],"implicit":true}`)
			newDecision := viewTestEvent(t, viewTestRoom, 7, "decision", `{"title":"new","detail":"replacement","supersedes":"e1"}`)
			foreign := viewTestEvent(t, "other", 20, "human", `{"text":"other Room"}`)
			skip := strings.Replace(viewTestFrame(t, viewTestEvent(t, viewTestRoom, 5, "human", `{"text":"skip"}`)), `"type":"human"`, `"type":"unrecognized"`, 1)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			useViewTestStream(t, func(r *http.Request) *http.Response {
				if r.URL.RawQuery != "last_seq=0" {
					t.Errorf("rebuild requested %s, want sequence zero", r.URL.RawQuery)
					cancel()
				}
				return viewTestStream(viewTestFrame(t, foreign) + viewTestFrame(t, old) + viewTestFrame(t, old) + viewTestFrame(t, claim) +
					skip + viewTestFrame(t, newDecision))
			})
			var printed []int64
			err := Run(ctx, home, func() time.Time { return loadedAt }, func(ev room.Event) error {
				printed = append(printed, ev.Seq())
				if got := viewTestCursor(t, home); got != 5 {
					t.Errorf("foreground cursor during output = %d, want 5", got)
				}
				if ev.Seq() == 7 {
					view := viewTestSnapshot(t, home)
					if view.LastSeq != 5 {
						t.Errorf("replay prefix through %d, want 5 with counted skip", view.LastSeq)
					}
					cancel()
				}
				return nil
			}, func(error) {})
			if err != nil || !slices.Equal(printed, []int64{7}) || viewTestCursor(t, home) != 7 {
				t.Fatalf("run = %v, printed %v, want only sequence 7", err, printed)
			}
			view := viewTestSnapshot(t, home)
			want := room.Projection{}
			for _, event := range []room.Event{old, claim} {
				want.Apply(room.ReceivedEvent{Event: event, ReceivedAt: loadedAt})
			}
			want.Advance(5)
			want.Apply(room.ReceivedEvent{Event: newDecision, ReceivedAt: loadedAt})
			binding, err := ReadRoomContext(home)
			if err != nil {
				t.Fatal(err)
			}
			file, err := openRoomView(home)
			if err != nil {
				t.Fatal(err)
			}
			saved, err := decodeRoomView(file, binding)
			if err != nil {
				t.Fatal(err)
			}
			got, gotErr := jsonv2.Marshal(saved.Projection)
			expected, wantErr := jsonv2.Marshal(want)
			if gotErr != nil || wantErr != nil || !bytes.Equal(got, expected) || view.ViewID == "" || view.ViewID == "old" {
				t.Fatal("stored view differs from replay")
			}
			stat, err := os.Stat(filepath.Join(home, "room-view.json"))
			if err != nil || stat.Mode().Perm() != 0o600 {
				t.Fatal("snapshot must be private")
			}

			ctx, cancel = context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			useViewTestStream(t, func(r *http.Request) *http.Response {
				if r.URL.RawQuery != "last_seq=7" {
					t.Errorf("saved projection resumed from %s", r.URL.RawQuery)
				}
				cancel()
				return viewTestStream("")
			})
			if err := Run(ctx, home, time.Now, nil, func(error) {}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRoomViewRebuildsWhenQuestionAnsweredBitIsMissing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	serviceTestHome(t, home)
	enableRoomView(t, home)
	question := viewTestEvent(t, viewTestRoom, 1, "question", `{"text":"first","addressed_to":"mem-ana","ack_required":true}`)
	answer := viewTestEvent(t, viewTestRoom, 2, "answer", `{"text":"answered","question_id":"e1"}`)
	open := viewTestEvent(t, viewTestRoom, 3, "question", `{"text":"second","addressed_to":"mem-ana","ack_required":true}`)
	frames := viewTestFrame(t, question) + viewTestFrame(t, answer) + viewTestFrame(t, open)
	useViewTestStream(t, func(*http.Request) *http.Response { return viewTestStream(frames) })
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := Run(ctx, home, func() time.Time { return loadedAt }, func(ev room.Event) error {
		if ev.Seq() == 3 {
			cancel()
		}
		return nil
	}, func(error) {}); err != nil {
		t.Fatal(err)
	}
	original := viewTestSnapshot(t, home)
	if got := original.OpenQuestions("mem-ana", loadedAt); len(got) != 1 || got[0].ID != "e3" {
		t.Fatal("the saved view must keep the answered question closed and the other question open")
	}
	binding, err := ReadRoomContext(home)
	if err != nil {
		t.Fatal(err)
	}
	saved := readFile(t, filepath.Join(home, roomViewFile))
	for _, replacement := range []string{
		`,"answered":null`, `,"Answered":true`, `,"answered":true,"answered":false`, `,"answered":true,"extra":true`, "",
	} {
		corrupt := bytes.Replace(saved, []byte(`,"answered":true`), []byte(replacement), 1)
		if bytes.Equal(corrupt, saved) {
			t.Fatal("snapshot did not store the true answered bit")
		}
		if err := writeFile(home, roomViewFile, corrupt); err != nil {
			t.Fatal(err)
		}
		if view, err := ReadRoomView(t.Context(), home, binding, loadedAt); err == nil {
			t.Errorf("accepted a corrupt answered bit and returned %d open questions", len(view.OpenQuestions("mem-ana", loadedAt)))
		}
	}

	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	next := viewTestFrame(t, viewTestEvent(t, viewTestRoom, 4, "status", `{"summary":"next"}`))
	useViewTestStream(t, func(r *http.Request) *http.Response {
		if r.URL.RawQuery != "last_seq=0" {
			t.Errorf("restart requested %s, want sequence zero", r.URL.RawQuery)
		}
		return viewTestStream(frames + next)
	})
	var printed []int64
	if err := Run(ctx, home, func() time.Time { return loadedAt }, func(ev room.Event) error {
		printed = append(printed, ev.Seq())
		if ev.Seq() == 4 {
			stop()
		}
		return nil
	}, func(error) {}); err != nil {
		t.Fatal(err)
	}
	rebuilt := viewTestSnapshot(t, home)
	if rebuilt.ViewID == original.ViewID || rebuilt.LastSeq != 4 || !slices.Equal(printed, []int64{4}) {
		t.Errorf("restart must write a fresh view through 4 and print only 4, printed %v", printed)
	}
	if got := rebuilt.OpenQuestions("mem-ana", loadedAt); len(got) != 1 || got[0].ID != "e3" {
		t.Error("replay did not restore the closed and open questions")
	}
}

func TestRoomViewRebuildsWhenQuestionAnsweredBitDisagrees(t *testing.T) {
	for _, test := range []struct {
		name         string
		questionSeq  int64
		answerTarget string
		answered     bool
	}{
		{name: "later answer", questionSeq: 1, answerTarget: "e1", answered: true},
		{name: "no matching answer", questionSeq: 1, answerTarget: "other"},
		{name: "earlier answer", questionSeq: 2, answerTarget: "e2"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			home := t.TempDir()
			serviceTestHome(t, home)
			enableRoomView(t, home)
			question := viewTestEvent(t, viewTestRoom, test.questionSeq, "question", `{"text":"review?","addressed_to":"mem-ana","ack_required":true}`)
			answer := viewTestEvent(t, viewTestRoom, 3-test.questionSeq, "answer", fmt.Sprintf(`{"text":"yes","question_id":%q}`, test.answerTarget))
			first, second := question, answer
			if test.questionSeq == 2 {
				first, second = answer, question
			}
			claim := viewTestEvent(t, viewTestRoom, 3, "claim", `{"item":"work","intent":"edit","paths":["src/**"],"ttl_seconds":60}`)
			frames := viewTestFrame(t, first) + viewTestFrame(t, second) + viewTestFrame(t, claim)
			runViewTestStream(t, home, loadedAt, frames, 0, 1, 2, 3)
			original := viewTestSnapshot(t, home)
			checkQuestions := func(view RoomView) {
				t.Helper()
				open := view.OpenQuestions("mem-ana", loadedAt)
				if test.answered && len(open) != 0 || !test.answered && (len(open) != 1 || open[0].ID != question.ID()) {
					t.Errorf("view returned %d open questions for answered=%t", len(open), test.answered)
				}
			}
			checkQuestions(original)
			binding, err := ReadRoomContext(home)
			if err != nil {
				t.Fatal(err)
			}
			saved := readFile(t, filepath.Join(home, roomViewFile))
			field := `,"ack_required":true,"answered":%t`
			corrupt := bytes.Replace(saved, fmt.Appendf(nil, field, test.answered), fmt.Appendf(nil, field, !test.answered), 1)
			if bytes.Equal(corrupt, saved) {
				t.Fatal("snapshot did not store the question's answered bit")
			}
			if err := writeFile(home, roomViewFile, corrupt); err != nil {
				t.Fatal(err)
			}
			if view, err := ReadRoomView(t.Context(), home, binding, loadedAt); err == nil {
				t.Errorf("accepted answered=%t and returned %d open questions", !test.answered, len(view.OpenQuestions("mem-ana", loadedAt)))
			}

			next := viewTestFrame(t, viewTestEvent(t, viewTestRoom, 4, "status", `{"summary":"next"}`))
			runViewTestStream(t, home, loadedAt, frames+next, 0, 4)
			rebuilt := viewTestSnapshot(t, home)
			if rebuilt.ViewID == original.ViewID || rebuilt.LastSeq != 4 {
				t.Error("restart did not save a fresh view through sequence 4")
			}
			checkQuestions(rebuilt)
		})
	}
}

func TestRoomViewRestartsAtCommitBoundaries(t *testing.T) {
	for _, cut := range []string{"foreground output", "cursor rename", "view rename"} {
		t.Run(cut, func(t *testing.T) {
			home := t.TempDir()
			serviceTestHome(t, home)
			enableRoomView(t, home)
			if err := writeJSON(home, roomCursorFile, roomCursor{LastSeq: 1}); err != nil {
				t.Fatal(err)
			}
			first := viewTestEvent(t, viewTestRoom, 1, "decision", `{"title":"old","detail":"prior"}`)
			second := viewTestEvent(t, viewTestRoom, 2, "decision", `{"title":"new","detail":"replacement","supersedes":"e1"}`)
			third := viewTestEvent(t, viewTestRoom, 3, "decision", `{"title":"last","detail":"latest"}`)
			failure := errors.New("foreground output unavailable")
			blockedName := map[string]string{"cursor rename": roomCursorFile, "view rename": "room-view.json"}[cut]
			blocked := filepath.Join(home, blockedName)
			firstAndSecond := viewTestFrame(t, first) + viewTestFrame(t, second)
			useViewTestStream(t, func(r *http.Request) *http.Response {
				return viewTestStream(firstAndSecond)
			})
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			err := Run(ctx, home, func() time.Time { return loadedAt }, func(ev room.Event) error {
				if ev.Seq() != 2 {
					return fmt.Errorf("printed replay sequence %d", ev.Seq())
				}
				if cut == "foreground output" {
					return failure
				}
				if err := os.Rename(blocked, blocked+".previous"); err != nil {
					return err
				}
				return os.Mkdir(blocked, 0o700)
			}, func(error) {})
			var local *deliveryError
			if !errors.As(err, &local) || cut == "foreground output" && local.error != failure {
				t.Fatalf("receive loop should stop on %s, got %v", cut, err)
			}
			if blockedName != "" {
				if err := os.Remove(blocked); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(blocked+".previous", blocked); err != nil {
					t.Fatal(err)
				}
			}
			wantCursor := int64(1)
			wantPrinted := []int64{2, 3}
			if cut == "view rename" {
				wantCursor = 2
				wantPrinted = []int64{3}
			}
			if got := viewTestCursor(t, home); got != wantCursor {
				t.Fatalf("cursor after %s = %d, want %d", cut, got, wantCursor)
			}
			if view := viewTestSnapshot(t, home); view.LastSeq != 1 || len(view.Decisions) != 1 || view.Decisions[0].ID != "e1" {
				t.Fatal("partially advanced snapshot replaced the prior prefix")
			}
			ctx, cancel = context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			useViewTestStream(t, func(r *http.Request) *http.Response {
				if r.URL.RawQuery != "last_seq=1" {
					t.Errorf("restart requested %s, want prior view sequence", r.URL.RawQuery)
				}
				return viewTestStream(viewTestFrame(t, second) + viewTestFrame(t, third))
			})
			var printed []int64
			err = Run(ctx, home, func() time.Time { return loadedAt }, func(ev room.Event) error {
				printed = append(printed, ev.Seq())
				if ev.Seq() == 3 {
					cancel()
				}
				return nil
			}, func(error) {})
			if err != nil || !slices.Equal(printed, wantPrinted) || viewTestSnapshot(t, home).LastSeq != 3 {
				t.Fatalf("restart = %v, printed %v, want %v", err, printed, wantPrinted)
			}
		})
	}
}

func TestRoomViewEpochRotationDuringOutput(t *testing.T) {
	home, now, _, _ := ageHub(t)
	gate := open(t, home, now())
	if _, err := gate.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Keep the policy confirmed. The writer must not hold the home lock for
	// the hook's policy decision and durable audit append.
	enableRoomView(t, home)
	if err := writeJSON(home, roomCursorFile, roomCursor{LastSeq: 1}); err != nil {
		t.Fatal(err)
	}
	old, err := ReadRoomContext(home)
	if err != nil {
		t.Fatal(err)
	}
	ev := viewTestEvent(t, viewTestRoom, 2, "decision", `{"title":"rotate","detail":"printed twice"}`)
	frame := viewTestFrame(t, ev)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	requests := 0
	useViewTestStream(t, func(r *http.Request) *http.Response {
		requests++
		if r.URL.RawQuery != "last_seq=0" || viewTestCursor(t, home) != 1 {
			t.Error("epoch replay used an advanced cursor")
		}
		return viewTestStream(frame)
	})
	blocked, resume := make(chan struct{}), make(chan struct{})
	defer func() {
		if resume != nil {
			close(resume)
		}
	}()
	unblock := resume
	done := make(chan error, 1)
	var printed []int64
	go func() {
		done <- Run(ctx, home, now, func(ev room.Event) error {
			printed = append(printed, ev.Seq())
			if len(printed) == 1 {
				close(blocked)
				<-unblock
			} else {
				cancel()
			}
			return nil
		}, func(error) {})
	}()
	select {
	case <-blocked:
	case <-ctx.Done():
		t.Fatal("foreground output did not begin")
	}
	hookCtx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	hook, err := OpenForHook(hookCtx, home, now)
	if err != nil {
		t.Fatal(err)
	}
	verdict, err := hook.DecideContext(hookCtx, "codex", policy.Query{Action: policy.Write, Path: "src/app.ts"})
	result, _ := verdict.Result()
	if err != nil || result.Decision != policy.Allow {
		t.Fatalf("policy write during foreground output = %s, %v", result.Decision, err)
	}
	if !strings.Contains(string(readFile(t, filepath.Join(home, auditFile))), "src/app.ts") {
		t.Fatal("covered write was not audited while output was blocked")
	}
	configure(t, home, Settings{Token: strings.Repeat("Q", 43)})
	current, err := ReadRoomContext(home)
	if err != nil || old.Epoch == current.Epoch {
		t.Fatal("credential rotation did not change the epoch")
	}
	close(resume)
	resume = nil
	err = <-done
	if err != nil || requests != 2 || !slices.Equal(printed, []int64{2, 2}) || viewTestCursor(t, home) != 2 {
		t.Fatalf("reconnect = %v, %d requests, printed %v, want [2 2]", err, requests, printed)
	}
}

func TestRoomViewAuthorizationAndHookRead(t *testing.T) {
	for _, auth := range []string{"HTTP", "stream"} {
		t.Run(auth, func(t *testing.T) {
			home := t.TempDir()
			serviceTestHome(t, home)
			enableRoomView(t, home)
			ev := viewTestEvent(t, viewTestRoom, 1, "claim", `{"ttl_seconds":1,"item":"work","intent":"edit","paths":["src/**"]}`)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			requests := 0
			var originalID string
			useViewTestStream(t, func(r *http.Request) *http.Response {
				requests++
				switch requests {
				case 1:
					return viewTestStream(viewTestFrame(t, ev))
				case 2:
					view := viewTestSnapshot(t, home)
					originalID = view.ViewID
					binding, err := ReadRoomContext(home)
					if err != nil {
						t.Fatal(err)
					}
					start := time.Now()
					readCtx, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
					defer stop()
					expired, err := ReadRoomView(readCtx, home, binding, loadedAt.Add(time.Second))
					if err != nil || len(view.Claims) != 1 || len(expired.Claims) != 0 || time.Since(start) >= 100*time.Millisecond {
						t.Error("hook read did not return the local view with read-time expiry within its budget")
					}
					if auth == "HTTP" {
						return &http.Response{StatusCode: http.StatusUnauthorized, Body: http.NoBody}
					}
					return viewTestStream(fmt.Sprintf(`{"v":1,"type":"error","room":%q,"sender":{"id":"hub","kind":"server"},"payload":{"code":"unauthorized","message":"revoked"}}`+"\n", viewTestRoom))
				case 3:
					if _, err := os.Stat(filepath.Join(home, "room-view.json")); !errors.Is(err, os.ErrNotExist) || r.URL.RawQuery != "last_seq=0" {
						t.Error("unauthorized stream left its snapshot available")
					}
					if auth == "HTTP" {
						return viewTestStream("\n")
					}
					return viewTestStream(viewTestFrame(t, ev))
				default:
					cancel()
					return viewTestStream("")
				}
			})
			var output []int64
			err := Run(ctx, home, func() time.Time { return loadedAt }, func(ev room.Event) error {
				output = append(output, ev.Seq())
				return nil
			}, func(error) {})
			view := viewTestSnapshot(t, home)
			wantSeq := int64(1)
			if auth == "HTTP" {
				wantSeq = 0 // A heartbeat can publish an empty replay prefix.
			}
			if err != nil || !slices.Equal(output, []int64{1}) || view.ViewID == originalID || view.LastSeq != wantSeq ||
				viewTestCursor(t, home) != 1 {
				t.Fatalf("reauthentication = %v, printed %v, want a rebuilt projection with no repeated output", err, output)
			}
		})
	}
}

func TestRoomViewSnapshotStrictAndBounded(t *testing.T) {
	home := t.TempDir()
	serviceTestHome(t, home)
	enableRoomView(t, home)
	binding, err := ReadRoomContext(home)
	if err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf(`{"version":1,"epoch":%q,"view_id":"v","room":"prj-shop","last_seq":0,"saved_at":"2026-01-15T12:00:00Z","decisions":[],"claims":[],"conversation":[],"removals":[]}`, binding.Epoch)
	for _, edit := range []string{
		strings.Replace(base, `"last_seq":0`, `"Last_seq":0`, 1),
		strings.Replace(base, `"last_seq":0`, `"last_seq":0,"last_seq":0`, 1),
		strings.Replace(base, `"claims":[]`, `"claims":null`, 1),
		strings.Replace(base, `"claims":[]`, `"claims":[{"Unknown":"value"}]`, 1),
		strings.Replace(base, `"claims":[]`, `"claims":[{}]`, 1),
	} {
		if err := writeFile(home, "room-view.json", []byte(edit)); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadRoomView(t.Context(), home, binding, loadedAt); err == nil {
			t.Fatal("loaded a malformed view")
		}
	}
	if err := writeFile(home, "room-view.json", []byte(base)); err != nil {
		t.Fatal(err)
	}
	if view, err := ReadRoomView(t.Context(), home, binding, loadedAt); err != nil || view.ViewID != "v" {
		t.Fatal("valid local view is unavailable")
	}
	lock, err := lockHome(home)
	if err != nil {
		t.Fatal(err)
	}
	defer lock()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := ReadRoomView(ctx, home, binding, loadedAt); err == nil || time.Since(start) >= 100*time.Millisecond {
		t.Fatal("contended view read did not return within the hook budget")
	}
}

func TestRoomViewStoresLargestV1ClaimExpiry(t *testing.T) {
	home := t.TempDir()
	serviceTestHome(t, home)
	enableRoomView(t, home)
	ev := viewTestEvent(t, viewTestRoom, 1, "claim", `{"item":"work","paths":["src/**"],"intent":"edit","ttl_seconds":9007199254740991}`)
	useViewTestStream(t, func(*http.Request) *http.Response {
		return viewTestStream(viewTestFrame(t, ev))
	})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := Run(ctx, home, func() time.Time { return loadedAt }, func(room.Event) error {
		cancel()
		return nil
	}, func(error) {}); err != nil {
		t.Fatal(err)
	}
	view := viewTestSnapshot(t, home)
	expiry := loadedAt.UnixMilli() + 9007199254740991*1000
	if len(view.Claims) != 1 || view.Claims[0].ExpiresAt.UnixMilli() != expiry {
		t.Fatal("stored view lost the largest valid v1 claim expiry")
	}
}

func TestRoomViewRebuildsWhenClaimExpiryDisagrees(t *testing.T) {
	for _, test := range []struct {
		name, wireAt, stored, corrupt string
		expiresAt                     time.Time
	}{
		{
			name: "wire time crossing into UTC year 10000", wireAt: "9999-12-31T22:59:59.123456789-01:00",
			stored: `"nanoseconds":123000000`, corrupt: `"nanoseconds":123000001`,
			expiresAt: time.Date(10000, 1, 1, 0, 0, 0, 123000000, time.UTC),
		},
		{
			name: "arrival fallback", wireAt: "invalid",
			stored: `"expires_at":"2026-01-15T12:00:01.123Z"`, corrupt: `"expires_at":"2026-01-15T12:00:01.123000001Z"`,
			expiresAt: loadedAt.Add(time.Second + 123*time.Millisecond),
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			home := t.TempDir()
			serviceTestHome(t, home)
			enableRoomView(t, home)
			arrival := loadedAt.Add(123456789 * time.Nanosecond)
			claim := viewTestEventAt(t, viewTestRoom, 1, "claim", test.wireAt, `{"item":"work","intent":"edit","paths":["src/**"],"ttl_seconds":1}`)
			frame := viewTestFrame(t, claim)
			runViewTestStream(t, home, arrival, frame, 0, 1)
			binding, err := ReadRoomContext(home)
			if err != nil {
				t.Fatal(err)
			}
			intact, err := ReadRoomView(t.Context(), home, binding, test.expiresAt.Add(-time.Nanosecond))
			if err != nil || len(intact.Claims) != 1 || !intact.Claims[0].ExpiresAt.Equal(test.expiresAt) {
				t.Fatal("intact view did not return the claim just before its expected expiry")
			}
			if expired, err := ReadRoomView(t.Context(), home, binding, test.expiresAt); err != nil || len(expired.Claims) != 0 {
				t.Fatal("intact view did not hide the claim at exact expiry")
			}
			saved := readFile(t, filepath.Join(home, roomViewFile))
			corrupt := bytes.Replace(saved, []byte(test.stored), []byte(test.corrupt), 1)
			if bytes.Equal(corrupt, saved) {
				t.Fatal("snapshot did not store the expected claim expiry")
			}
			if err := writeFile(home, roomViewFile, corrupt); err != nil {
				t.Fatal(err)
			}
			if view, err := ReadRoomView(t.Context(), home, binding, test.expiresAt); err == nil {
				t.Errorf("accepted a one-nanosecond expiry mismatch and returned %d claims at exact expiry", len(view.Claims))
			}

			next := viewTestFrame(t, viewTestEvent(t, viewTestRoom, 2, "status", `{"summary":"next"}`))
			runViewTestStream(t, home, arrival, frame+next, 0, 2)
			rebuilt, err := ReadRoomView(t.Context(), home, binding, test.expiresAt)
			if err != nil || rebuilt.ViewID == intact.ViewID || rebuilt.LastSeq != 2 || len(rebuilt.Claims) != 0 {
				t.Error("restart did not save a fresh view through sequence 2 with the claim expired")
			}
		})
	}
}

func TestRoomViewPreservesDecisionTimeOutsideFourDigitUTCYears(t *testing.T) {
	for _, wireAt := range []string{"9999-12-31T23:59:59.123456789-01:00", "0000-01-01T00:00:00.123456789+01:00"} {
		t.Run(wireAt, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			home := t.TempDir()
			serviceTestHome(t, home)
			enableRoomView(t, home)
			ev, err := room.ParseEvent([]byte(fmt.Sprintf(`{"seq":1,"id":"decision","mission":%q,"type":"decision","agent":{"id":"mem-ana/s1","vendor":"codex"},"on_behalf_of":"mem-ana","at":%q,"body":{"title":"choice","detail":"settled"}}`, viewTestRoom, wireAt)))
			if err != nil {
				t.Fatal(err)
			}
			wantAt, err := time.Parse(time.RFC3339Nano, wireAt)
			if err != nil {
				t.Fatal(err)
			}
			replayed := room.DecisionsInForce([]room.ReceivedEvent{{Event: ev, ReceivedAt: loadedAt}})
			if len(replayed) != 1 || replayed[0].At != wantAt.UTC() {
				t.Fatal("replay did not preserve the event time in UTC")
			}
			useViewTestStream(t, func(*http.Request) *http.Response { return viewTestStream(viewTestFrame(t, ev)) })
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			if err := Run(ctx, home, func() time.Time { return loadedAt }, func(room.Event) error {
				cancel()
				return nil
			}, func(error) {}); err != nil {
				t.Fatal(err)
			}
			view := viewTestSnapshot(t, home)
			if len(view.Decisions) != 1 {
				t.Fatal("snapshot must contain the decision")
			}
			if got, want := view.Decisions[0].At, replayed[0].At; got != want {
				t.Errorf("stored time = %v, want %v from replay", got, want)
			}
		})
	}
}

func TestRoomContextOffResumesOnlyItsForegroundCursor(t *testing.T) {
	for _, bind := range []bool{true, false} {
		t.Run(fmt.Sprint(bind), func(t *testing.T) {
			home := t.TempDir()
			serviceTestHome(t, home)
			cfg, err := readConfig(home)
			if err != nil {
				t.Fatal(err)
			}
			client, err := cfg.client()
			if err != nil {
				t.Fatal(err)
			}
			binding := client.roomBinding()
			seed := roomCursor{LastSeq: 7, RoomBinding: binding}
			if !bind {
				seed.Member = "different-member"
			}
			if err := writeJSON(home, roomCursorFile, seed); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			ev := viewTestEvent(t, viewTestRoom, 8, "decision", `{"title":"new","detail":"latest"}`)
			useViewTestStream(t, func(r *http.Request) *http.Response {
				want := "last_seq=7"
				if !bind {
					want = "last_seq=0"
				}
				if r.URL.RawQuery != want {
					t.Errorf("resume requested %s, want %s", r.URL.RawQuery, want)
				}
				return viewTestStream("\n" + viewTestFrame(t, ev))
			})
			if err := Run(ctx, home, time.Now, func(room.Event) error {
				cancel()
				return nil
			}, func(error) {}); err != nil {
				t.Fatal(err)
			}
			var stored roomCursor
			decode(t, readFile(t, filepath.Join(home, roomCursorFile)), &stored)
			if stored.LastSeq != 8 || stored.RoomBinding != binding {
				t.Fatal("foreground cursor did not record its own binding")
			}
			if _, err := os.Stat(filepath.Join(home, "room-view.json")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("the daemon saved a view for a disabled home")
			}
		})
	}
}
