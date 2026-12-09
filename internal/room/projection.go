package room

import (
	"cmp"
	"regexp"
	"slices"
	"time"
)

// ReceivedEvent pairs an accepted Room event with its UTC receive time.
type ReceivedEvent struct {
	Event      Event
	ReceivedAt time.Time
}

// Source identifies a row and its effective event sequence and time.
type Source struct {
	ID      string    `json:"id"`
	Seq     int64     `json:"seq"`
	At      time.Time `json:"at"`
	Member  string    `json:"member"`
	AgentID string    `json:"agent_id"`
	Vendor  string    `json:"vendor"`
}

type DecisionRow struct {
	Source
	Title      string   `json:"title"`
	Detail     string   `json:"detail"`
	Scope      string   `json:"scope,omitempty"`
	ScopePaths []string `json:"scope_paths,omitzero"`
	Alias      string   `json:"decision_id,omitempty"`
	Supersedes *string  `json:"supersedes,omitempty"`
	Pending    bool     `json:"pending,omitempty"`
}

type ConversationRow struct {
	Source
	Kind        string   `json:"kind"`
	Summary     string   `json:"summary,omitempty"`
	PlanStep    string   `json:"plan_step,omitempty"`
	Files       []string `json:"files,omitempty"`
	Text        string   `json:"text,omitempty"`
	AddressedTo string   `json:"addressed_to,omitempty"`
	AckRequired bool     `json:"ack_required,omitempty"`
	Answered    bool     `json:"answered"`
	QuestionID  string   `json:"question_id,omitempty"`
	Reason      string   `json:"reason,omitempty"`
}

type Removal struct {
	Source
	Kind          string     `json:"kind"`
	Paths         []string   `json:"paths,omitzero"`
	Scope         string     `json:"scope,omitempty"`
	RemovalSeq    int64      `json:"removal_seq"`
	RemovedAt     time.Time  `json:"removed_at"`
	ReplacementID string     `json:"replacement_id,omitempty"`
	ClaimID       *string    `json:"claim_id,omitempty"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
}

type Projection struct {
	LastSeq            int64             `json:"last_seq"`
	Decisions          []DecisionRow     `json:"decisions"`
	Claims             []ClaimRow        `json:"claims"`
	Conversation       []ConversationRow `json:"conversation"`
	Removals           []Removal         `json:"removals"`
	RetiredDecisionIDs []string          `json:"retired_decision_ids,omitempty"`
}

// DecisionsInForce reduces accepted events of one Room in sequence order.
// It returns settled decisions in ascending effective sequence.
func DecisionsInForce(events []ReceivedEvent) []DecisionRow {
	var p Projection
	for _, received := range events {
		if received.Event.Seq() > p.LastSeq {
			p.Advance(received.Event.Seq())
			p.applyDecision(received.Event, received.source())
		}
	}
	return p.DecisionsInForce()
}

// DecisionsInForce lists the settled rows of a projection.
func (p Projection) DecisionsInForce() []DecisionRow {
	out := []DecisionRow{}
	for _, row := range p.Decisions {
		if !row.Pending {
			out = append(out, row)
		}
	}
	slices.SortFunc(out, func(a, b DecisionRow) int { return cmp.Compare(a.Seq, b.Seq) })
	return out
}

// time.Parse also accepts one-digit hours, comma fractions, and invalid offsets.
var wireTimestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

func (received ReceivedEvent) source() Source {
	ev := received.Event
	at, err := time.Parse(time.RFC3339, ev.at)
	if err != nil || !wireTimestamp.MatchString(ev.at) {
		at = received.ReceivedAt
	}
	return Source{ID: ev.id, Seq: ev.seq, At: at.UTC(), Member: ev.onBehalfOf, AgentID: ev.agent.ID, Vendor: ev.agent.Vendor}
}

// Advance counts a skipped sequence without adding a row.
func (p *Projection) Advance(seq int64) {
	p.LastSeq = max(p.LastSeq, seq)
}

// Apply updates the projection with a new accepted event of the same Room.
func (p *Projection) Apply(received ReceivedEvent) {
	ev := received.Event
	if ev.seq <= p.LastSeq {
		return
	}
	p.Advance(ev.seq)
	source := received.source()
	switch ev.typ {
	case "decision", "decision.confirm":
		p.applyDecision(ev, source)
	case "claim", "release":
		var ended *ClaimRow
		p.Claims, ended = reduceClaim(p.Claims, ev, source)
		if ended != nil {
			at := source.At
			if ev.Body().(*Release).Outcome == "expired" || !at.Before(ended.ExpiresAt) {
				at = ended.ExpiresAt
			}
			p.Removals = append(p.Removals, Removal{
				Source: ended.Source, Kind: "claim.ended", Paths: ended.Paths,
				RemovalSeq: source.Seq, RemovedAt: at, ClaimID: &ended.ClaimID, ExpiresAt: &ended.ExpiresAt,
			})
		}
	case "status", "question", "answer", "blocked", "human":
		p.applyConversation(ev, source)
	}
}

func (p *Projection) applyDecision(ev Event, source Source) {
	switch body := ev.Body().(type) {
	case *Decision:
		if p.decisionIndex(ev.id) >= 0 || p.retiredDecision(ev.id) {
			return
		}
		row := DecisionRow{Source: source, Title: body.Title, Detail: body.Detail, Scope: body.Scope}
		row.Alias, _ = ev.body["decision_id"].(string)
		row.ScopePaths = extensionPaths(ev.body["scope_paths"])
		if _, present := ev.body["supersedes"]; present {
			row.Supersedes = &body.Supersedes
		}
		rawStatus, supplied := ev.body["status"]
		status, _ := rawStatus.(string)
		switch {
		case status == "proposed":
			row.Pending = true
			p.Decisions = append(p.Decisions, row)
		case !supplied || status == "in_force":
			if p.activate(row) {
				p.Decisions = append(p.Decisions, row)
			}
		default:
			p.RetiredDecisionIDs = append(p.RetiredDecisionIDs, row.ID)
		}
	case *DecisionConfirm:
		if source.Vendor != personVendor || source.AgentID != source.Member {
			return
		}
		index := p.findDecision(body.DecisionID)
		if index < 0 || !p.Decisions[index].Pending {
			return
		}
		row := p.Decisions[index]
		if body.Result == "rejected" {
			p.Decisions = slices.Delete(p.Decisions, index, index+1)
			p.RetiredDecisionIDs = append(p.RetiredDecisionIDs, row.ID)
			return
		}
		row.Seq, row.At = source.Seq, source.At
		if !p.activate(row) {
			p.Decisions = slices.Delete(p.Decisions, index, index+1)
			return
		}
		// The superseded row may have been before this proposal in the slice.
		row.Pending = false
		p.Decisions[p.decisionIndex(row.ID)] = row
	}
}

func (p Projection) decisionIndex(id string) int {
	return slices.IndexFunc(p.Decisions, func(row DecisionRow) bool { return row.ID == id })
}

// A retired event ID still takes precedence over aliases.
func (p Projection) retiredDecision(id string) bool {
	return slices.Contains(p.RetiredDecisionIDs, id) ||
		slices.ContainsFunc(p.Removals, func(row Removal) bool { return row.Kind == "decision.replaced" && row.ID == id })
}

func (p Projection) findDecision(key string) int {
	if key == "" {
		return -1
	}
	if index := p.decisionIndex(key); index >= 0 || p.retiredDecision(key) {
		return index
	}
	return slices.IndexFunc(p.Decisions, func(row DecisionRow) bool { return row.Alias == key })
}

func (p *Projection) activate(row DecisionRow) bool {
	if row.Supersedes == nil {
		return true
	}
	target := p.findDecision(*row.Supersedes)
	if target < 0 || *row.Supersedes == row.ID || p.Decisions[target].Pending || p.Decisions[target].Seq >= row.Seq {
		p.RetiredDecisionIDs = append(p.RetiredDecisionIDs, row.ID)
		return false
	}
	prior := p.Decisions[target]
	p.Removals = append(p.Removals, Removal{
		Source: prior.Source, Kind: "decision.replaced", Scope: prior.Scope, Paths: prior.ScopePaths,
		RemovalSeq: row.Seq, RemovedAt: row.At, ReplacementID: row.ID,
	})
	p.Decisions = slices.Delete(p.Decisions, target, target+1)
	return true
}

func extensionPaths(value any) []string {
	values, ok := value.([]any)
	if !ok {
		return nil
	}
	paths := make([]string, 0, len(values))
	for _, value := range values {
		path, ok := value.(string)
		if !ok {
			return nil
		}
		paths = append(paths, path)
	}
	return paths
}

const conversationLimit = 128

func (p *Projection) applyConversation(ev Event, source Source) {
	row := ConversationRow{Source: source, Kind: ev.typ}
	switch body := ev.Body().(type) {
	case *Status:
		row.Summary, row.PlanStep, row.Files = body.Summary, body.PlanStep, body.Files
	case *Question:
		row.Text, row.AddressedTo, row.AckRequired = body.Text, body.AddressedTo, body.AckRequired
	case *Answer:
		row.Text, row.QuestionID = body.Text, body.QuestionID
		for i, prior := range p.Conversation {
			if prior.Kind == "question" && prior.ID == body.QuestionID {
				p.Conversation[i].Answered = true
			}
		}
	case *Blocked:
		row.Reason = body.Reason
	case *Human:
		row.Text = body.Text
	}
	if len(p.Conversation) == conversationLimit {
		p.Conversation = slices.Delete(p.Conversation, 0, 1)
	}
	p.Conversation = append(p.Conversation, row)
}

// ConversationAt returns the rows younger than 24 hours at the evaluation time.
func (p Projection) ConversationAt(now time.Time) []ConversationRow {
	cutoff := now.Add(-24 * time.Hour)
	out := []ConversationRow{}
	for _, row := range p.Conversation {
		if row.At.After(cutoff) {
			out = append(out, row)
		}
	}
	return out
}

// OpenQuestions selects the unanswered acknowledgment requests for member.
func (p Projection) OpenQuestions(member string, now time.Time) []ConversationRow {
	return slices.DeleteFunc(p.ConversationAt(now), func(row ConversationRow) bool {
		return row.Kind != "question" || !row.AckRequired || row.Answered || row.AddressedTo != member
	})
}
