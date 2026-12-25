package adapter

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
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

func TestInboxFrameCrash(t *testing.T) {
	key := strings.Repeat("a", 43)
	if home := os.Getenv("CRIT_TEST_FRAME_CHILD"); home != "" {
		store := LocalStore{Home: home}
		stop, err := store.RegisterInbox(38001, key)
		if err != nil {
			t.Fatal(err)
		}
		defer stop()
		_, _ = os.Stdout.WriteString("ready\n")
		time.Sleep(time.Minute)
		return
	}
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	store := LocalStore{Home: home}
	other := strings.Repeat("b", 43)
	stop, err := store.RegisterInbox(38002, other)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestInboxFrameCrash$")
	cmd.Env = append(os.Environ(), "CRIT_TEST_FRAME_CHILD="+home)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	live := store.FramePort(key)
	err = cmd.Process.Kill()
	_ = cmd.Wait()
	if line != "ready\n" || live != 38001 || err != nil {
		t.Fatalf("startup or kill failed: %q, %d, %v", line, live, err)
	}
	if store.FramePort(key) != 0 || store.FramePort(other) != 38002 {
		t.Fatal("wrong frame permission after crash")
	}
}
