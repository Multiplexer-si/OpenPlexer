package room

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/multiplexer-si/openplexer/internal/policy"
)

const omitted = "[omitted]"

var hubSessionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// DisplayRow holds the display fields of a single Room row. Body contains only
// allowed, validated values after Sanitized. Keep matching metadata separately.
type DisplayRow struct {
	Kind      string         `json:"kind"`
	Seq       int64          `json:"seq"`
	ID        string         `json:"id"`
	Member    string         `json:"member"`
	Session   string         `json:"session"`
	Room      string         `json:"room,omitempty"`
	ExpiresAt time.Time      `json:"expires_at,omitzero"`
	Body      map[string]any `json:"body"`
}

type displayType int

const (
	proseField displayType = iota
	idField
	literalList
	patternList
	boolField
	integerField
	modeField
	statusField
)

type displayField struct {
	name string
	typ  displayType
}

var claimDisplayFields = []displayField{
	{"item", proseField}, {"intent", proseField}, {"claim_id", idField},
	{"paths", patternList}, {"mode", modeField}, {"implicit", boolField}, {"ttl_seconds", integerField},
}

// Each list orders prose first, then structured fields, as in the design.
var displayFields = map[string][]displayField{
	"decision": {
		{"title", proseField}, {"detail", proseField}, {"scope", proseField},
		{"supersedes", idField}, {"decision_id", idField}, {"status", statusField}, {"scope_paths", patternList},
	},
	"claim": claimDisplayFields,
	"status": {
		{"summary", proseField}, {"plan_step", proseField}, {"files", literalList},
	},
	"question": {
		{"text", proseField}, {"addressed_to", idField}, {"ack_required", boolField},
	},
	"answer":  {{"text", proseField}, {"question_id", idField}},
	"blocked": {{"reason", proseField}},
	"human":   {{"text", proseField}},
	"claim.overlap": {
		{"item", proseField}, {"intent", proseField}, {"claim_id", idField},
		{"paths", literalList}, {"mode", modeField}, {"implicit", boolField}, {"ttl_seconds", integerField},
	},
	"claim.ended":       {{"claim_id", idField}},
	"decision.replaced": {{"decision_id", idField}, {"replacement_id", idField}},
}

// DisplayEvent selects and filters an accepted v1 event's display fields
// before they are saved. Pass the claim's expiry computed by the reducer.
// For an activated decision, the caller supplies its effective sequence on the row.
func DisplayEvent(ev Event, expiresAt time.Time) (DisplayRow, bool) {
	row := DisplayRow{
		Kind: ev.Type(), Seq: ev.Seq(), ID: ev.ID(), Member: ev.OnBehalfOf(),
		Session: ev.Agent().ID, Room: ev.Mission(), ExpiresAt: expiresAt, Body: ev.body,
	}
	if ev.Agent().Vendor == "human" {
		row.Session = row.Member
	} else if !UnsafeText(row.Session) {
		// Check the wire ID even when it starts with the authenticated member.
		row.Session = UnprefixSessionID(row.Member, row.Session)
	}
	return row.Sanitized()
}

// OwnClaim compares a claim with the invoking session in its selected home.
// The original wire agent ID is still used when applying E7.
func OwnClaim(member string, agent Agent, homeMember, vendor, session string) bool {
	return member == homeMember && vendor == agent.Vendor && session != "" &&
		session == UnprefixSessionID(member, agent.ID)
}

// UnprefixSessionID removes a hub member prefix only from a valid session
// suffix. The original wire ID is still the identity for claim releases.
func UnprefixSessionID(member, wireID string) string {
	if session, ok := strings.CutPrefix(wireID, member+"/"); ok && hubSessionID.MatchString(session) {
		return session
	}
	return wireID
}

// DisplayMatchKey keeps identifiers usable for local replay and equality after
// their display values have been filtered. Compare keys in the same namespace.
func DisplayMatchKey(id string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(id)))
}

// NormalizeDisplayPath checks and normalizes a whole repository-relative path.
// With patterns enabled, a glob must also be readable in the Room dialect.
func NormalizeDisplayPath(path string, patterns bool) (string, bool) {
	if UnsafeText(path) {
		return "", false
	}
	path = policy.NormalizeGlob(path)
	if !SafeRelativePath(path) {
		return "", false
	}
	if patterns && isGlob(path) {
		if _, err := policy.MatchClaimGlob(path, ""); err != nil {
			return "", false
		}
	}
	return path, true
}

// Sanitized returns a filtered copy suitable for storage or rendering. It
// checks complete values and preserves full safe prose and paths for ranking.
func (r DisplayRow) Sanitized() (DisplayRow, bool) {
	fields, allowed := displayFields[r.Kind]
	if !allowed || r.Seq < 0 || r.Seq > maxSafeInteger || (r.isClaim() && r.ExpiresAt.IsZero()) {
		return DisplayRow{}, false
	}
	body := make(map[string]any, len(fields))
	for _, field := range fields {
		if v, ok := cleanDisplayField(field.typ, r.Body[field.name]); ok {
			body[field.name] = v
		}
	}
	if r.isClaim() {
		id, ok := r.Body["claim_id"].(string)
		if !ok {
			id = r.ID // E1 also accepts an explicitly empty claim_id.
		}
		body["claim_id"] = requiredDisplayID(id)
	} else {
		r.ExpiresAt = time.Time{}
	}
	if r.Kind == "claim.overlap" {
		if paths, _ := body["paths"].([]string); len(paths) == 0 {
			return DisplayRow{}, false
		}
		if intent, _ := body["intent"].(string); strings.IndexFunc(intent, func(c rune) bool { return !isSpace(c) }) < 0 {
			body["intent"] = "[no intent supplied]"
		}
	}
	if r.Kind == "decision.replaced" {
		replacement, ok := r.Body["replacement_id"].(string)
		if !ok || replacement == "" {
			return DisplayRow{}, false
		}
		body["decision_id"] = requiredDisplayID(r.ID)
		body["replacement_id"] = requiredDisplayID(replacement)
	}
	r.ID, r.Member, r.Session = requiredDisplayID(r.ID), requiredDisplayID(r.Member), requiredDisplayID(r.Session)
	if r.Room != "" {
		r.Room = requiredDisplayID(r.Room)
	}
	if r.Kind == "human" {
		r.Session = r.Member
	}
	r.Body = body
	return r, true
}

func (r DisplayRow) isClaim() bool {
	return r.Kind == "claim" || r.Kind == "claim.ended" || r.Kind == "claim.overlap"
}

func cleanDisplayField(typ displayType, value any) (any, bool) {
	switch typ {
	case proseField:
		text, ok := value.(string)
		if ok && (!utf8.ValidString(text) || UnsafeText(text)) {
			text = omitted
		}
		return text, ok
	case idField:
		text, ok := value.(string)
		return text, ok && utf8.ValidString(text) && !UnsafeText(text)
	case literalList, patternList:
		return cleanDisplayPaths(value, typ == patternList)
	case boolField:
		return value, value == true || value == false
	case integerField:
		return displayInteger(value)
	case modeField:
		return value, value == "shared" || value == "exclusive"
	case statusField:
		return value, value == "proposed" || value == "in_force"
	}
	return nil, false
}

func displayInteger(value any) (int64, bool) {
	var n float64
	switch v := value.(type) {
	case int64:
		return v, v > 0 && v <= maxSafeInteger
	case float64:
		n = v
	case json.Number:
		n, _ = number(v)
	default:
		return 0, false
	}
	if n > 0 && n <= maxSafeInteger && math.Trunc(n) == n {
		return int64(n), true
	}
	return 0, false
}

func cleanDisplayPaths(value any, patterns bool) ([]string, bool) {
	paths, ok := value.([]string)
	if !ok {
		list, ok := value.([]any)
		if !ok {
			return nil, false
		}
		paths = make([]string, 0, len(list))
		for _, item := range list {
			path, ok := item.(string)
			if !ok {
				return nil, false
			}
			paths = append(paths, path)
		}
	}
	clean := make([]string, 0, len(paths))
	for _, path := range paths {
		if path, ok := NormalizeDisplayPath(path, patterns); ok {
			clean = append(clean, path)
		}
	}
	return clean, true
}

func requiredDisplayID(id string) string {
	if !utf8.ValidString(id) || UnsafeText(id) {
		return omitted
	}
	return id
}

// ClaimEnded keeps the prior source. Use the claim's sequence for an expiry
// without an event and the recorded removal sequence otherwise.
func (r DisplayRow) ClaimEnded(seq int64) DisplayRow {
	r.Kind, r.Seq = "claim.ended", seq
	return r
}

// DecisionReplaced identifies the prior decision and its replacement.
func (r DisplayRow) DecisionReplaced(seq int64, replacement string) DisplayRow {
	r.Kind, r.Seq = "decision.replaced", seq
	r.Body = map[string]any{"replacement_id": replacement}
	return r
}

// Overlap keeps only the supplied matching write targets as display paths.
func (r DisplayRow) Overlap(targets ...string) DisplayRow {
	r.Kind = "claim.overlap"
	r.Body = maps.Clone(r.Body)
	if r.Body == nil {
		r.Body = make(map[string]any)
	}
	r.Body["paths"] = targets
	return r
}
