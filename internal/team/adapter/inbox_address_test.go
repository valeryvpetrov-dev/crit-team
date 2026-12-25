package adapter

import (
	"strings"
	"testing"
)

func TestEmbeddedInboxRegistration(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	store := LocalStore{Home: home}
	first, next := strings.Repeat("x", 43), strings.Repeat("y", 43)
	remove, err := store.RegisterInbox(38001, first)
	if err != nil {
		t.Fatal(err)
	}
	if store.InboxPort(1) != 38001 || store.FramePort(first) != 38001 || store.FramePort("") != 0 || store.FramePort(next) != 0 {
		t.Fatal("wrong frame permission")
	}
	stop, err := store.RegisterInbox(38002, next)
	if err != nil {
		t.Fatal(err)
	}
	if store.FramePort(first) != 38001 || store.FramePort(next) != 38002 || store.FramePort(strings.Repeat("/", 43)) != 0 {
		t.Fatal("parallel frame registrations")
	}
	remove()
	if store.FramePort(first) != 0 || store.FramePort(next) != 38002 {
		t.Fatal("stale registration")
	}
	stop()
	if store.FramePort(next) != 0 || store.InboxPort(1) != 1 {
		t.Fatal("registration survived shutdown")
	}
	clear, err := store.RegisterInbox(38002, "")
	if err != nil {
		t.Fatal(err)
	}
	defer clear()
	if store.FramePort(next) != 0 || store.InboxPort(1) != 38002 {
		t.Fatal("standalone mode allowed a frame")
	}
}
