package main

import (
	"testing"

	"github.com/multiplexer-si/openplexer/internal/daemon"
)

func TestConfigureRoomContextFlag(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	c := newCLI(t)
	c.must(exitFailure, "configure", "--room-context", "on")
	home := t.TempDir()
	newAgeHub(t, home, "https://hub.example")
	c.must(exitOK, "--home", home, "configure", "--room-context", "on")
	if binding, err := daemon.ReadRoomContext(home); err != nil || binding.Epoch == "" {
		t.Fatal("configure on did not enable the selected home")
	}
	c.must(exitUsage, "--home", home, "configure", "--room-context", "ON")
	c.must(exitUsage, "--home", home, "configure", "--room-context=on", "--room-context=off")
	c.must(exitOK, "--home", home, "configure", "--room-context", "off")
	if _, err := daemon.ReadRoomContext(home); err == nil {
		t.Fatal("configure off did not disable the selected home")
	}
}
