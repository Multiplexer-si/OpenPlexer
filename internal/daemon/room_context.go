package daemon

import (
	"crypto/rand"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const roomViewFile = "room-view.json"

var errRoomContextUnavailable = errors.New("Room context is unavailable")

// RoomBinding identifies the stream independently of credential and epoch changes.
type RoomBinding struct {
	HubOrigin string `json:"hub_origin,omitempty"`
	Room      string `json:"room,omitempty"`
	Member    string `json:"member,omitempty"`
}

func (h hubClient) roomBinding() RoomBinding {
	// The client has already validated the origin. Normalize equivalent
	// spellings for local records without changing the request URL.
	u, _ := url.Parse(h.origin)
	port := u.Port()
	if port == "" {
		port = "443"
		if u.Scheme == "http" {
			port = "80"
		}
	}
	origin := u.Scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port)
	return RoomBinding{HubOrigin: origin, Room: h.project, Member: h.member}
}

// RoomContext is the enabled Room binding and epoch of a selected home.
type RoomContext struct {
	RoomBinding
	Epoch string `json:"epoch"`
}

func (c config) roomContext(binding RoomBinding) (RoomContext, error) {
	if !c.RoomContext || c.RoomContextEpoch == "" {
		return RoomContext{}, errRoomContextUnavailable
	}
	return RoomContext{RoomBinding: binding, Epoch: c.RoomContextEpoch}, nil
}

// ReadRoomContext reads the local settings for a home already selected by
// the caller. It exposes no member credential.
func ReadRoomContext(home string) (RoomContext, error) {
	cfg, err := readConfig(home)
	if err != nil {
		return RoomContext{}, errRoomContextUnavailable
	}
	client, err := cfg.client()
	if err != nil {
		return RoomContext{}, errRoomContextUnavailable
	}
	return cfg.roomContext(client.roomBinding())
}

func (c *config) updateRoomContext(enabled *bool, trustChanged bool) error {
	if enabled != nil {
		c.RoomContext = *enabled
	}
	switch {
	case !c.RoomContext:
		c.RoomContextEpoch = ""
	case !c.hasHubSettings():
		return errors.New("Room context requires a hub home")
	case c.RoomContextEpoch == "" || trustChanged:
		c.RoomContextEpoch = rand.Text()
	}
	return nil
}

func cleanupRoomContext(home string) error {
	var err error
	for _, name := range []string{roomViewFile, "room-sessions", "room-claims"} {
		err = errors.Join(err, os.RemoveAll(filepath.Join(home, name)))
	}
	return err
}
