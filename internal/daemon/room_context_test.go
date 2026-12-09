package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRoomContextSettings(t *testing.T) {
	local := t.TempDir()
	on, off := true, false
	if err := Configure(local, Settings{RoomContext: &on}); err == nil {
		t.Fatal("enabled Room context for a local-only home")
	}
	home := t.TempDir()
	serviceTestHome(t, home)
	if _, err := ReadRoomContext(home); err == nil {
		t.Fatal("Room context enabled by default")
	}
	configure(t, home, Settings{RoomContext: &on})
	initial, err := ReadRoomContext(home)
	if err != nil || initial.Epoch == "" {
		t.Fatal("enable did not persist an epoch")
	}
	configure(t, home, Settings{RoomContext: &on})
	again, err := ReadRoomContext(home)
	if err != nil || again != initial {
		t.Fatal("repeated enable replaced the active epoch")
	}
	if err := writeJSON(home, roomCursorFile, roomCursor{LastSeq: 42}); err != nil {
		t.Fatal(err)
	}
	pins := newSigner(t).keySet(t)
	configure(t, home, Settings{KeySet: pins})
	rotated, err := ReadRoomContext(home)
	if err != nil || rotated.Epoch == initial.Epoch {
		t.Fatal("pin rotation did not change the epoch")
	}
	for _, name := range []string{"room-view.json", "room-sessions/state.json", "room-claims/queued.json"} {
		if err := writeFile(filepath.Join(home, filepath.Dir(name)), filepath.Base(name), []byte("{}")); err != nil {
			t.Fatal(err)
		}
	}
	configure(t, home, Settings{RoomContext: &off})
	if _, err := ReadRoomContext(home); err == nil {
		t.Fatal("disabled Room context is still available")
	}
	for _, name := range []string{"room-view.json", "room-sessions", "room-claims"} {
		if _, err := os.Stat(filepath.Join(home, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s survived opt-out", name)
		}
	}
	configure(t, home, Settings{RoomContext: &on})
	reenabled, err := ReadRoomContext(home)
	var cursor roomCursor
	decode(t, readFile(t, filepath.Join(home, roomCursorFile)), &cursor)
	if err != nil || reenabled.Epoch == rotated.Epoch || cursor.LastSeq != 42 {
		t.Fatal("re-enable must rotate the epoch and retain the cursor")
	}
}
