package daemon

import (
	"context"
	"crypto/rand"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/multiplexer-si/openplexer/internal/room"
)

const (
	roomViewVersion = 1
	// RoomReadBudget is the hook's local Room work budget.
	RoomReadBudget = 100 * time.Millisecond
)

var errRoomViewUnavailable = errors.New("Room view is unavailable")

// RoomView is a local sequence prefix. The daemon persists its complete
// projection. ReadRoomView returns only the rows visible at evaluation time.
type RoomView struct {
	Version int       `json:"version"`
	Epoch   string    `json:"epoch"`
	ViewID  string    `json:"view_id"`
	Room    string    `json:"room"`
	SavedAt time.Time `json:"saved_at"`
	room.Projection
}

func newRoomView(binding RoomContext) *RoomView {
	return &RoomView{Version: roomViewVersion, Epoch: binding.Epoch, ViewID: rand.Text(), Room: binding.Room}
}

func openRoomView(home string) (*os.File, error) {
	path := filepath.Join(home, roomViewFile)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return nil, errRoomViewUnavailable
	}
	return os.Open(path)
}

// UTC conversion and v1 TTLs can put times outside RFC 3339's year range.
// Store the seconds and nanoseconds separately to keep the exact time.
type roomViewUnixTime struct {
	Seconds     *int64 `json:"unix_seconds"`
	Nanoseconds *int   `json:"nanoseconds"`
}

var roomViewMarshal = jsonv2.WithMarshalers(jsonv2.MarshalFunc(func(at time.Time) ([]byte, error) {
	at = at.UTC()
	if at.Year() >= 0 && at.Year() <= 9999 {
		return at.MarshalJSON()
	}
	sec, nsec := at.Unix(), at.Nanosecond()
	return jsonv2.Marshal(roomViewUnixTime{Seconds: &sec, Nanoseconds: &nsec})
}))

var roomViewUnmarshal = jsonv2.WithUnmarshalers(jsonv2.JoinUnmarshalers(
	jsonv2.UnmarshalFunc(func(data []byte, at *time.Time) error {
		if len(data) > 0 && data[0] == '"' {
			if err := at.UnmarshalJSON(data); err != nil {
				return err
			}
			*at = at.UTC()
			return nil
		}
		// Old integer milliseconds may have lost precision. Replay those views.
		var stored roomViewUnixTime
		if err := jsonv2.Unmarshal(data, &stored, jsonv2.RejectUnknownMembers(true)); err != nil ||
			stored.Seconds == nil || stored.Nanoseconds == nil || *stored.Nanoseconds < 0 || *stored.Nanoseconds >= 1e9 {
			return errRoomViewUnavailable
		}
		*at = time.Unix(*stored.Seconds, int64(*stored.Nanoseconds)).UTC()
		if at.Year() >= 0 && at.Year() <= 9999 {
			return errRoomViewUnavailable
		}
		return nil
	}),
	jsonv2.UnmarshalFromFunc(func(dec *jsontext.Decoder, row *room.ConversationRow) error {
		type ConversationRow room.ConversationRow
		var stored struct {
			ConversationRow
			Answered *bool `json:"answered"`
		}
		if err := jsonv2.UnmarshalDecode(dec, &stored); err != nil {
			return err
		}
		if stored.Kind == "question" && stored.Answered == nil {
			return errRoomViewUnavailable
		}
		*row = room.ConversationRow(stored.ConversationRow)
		row.Answered = stored.Answered != nil && *stored.Answered
		return nil
	}),
))

func decodeRoomView(file *os.File, binding RoomContext) (RoomView, error) {
	defer file.Close()
	var view RoomView
	if err := jsonv2.UnmarshalRead(file, &view, jsonv2.RejectUnknownMembers(true), roomViewUnmarshal); err != nil ||
		view.Version != roomViewVersion || view.ViewID == "" || view.Room != binding.Room ||
		view.Epoch != binding.Epoch || view.SavedAt.IsZero() || view.LastSeq < 0 || view.LastSeq > 1<<53-1 ||
		!view.validProjection() {
		return RoomView{}, errRoomViewUnavailable
	}
	return view, nil
}

func (v RoomView) validProjection() bool {
	if v.Decisions == nil || v.Claims == nil || v.Conversation == nil || v.Removals == nil || len(v.Conversation) > 128 {
		return false
	}
	validSource := func(row room.Source) bool {
		return row.Seq > 0 && row.Seq <= v.LastSeq && row.ID != "" && row.Member != "" && row.AgentID != "" && row.Vendor != ""
	}
	for _, row := range v.Decisions {
		if !validSource(row.Source) {
			return false
		}
	}
	for _, row := range v.Claims {
		if !validSource(row.Source) || row.TTLSeconds <= 0 || row.TTLSeconds > 1<<53-1 || row.Paths == nil ||
			row.ExpiresAt.UnixMilli() != row.At.UnixMilli()+row.TTLSeconds*1000 {
			return false
		}
	}
	// The snapshot retains a suffix by sequence, so a later answer to any
	// retained question is still present here, before read-time filtering.
	answered := make(map[string]bool)
	next := v.LastSeq + 1
	for _, row := range slices.Backward(v.Conversation) {
		if !validSource(row.Source) || row.Seq >= next {
			return false
		}
		switch row.Kind {
		case "question":
			if row.Answered != answered[row.ID] {
				return false
			}
		case "answer":
			answered[row.QuestionID] = true
		case "status", "blocked", "human":
		default:
			return false
		}
		next = row.Seq
	}
	for _, row := range v.Removals {
		if !validSource(row.Source) || row.RemovalSeq <= row.Seq || row.RemovalSeq > v.LastSeq {
			return false
		}
		switch row.Kind {
		case "decision.replaced":
			if row.ReplacementID == "" {
				return false
			}
		case "claim.ended":
			if row.ClaimID == nil || row.ExpiresAt == nil {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func saveRoomView(home string, view *RoomView) error {
	data, err := jsonv2.Marshal(view, roomViewMarshal)
	if err != nil {
		return errRoomViewUnavailable
	}
	return writeFile(home, roomViewFile, append(data, '\n'))
}

// ReadRoomView reads a private snapshot for the resolved binding. It has no
// network path and returns within the earlier of ctx's deadline and 100 ms.
func ReadRoomView(ctx context.Context, home string, binding RoomContext, now time.Time) (RoomView, error) {
	ctx, cancel := context.WithTimeout(ctx, RoomReadBudget)
	defer cancel()
	type result struct {
		view RoomView
		err  error
	}
	done := make(chan result, 1)
	go func() {
		view, err := readVisibleRoomView(ctx, home, binding, now)
		done <- result{view, err}
	}()
	select {
	case <-ctx.Done():
		return RoomView{}, errRoomViewUnavailable
	case got := <-done:
		if ctx.Err() != nil {
			return RoomView{}, errRoomViewUnavailable
		}
		return got.view, got.err
	}
}

func readVisibleRoomView(ctx context.Context, home string, binding RoomContext, now time.Time) (RoomView, error) {
	lock, err := os.OpenFile(filepath.Join(home, lockFile), os.O_RDWR, 0)
	if err != nil {
		return RoomView{}, errRoomViewUnavailable
	}
	if err := lockFileContext(ctx, lock); err != nil {
		lock.Close()
		return RoomView{}, errRoomViewUnavailable
	}
	current, err := ReadRoomContext(home)
	if err != nil || current != binding {
		lock.Close()
		return RoomView{}, errRoomViewUnavailable
	}
	file, err := openRoomView(home)
	lock.Close()
	if err != nil {
		return RoomView{}, errRoomViewUnavailable
	}
	view, err := decodeRoomView(file, binding)
	if err != nil {
		return RoomView{}, err
	}
	view.Decisions = view.DecisionsInForce()
	view.Claims = view.ClaimsAt(now)
	view.Conversation = view.ConversationAt(now)
	return view, nil
}
