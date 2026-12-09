package room

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

var displayExpiry = time.Date(2026, 12, 8, 0, 10, 0, 0, time.UTC)

func TestRoomDisplayFiltersAtProjectionAndRender(t *testing.T) {
	secret := "sk-" + strings.Repeat("x", 24)
	longSecret := strings.Repeat("a", 300) + " " + secret
	eventJSON, err := json.Marshal(map[string]any{
		"type": "decision", "id": "d", "seq": 4, "mission": "repo", "at": "2026-12-08T00:00:00.000Z",
		"on_behalf_of": secret, "agent": map[string]string{"id": secret + "/s", "vendor": "codex"},
		"body": map[string]any{
			"title": longSecret, "detail": "summary\nreturn value", "scope": "Src/",
			"supersedes": secret, "decision_id": "in-force-alias", "status": "in_force",
			"scope_paths": []string{"./Src//**", "Src/File.go", "src/[a-z].go", "src/[z-a].go", "src/../x", "/root", "./=notes*", "./return notes*", secret},
			"flagged":     true, "nested": map[string]string{"text": longSecret}, "member": "forged",
		},
	})
	if err != nil {
		t.Fatal("cannot encode fixture")
	}
	ev, err := ParseEvent(eventJSON)
	if err != nil {
		t.Fatal("invalid decision fixture")
	}
	row, ok := DisplayEvent(ev, time.Time{})
	wantBody := map[string]any{
		"title": "[omitted]", "detail": "[omitted]", "scope": "Src/", "decision_id": "in-force-alias", "status": "in_force",
		"scope_paths": []string{"Src/**", "Src/File.go", "src/[a-z].go"},
	}
	if !ok || row.Member != "[omitted]" || row.Session != "[omitted]" || !reflect.DeepEqual(row.Body, wantBody) {
		t.Fatal("projection did not replace unsafe prose and attribution or retain only valid display fields")
	}

	// Simulate an older view with unfiltered fields. The renderer must recheck them.
	row.Body["title"], row.Body["supersedes"], row.Session = longSecret, secret, secret
	row.Body["detail"] = map[string]any{"text": "forged"}
	row.Body["scope_paths"] = []any{"Src/File.go", "./=notes*", "./return notes*", secret}
	row.Body["status"] = "confirmed"
	row.Body["Title"] = "wrong case"
	frame := FrameRoom([]DisplayRow{row}, FrameOptions{LastSeq: 4, Budget: FullRoomBudget})
	want := `> {"kind":"decision","seq":4,"id":"d","member":"[omitted]","session":"[omitted]","title":"[omitted]","scope":"Src/","decision_id":"in-force-alias","scope_paths":["Src/File.go"]}` + "\n"
	if !strings.Contains(frame.Text(), want) || strings.Contains(frame.Text(), secret) {
		t.Error("render did not recheck the saved display fields")
	}
}

func TestRoomDisplayFiltersFullPaths(t *testing.T) {
	ev, err := ParseEvent([]byte(`{"id":"e","seq":2,"mission":"repo","type":"status","agent":{"id":"m/s","vendor":"codex"},"on_behalf_of":"m","at":"now","body":{"summary":"Available","files":["./=notes","./return notes","./Src//Keep.go"]}}`))
	if err != nil {
		t.Fatal("invalid status fixture")
	}
	row, ok := DisplayEvent(ev, time.Time{})
	if !ok || !reflect.DeepEqual(row.Body["files"], []string{"Src/Keep.go"}) {
		t.Error("projection retained a path flagged before or after normalization")
	}

	// Recheck a saved row whose path entries still use their original spelling.
	row = displayTestRow("status")
	row.Body = ev.body
	frame := FrameRoom([]DisplayRow{row}, FrameOptions{LastSeq: 2, Budget: FullRoomBudget})
	if !strings.Contains(frame.Text(), `"files":["Src/Keep.go"]`) {
		t.Error("frame did not render only the safe path in normalized form")
	}
}

func TestRoomDisplayKindsAndTypedFields(t *testing.T) {
	for _, tc := range []struct {
		kind string
		body string
		want string
	}{
		{"status", `{"summary":"Available","plan_step":"Review","files":["./Dir//File.go","../outside","C:/absolute","~/.private"],"thread_id":"skip"}`,
			`"summary":"Available","plan_step":"Review","files":["Dir/File.go"]`},
		{"claim", `{"item":"Work","intent":"Review","paths":["Dir/**"],"claim_id":"","mode":"shared","implicit":false,"ttl_seconds":1e2}`,
			`"item":"Work","intent":"Review","claim_id":"","paths":["Dir/**"],"mode":"shared","implicit":false,"ttl_seconds":100,"expires_at":"2026-12-08T00:10:00.000Z"`},
		{"question", `{"text":"What changed?","addressed_to":"m-other","ack_required":false}`,
			`"text":"What changed?","addressed_to":"m-other","ack_required":false`},
		{"answer", `{"text":"Reviewed","question_id":"q-1","addressed_to":"fake"}`, `"text":"Reviewed","question_id":"q-1"`},
		{"blocked", `{"reason":"Need review","needs":{"decision":"untrusted nested text"}}`, `"reason":"Need review"`},
		{"human", `{"text":"Proceed with review","mentions":["m-other"]}`, `"text":"Proceed with review"`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			text := fmt.Sprintf(`{"id":"e","seq":2,"mission":"repo","type":%q,"agent":{"id":"m/s","vendor":"codex"},"on_behalf_of":"m","at":"now","body":%s}`, tc.kind, tc.body)
			ev, err := ParseEvent([]byte(text))
			if err != nil {
				t.Fatal("invalid v1 event")
			}
			row, ok := DisplayEvent(ev, displayExpiry)
			if !ok {
				t.Fatal("supported event did not produce a display row")
			}
			session := "s"
			if tc.kind == "human" {
				session = "m"
			}
			want := fmt.Sprintf(`> {"kind":%q,"seq":2,"id":"e","member":"m","session":%q,%s}`+"\n", tc.kind, session, tc.want)
			frame := FrameRoom([]DisplayRow{row}, FrameOptions{LastSeq: 2, Budget: FullRoomBudget})
			if !strings.Contains(frame.Text(), want) {
				t.Error("rendered body or source differs from the allowlist")
			}
		})
	}
	for _, kind := range []string{"policy.denied", "policy.override", "policy.override.revoked", "unknown", "decision.confirm", "release"} {
		frame := FrameRoom([]DisplayRow{displayTestRow(kind)}, FrameOptions{Budget: FullRoomBudget})
		if len(frame.Included) > 0 {
			t.Error("a non-display kind was included")
		}
	}
	claim := displayTestRow("claim")
	claim.Body = map[string]any{"ttl_seconds": 1.1, "implicit": "true", "mode": "Exclusive", "paths": []any{"Src/**", false}}
	question := displayTestRow("question")
	question.Body = map[string]any{"text": []string{"forged"}, "ack_required": 1, "addressed_to": false}
	frame := FrameRoom([]DisplayRow{claim, question}, FrameOptions{Budget: FullRoomBudget})
	want := `"session":"s","claim_id":"e","expires_at":"2026-12-08T00:10:00.000Z"}` + "\n"
	if !strings.Contains(frame.Text(), want) || strings.Contains(frame.Text(), "ack_required") ||
		strings.Contains(frame.Text(), "addressed_to") || strings.Contains(frame.Text(), "forged") {
		t.Error("mistyped body fields were not omitted")
	}
}

func TestRoomDisplayHumanAuthorUsesMemberForSession(t *testing.T) {
	ev, err := ParseEvent([]byte(`{"id":"e","seq":2,"mission":"repo","type":"decision","agent":{"id":"legacy-human","vendor":"human"},"on_behalf_of":"m","at":"now","body":{"title":"Title","detail":"Detail"}}`))
	if err != nil {
		t.Fatal("invalid decision fixture")
	}
	row, ok := DisplayEvent(ev, time.Time{})
	if !ok || row.Member != "m" || row.Session != "m" {
		t.Error("human attribution did not use the authenticated member for both fields")
	}
}

func TestRoomDisplayRemovalsKeepPriorSource(t *testing.T) {
	claim := displayTestRow("claim")
	claim.Body = map[string]any{"claim_id": "lease", "intent": "old intent"}
	decision := displayTestRow("decision")
	options := FrameOptions{LastSeq: 9, Budget: FullRoomBudget}
	frame := FrameRoom([]DisplayRow{claim.ClaimEnded(8), claim.ClaimEnded(claim.Seq), decision.DecisionReplaced(9, "new")}, options)
	for _, want := range []string{
		`> {"kind":"claim.ended","seq":8,"id":"e","member":"m","session":"s","claim_id":"lease","expires_at":"2026-12-08T00:10:00.000Z"}`,
		`> {"kind":"claim.ended","seq":2,"id":"e","member":"m","session":"s","claim_id":"lease","expires_at":"2026-12-08T00:10:00.000Z"}`,
		`> {"kind":"decision.replaced","seq":9,"id":"e","member":"m","session":"s","decision_id":"e","replacement_id":"new"}`,
	} {
		if !strings.Contains(frame.Text(), want+"\n") {
			t.Error("removal notice did not preserve its prior row and effective sequence")
		}
	}
}

func TestRoomDisplayOwnClaimUsesMemberVendorAndSession(t *testing.T) {
	for _, tc := range []struct {
		id, member, vendor, raw string
		want                    bool
	}{
		{"s", "m", "codex", "s", true},
		{"m/s", "m", "codex", "s", true},
		{"m/other/s", "m", "codex", "other/s", false},
		{"m/other/s", "m", "codex", "m/other/s", true},
		{"other/s", "m", "codex", "s", false},
		{"m/s", "other", "codex", "s", false},
		{"m/s", "m", "claude-code", "s", false},
		{"m/s", "m", "codex", "parent", false},
		{"m/s", "m", "codex", "S", false},
		{"m/s", "m", "codex", "", false},
	} {
		agent := Agent{ID: tc.id, Vendor: "codex", Parent: "m/parent"}
		if got := OwnClaim("m", agent, tc.member, tc.vendor, tc.raw); got != tc.want {
			t.Errorf("own-claim result differs for %q and %q", tc.id, tc.raw)
		}
		if agent.ID != tc.id {
			t.Error("display identity modified the v1 wire agent ID")
		}
	}
	if DisplayMatchKey("m/s") == DisplayMatchKey("s") || DisplayMatchKey("") == DisplayMatchKey("e") {
		t.Error("wire identity or empty E1 key collapsed")
	}
}

func TestRoomDisplayLineAndBlockBudgets(t *testing.T) {
	row := displayTestRow("decision")
	row.ID = strings.Repeat("<", 22)
	row.Member = strings.Repeat("a", 128)
	row.Session = strings.Repeat("a", 129)
	row.Body = map[string]any{
		"title":       "title",
		"detail":      strings.Repeat("x", 256),
		"scope":       strings.Repeat("z", 256),
		"scope_paths": []string{strings.Repeat("y", 257), "one", "two", "three", "four", "five", "six", "seven", "eight"},
	}
	options := FrameOptions{LastSeq: 5, Budget: FullRoomBudget}
	frame := FrameRoom([]DisplayRow{row}, options)
	if !strings.Contains(frame.Text(), `"id":"[omitted]","member":"`+row.Member+`","session":"[omitted]"`) ||
		!strings.Contains(frame.Text(), `"detail":"`) || strings.Contains(frame.Text(), `"scope":"`) ||
		!strings.Contains(frame.Text(), strings.Repeat("y", 253)+`…","one"`) ||
		strings.Contains(frame.Text(), `"eight"`) {
		t.Error("identifier, path count, path length, or reverse prose dropping differs")
	}
	checkDisplayLines(t, frame.Text())

	empty := FrameRoom(nil, options).Text()
	one := FrameRoom([]DisplayRow{row}, options).Text()
	short := displayTestRow("decision")
	short.ID = "short"
	rows := []DisplayRow{row, row, short}
	options.Budget = len(one) + 100
	frame = FrameRoom(rows, options)
	if frame.Text() != one || !reflect.DeepEqual(frame.Included, []int{0}) {
		t.Error("frame did not stop before the first ranked row that failed to fit")
	}
	options.Budget = len(empty)
	if frame := FrameRoom(rows, options); frame.Text() != empty || len(frame.Included) > 0 {
		t.Error("frame did not fit an empty view at the exact budget")
	}
	options.Budget--
	if frame := FrameRoom(rows, options); frame.Text() != "" || len(frame.Included) > 0 {
		t.Error("frame partially emitted its delimiters")
	}
}

func TestRoomDisplayMinIntBudget(t *testing.T) {
	rows := []DisplayRow{displayTestRow("status")}
	for _, multiHome := range []bool{false, true} {
		frame := FrameRoom(rows, FrameOptions{LastSeq: 2, Budget: math.MinInt, MultiHome: multiHome})
		if frame.Text() != "" || len(frame.Included) != 0 {
			t.Errorf("minimum budget emitted %d bytes and %d rows with multi-home set to %t", len(frame.Text()), len(frame.Included), multiHome)
		}
	}
}

func TestRoomDisplayEscapesGraphemeJoinerAndEmojiSelector(t *testing.T) {
	row := displayTestRow("status")
	row.Body = map[string]any{"summary": "Cafe\u0301\u034f and \u2764\ufe0f"}
	frame := FrameRoom([]DisplayRow{row}, FrameOptions{LastSeq: 2, Budget: FullRoomBudget})
	if !strings.Contains(frame.Text(), "\"summary\":\"Cafe\u0301\\u034f and \u2764\\ufe0f\"") {
		t.Error("frame did not escape the grapheme joiner and emoji selector")
	}
}

func TestRoomDisplayWarningKeepsIntentAndMatchingTarget(t *testing.T) {
	claim := displayTestRow("claim")
	claim.ID = strings.Repeat("i", 128)
	claim.Member = strings.Repeat("m", 128)
	claim.Session = strings.Repeat("s", 128)
	claim.Room = strings.Repeat("r", 128)
	claim.Body = map[string]any{
		"claim_id": strings.Repeat("c", 128), "item": "drop item",
		"intent": strings.Repeat("\u202e", 100), "mode": "shared", "implicit": true, "ttl_seconds": 600,
		"paths": []string{"Src/**"},
	}
	warning := claim.Overlap(strings.Repeat("&", 250), "Another/Target")
	frame := FrameRoom([]DisplayRow{warning}, FrameOptions{MultiHome: true, Budget: DeltaRoomBudget})
	for _, want := range []string{
		"Room views for this tool call.\n", `"room":"` + claim.Room + `"`,
		`"claim_id":"` + strings.Repeat("c", 128) + `"`,
		`"intent":"\u202e`, `"paths":["\u0026`, `"expires_at":"2026-12-08T00:10:00.000Z"`,
	} {
		if !strings.Contains(frame.Text(), want) {
			t.Error("warning omitted one of its required fields")
		}
	}
	if strings.Contains(frame.Text(), "drop item") || strings.Contains(frame.Text(), "Another/Target") ||
		strings.Contains(frame.Text(), `"mode":`) || strings.Contains(frame.Text(), "Src/**") {
		t.Error("warning kept optional text ahead of required fields")
	}
	checkDisplayLines(t, frame.Text())
	for _, tc := range []struct{ intent, want string }{
		{" \r\n\ufeff", "[no intent supplied]"},
		{"return unwanted", "[omitted]"},
	} {
		claim.Body["intent"] = tc.intent
		frame := FrameRoom([]DisplayRow{claim.Overlap("Dir/File")}, FrameOptions{Budget: DeltaRoomBudget})
		if !strings.Contains(frame.Text(), `"intent":"`+tc.want+`"`) {
			t.Error("warning lost the intent placeholder")
		}
	}
}

func displayTestRow(kind string) DisplayRow {
	return DisplayRow{Kind: kind, ID: "e", Seq: 2, Member: "m", Session: "s", Room: "repo", ExpiresAt: displayExpiry}
}

func checkDisplayLines(t *testing.T, text string) {
	t.Helper()
	for line := range strings.SplitAfterSeq(text, "\n") {
		data, ok := strings.CutPrefix(line, "> ")
		if ok && (!utf8.ValidString(line) || !json.Valid([]byte(data)) || len(line) > 1000) {
			t.Error("invalid, split, or oversized Room data line")
		}
	}
}
