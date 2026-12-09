package daemon

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/multiplexer-si/openplexer/internal/room"
)

var (
	errRoomSettingsChanged = errors.New("Room settings changed")
	errRoomUnauthorized    = errors.New("hub reported unauthorized")
)

// roomSubscription pairs a stream with both durable cursors for its binding.
type roomSubscription struct {
	home      string
	client    hubClient
	binding   RoomContext
	trust     string
	cursor    roomCursor
	view      *RoomView
	viewSaved bool
}

func readRoomSubscription(home string) (roomSubscription, error) {
	var cursor roomCursor
	found, err := readJSON(home, roomCursorFile, map[string]any{
		"last_seq": &cursor.LastSeq, "hub_origin": &cursor.HubOrigin, "room": &cursor.Room, "member": &cursor.Member,
	})
	if err != nil {
		return roomSubscription{}, err
	}
	if found && (cursor.LastSeq <= 0 || cursor.LastSeq > 1<<53-1 ||
		cursor.RoomBinding != (RoomBinding{}) && (cursor.HubOrigin == "" || cursor.Room == "" || cursor.Member == "")) {
		return roomSubscription{}, errors.New("invalid stored Room cursor")
	}
	// Read config after opening the cursor so a credential rotated during a
	// slow cursor read is used for the first connection.
	cfg, err := readConfig(home)
	if err != nil {
		return roomSubscription{}, err
	}
	client, err := cfg.client()
	if err != nil {
		return roomSubscription{}, err
	}
	binding := client.roomBinding()
	if cursor.RoomBinding != binding && cursor.RoomBinding != (RoomBinding{}) {
		cursor.LastSeq = 0
	}
	cursor.RoomBinding = binding
	sub := roomSubscription{home: home, client: client, binding: RoomContext{RoomBinding: binding}, trust: cfg.HubTrustRevision, cursor: cursor}
	if enabled, err := cfg.roomContext(binding); err == nil {
		sub.binding = enabled
		if file, err := openRoomView(home); err == nil {
			if view, err := decodeRoomView(file, enabled); err == nil && view.LastSeq <= cursor.LastSeq {
				sub.view, sub.viewSaved = &view, true
			}
		}
		if sub.view == nil {
			sub.view = newRoomView(enabled)
		}
	}
	return sub, nil
}

func (s *roomSubscription) checkSettings() error {
	cfg, err := readConfig(s.home)
	if err != nil {
		return err
	}
	hub, err := cfg.client()
	if err != nil {
		return errRoomSettingsChanged
	}
	binding := hub.roomBinding()
	context, _ := cfg.roomContext(binding)
	if binding != s.binding.RoomBinding || context.Epoch != s.binding.Epoch || hub.token != s.client.token || cfg.HubTrustRevision != s.trust {
		return errRoomSettingsChanged
	}
	return nil
}

func (s *roomSubscription) follow(ctx context.Context, now func() time.Time, receive func(room.Event) error) error {
	receiver := room.NewReceiver()
	resume := s.cursor.LastSeq
	if s.view != nil {
		resume = s.view.LastSeq
	}
	receiver.Restore(s.client.project, resume)
	err := s.client.followRoom(ctx, now, receiver, func(step room.Step, seq int64, receivedAt time.Time) error {
		if err := s.checkSettings(); err != nil {
			return err
		}
		// A nil step is an authenticated heartbeat. It can publish a new
		// empty view when the Room has no events.
		if step == nil && (s.view == nil || s.viewSaved) {
			return nil
		}
		if delivered, ok := step.(room.Deliver); ok && seq > s.cursor.LastSeq {
			if err := receive(delivered.Event); err != nil {
				return err
			}
		}
		return s.commit(step, seq, receivedAt)
	})
	if s.view != nil && (errors.Is(err, hubStatus(http.StatusUnauthorized)) || errors.Is(err, errRoomUnauthorized)) {
		if invalidateErr := s.invalidateView(); invalidateErr != nil {
			return &deliveryError{invalidateErr}
		}
	}
	return err
}

func (s *roomSubscription) commit(step room.Step, seq int64, receivedAt time.Time) error {
	unlock, err := lockHome(s.home)
	if err != nil {
		return err
	}
	defer unlock()
	if err := s.checkSettings(); err != nil {
		return err
	}
	if seq > s.cursor.LastSeq {
		next := roomCursor{LastSeq: seq, RoomBinding: s.cursor.RoomBinding}
		if err := writeJSON(s.home, roomCursorFile, next); err != nil {
			return err
		}
		s.cursor = next
	}
	if s.view == nil {
		return nil
	}
	if delivered, ok := step.(room.Deliver); ok {
		s.view.Apply(room.ReceivedEvent{Event: delivered.Event, ReceivedAt: receivedAt})
	} else {
		s.view.Advance(seq)
	}
	s.view.SavedAt = receivedAt.UTC()
	if err := saveRoomView(s.home, s.view); err != nil {
		return err
	}
	s.viewSaved = true
	return nil
}

func (s *roomSubscription) invalidateView() error {
	unlock, err := lockHome(s.home)
	if err != nil {
		return err
	}
	defer unlock()
	if err := s.checkSettings(); err != nil {
		if errors.Is(err, errRoomSettingsChanged) {
			return nil
		}
		return err
	}
	if err := os.Remove(filepath.Join(s.home, roomViewFile)); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
