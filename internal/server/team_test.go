package server

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/session"
	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/team/adapter"
	"github.com/tomasz-tomczyk/crit/internal/teamaccess"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
)

func TestInboxProjectDoesNotReplaceTitle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	dir := filepath.Join(userdirs.StateDir(home), "team-snapshots", "fixture")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// Match the canonical working directory received by a real server.
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{homeDir: home, projectDir: dir}
	for _, repo := range []string{"shelves", "hours"} {
		meta := adapter.Snapshot{Project: repo, GroupLabel: "Library", Plugin: "sample"}
		data, err := json.Marshal(meta)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, teamaccess.SnapshotFilename), data, 0600); err != nil {
			t.Fatal(err)
		}
		info := session.SessionInfo{RepoName: "fixture", Mode: "git"}
		if card := s.teamCardFor(info); card.Title != repo || card.Project != "Library" {
			t.Fatalf("wrong repository title or group: %+v", card)
		}
		info.Story = &session.Story{Prologue: &session.StoryPrologue{Title: "Weekend schedule"}}
		if card := s.teamCardFor(info); card.Title != "Weekend schedule" || card.Project != "Library" {
			t.Fatalf("wrong guide title or group: %+v", card)
		}
	}
}

func TestRestoredTeamFinishDoesNotMarkADifferentRangeFinished(t *testing.T) {
	const base = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const previousHead = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const currentHead = "cccccccccccccccccccccccccccccccccccccccc"
	s := &Server{homeDir: t.TempDir(), teamResumedFinish: &team.Completion{
		Generation: "2026-01-01T10:00:00Z", Round: 2, Base: base, Head: previousHead,
	}}
	info := session.SessionInfo{SessionKey: "0123abcdef45", Mode: "git", ReviewRound: 2,
		Focus: session.Focus{Kind: session.FocusRange, BaseSHA: base, HeadSHA: currentHead}}
	card := s.teamCardFor(info)
	if card.State != "open" || card.Generation == s.teamResumedFinish.Generation {
		t.Fatal("a different range was marked finished")
	}
	if _, _, err := s.finishTeamReview(card, session.CritJSON{}, nil); !errors.Is(err, adapter.ErrFinishRange) {
		t.Fatalf("want a conflict for a changed range before the next round starts, got %v", err)
	}
	info.Focus.HeadSHA = previousHead
	card = s.teamCardFor(info)
	if card.State != "finished" || card.Generation != s.teamResumedFinish.Generation {
		t.Fatal("the saved range did not retain its completed generation")
	}
}

func TestRestoreTeamFinishKeepsUnfinishedRoundOpen(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	s := &Server{homeDir: home, teamCheckpoint: &session.CritJSON{
		ReviewRound: 2, TeamFinishGeneration: "2026-01-01T10:00:00Z",
	}}
	sess := &session.Session{SessionKey: "0123abcdef45", Mode: "files", ReviewRound: 2}
	sess.SetAwaitingFirstReview(true)
	store := adapter.LocalStore{Home: home}
	if _, err := store.Save(team.Completion{
		Session: sess.SessionKey, Round: 1, Generation: s.teamCheckpoint.TeamFinishGeneration,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreTeamFinish(sess); err != nil {
		t.Fatal(err)
	}
	if !sess.IsAwaitingFirstReview() || sess.GetReviewRound() != 2 || s.teamResumedFinish != nil {
		t.Fatal("restarting an unfinished round must keep it open")
	}
}

func TestRestoreTeamFinishDoesNotReuseLegacyReceiptForANewManifest(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	s := &Server{homeDir: home, teamCheckpoint: &session.CritJSON{ReviewRound: 1, TeamManifest: true}}
	sess := &session.Session{SessionKey: "0123abcdef45", Mode: "files", ReviewRound: 1}
	sess.SetAwaitingFirstReview(true)
	store := adapter.LocalStore{Home: home}
	if _, err := store.Save(team.Completion{
		Session: sess.SessionKey, Round: 1, Generation: "2026-01-01T10:00:00Z",
		CompletedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreTeamFinish(sess); err != nil {
		t.Fatal(err)
	}
	if !sess.IsAwaitingFirstReview() || s.teamResumedFinish != nil {
		t.Fatal("a fresh manifest must not inherit the previous review's receipt")
	}
}
