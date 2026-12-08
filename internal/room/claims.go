package room

import (
	"slices"
	"time"
)

type ActiveClaim struct {
	ID        string
	Intent    string
	Paths     []string
	ExpiresAt time.Time
	// Holder is the agent of the claim event: for a sub-agent, its own
	// session and not its parent.
	Holder Agent
}

// ClaimRow holds an unreleased lease and the source of its visible expiry.
type ClaimRow struct {
	Source
	ClaimID    string    `json:"claim_id"`
	Item       string    `json:"item"`
	Intent     string    `json:"intent"`
	Paths      []string  `json:"paths"`
	TTLSeconds int64     `json:"ttl_seconds"`
	Mode       string    `json:"mode,omitempty"`
	Implicit   *bool     `json:"implicit,omitempty"`
	ExpiresAt  time.Time `json:"expires_at"`
	parent     string
}

// StreamExpiry derives the millisecond expiry from the resolved event time.
func (c ClaimRow) StreamExpiry() time.Time {
	return time.UnixMilli(c.At.UnixMilli() + c.TTLSeconds*1000).UTC()
}

func reduceClaim(claims []ClaimRow, ev Event, source Source) ([]ClaimRow, *ClaimRow) {
	switch body := ev.Body().(type) {
	case *Claim:
		id := body.ClaimID
		if !body.HasClaimID {
			id = ev.id
		}
		claim := ClaimRow{
			Source: source, ClaimID: id, Item: body.Item, Intent: body.Intent, Paths: body.Paths,
			TTLSeconds: body.TTLSeconds, parent: ev.agent.Parent,
		}
		claim.ExpiresAt = claim.StreamExpiry()
		if mode, _ := ev.body["mode"].(string); mode == "shared" || mode == "exclusive" {
			claim.Mode = mode
		}
		if implicit, ok := ev.body["implicit"].(bool); ok {
			claim.Implicit = &implicit
		}
		claims = slices.DeleteFunc(claims, func(c ClaimRow) bool { return c.ClaimID == id })
		return append(claims, claim), nil
	case *Release:
		index := slices.IndexFunc(claims, func(c ClaimRow) bool {
			return c.ClaimID == body.ClaimID && c.AgentID == ev.agent.ID
		})
		if index >= 0 {
			prior := claims[index]
			return slices.Delete(claims, index, index+1), &prior
		}
	}
	return claims, nil
}

// ActiveClaims reduces accepted events of one Room and returns its live
// claims, oldest first, at the supplied evaluation time.
func ActiveClaims(events []ReceivedEvent, now time.Time) []ClaimRow {
	var p Projection
	for _, received := range events {
		if received.Event.Seq() > p.LastSeq {
			p.Advance(received.Event.Seq())
			p.Claims, _ = reduceClaim(p.Claims, received.Event, received.source())
		}
	}
	return p.ClaimsAt(now)
}

// ClaimsAt lists the unreleased rows whose stream expiry is still in the future.
func (p Projection) ClaimsAt(now time.Time) []ClaimRow {
	out := []ClaimRow{}
	for _, claim := range p.Claims {
		if now.Before(claim.ExpiresAt) {
			claim.Paths = slices.Clone(claim.Paths)
			out = append(out, claim)
		}
	}
	return out
}
