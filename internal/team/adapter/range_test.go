package adapter

import (
	"context"
	"path/filepath"
	"testing"
)

func TestDemoAndLocalRange(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	ctx := context.Background()
	target, err := Demo(ctx, home)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Demo(ctx, home)
	if err != nil || second.Head != target.Head || second.Base != target.Base {
		t.Fatal("unstable demo", err)
	}
	dir := target.Repository
	for _, args := range [][]string{{"branch", "feature", target.Head}, {"checkout", "-q", "-b", "trunk", target.Base}, {"commit", "--allow-empty", "-qm", "Base change"}} {
		if _, err := git(ctx, dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	pinned, err := ResolveRange(ctx, dir, "trunk", "feature", "")
	if err != nil || pinned.Base != target.Base || pinned.Head != target.Head {
		t.Fatal("wrong common ancestor", err)
	}
	for _, args := range [][3]string{{"trunk", "", ""}, {"-help", "feature", ""}, {"feature", "missing", ""}, {"trunk", "feature", "feature"}} {
		if _, err := ResolveRange(ctx, dir, args[0], args[1], args[2]); err == nil {
			t.Error("accepted invalid range", args)
		}
	}
	pinned.PreviousTrack = "another clone"
	if _, _, err := (GitReview{Home: home}).snapshot(ctx, pinned); err == nil {
		t.Fatal("reused a finish from a different clone")
	}
}

func TestLocalReviewURL(t *testing.T) {
	for host, want := range map[string]string{
		"": "http://127.0.0.1:8000", "localhost": "http://127.0.0.1:8000",
		"127.0.0.2": "http://127.0.0.2:8000", "::1": "http://[::1]:8000",
		"0.0.0.0": "", "::": "", "example.org": "", "192.0.2.1": "",
	} {
		if got := localReviewURL(host, 8000); got != want {
			t.Errorf("%q: got %q, want %q", host, got, want)
		}
	}
}
