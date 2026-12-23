package adapter

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/team"
)

func TestTeamFinishReceiptIsRevisionBound(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	store := LocalStore{Home: home}
	receipt := team.Completion{
		Session: "0123abcdef45", Generation: "2026-01-01T10:00:00Z", Round: 1,
		Track: "project-a", Base: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Head: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", CompletedAt: time.Now(),
		Result: json.RawMessage(`{"approved":false}`), Review: json.RawMessage(`{"files":{}}`),
	}
	if created, err := store.Save(receipt); err != nil || !created {
		t.Fatalf("could not save receipt: %v", err)
	}
	if duplicate, err := store.Save(receipt); err != nil || duplicate {
		t.Fatalf("duplicate written: %v", err)
	}
	if _, found := store.Previous("project-b", receipt.Base, receipt.Head); found {
		t.Fatal("found a receipt from another project")
	}
	conflicting := receipt
	conflicting.Head = "cccccccccccccccccccccccccccccccccccccccc"
	if _, err := store.Save(conflicting); !errors.Is(err, ErrFinishRange) {
		t.Fatalf("changed range overwrote previous Finish: %v", err)
	}
	conflicting.Round++
	conflicting.CompletedAt = time.Now().Add(time.Minute)
	if _, err := store.Save(conflicting); err != nil {
		t.Fatal(err)
	}
	actual, found := store.Previous(receipt.Track, receipt.Base, receipt.Head)
	if !found || string(actual.Result) != string(receipt.Result) {
		t.Fatalf("missing finish result: %#v", actual)
	}
}

func TestLegacyFinishRequiresTheSamePersistedRevision(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	store := LocalStore{Home: home}
	receipt := team.Completion{
		Session: "0123abcdef45", Generation: "2026-01-01T10:00:00Z", Round: 2,
		Base:        "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Head:        "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		CompletedAt: time.Now().UTC(),
	}
	if _, err := store.Save(receipt); err != nil {
		t.Fatal(err)
	}
	card := team.Card{ID: receipt.Session, Round: receipt.Round, Base: receipt.Base, Head: receipt.Head}
	written := receipt.CompletedAt.Add(-time.Second)
	if found, ok := store.LegacyFinish(card, written); !ok || found.Generation != receipt.Generation {
		t.Fatal("could not restore the matching sealed round")
	}
	if _, ok := store.LegacyFinish(card, receipt.CompletedAt.Add(time.Second)); ok {
		t.Fatal("reused a receipt from before this review was written")
	}
	differentBase := card
	differentBase.Base = "cccccccccccccccccccccccccccccccccccccccc"
	if _, ok := store.LegacyFinish(differentBase, written); ok {
		t.Fatal("reused a receipt for a different base")
	}
	differentRound := card
	differentRound.Round++
	if _, ok := store.LegacyFinish(differentRound, written); ok {
		t.Fatal("reused a receipt for a different round")
	}
	card.Head = "cccccccccccccccccccccccccccccccccccccccc"
	if _, ok := store.LegacyFinish(card, written); ok {
		t.Fatal("reused a receipt for a different head")
	}
}

func TestTeamPrunesOnlyExpiredState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	store := LocalStore{Home: home}
	old := time.Now().Add(-40 * 24 * time.Hour)
	receipt := team.Completion{Session: "0123abcdef45", Generation: "2026-01-01T10:00:00Z", Round: 1, CompletedAt: old}
	if _, err := store.Save(receipt); err != nil {
		t.Fatal(err)
	}
	path, err := store.completionPath(receipt.Session, receipt.Generation, receipt.Round)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, "crit", "team-snapshots")
	expired := filepath.Join(root, "00112233445566778899001122334455")
	fresh := filepath.Join(root, "11223344556677889900112233445566")
	for _, dir := range []string{expired, fresh} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(expired, old, old); err != nil {
		t.Fatal(err)
	}
	before := time.Now().AddDate(0, 0, -30)
	preview, err := store.Prune(before, false)
	if err != nil || preview.Receipts != 1 || preview.Snapshots != 1 {
		t.Fatalf("unexpected preview: %+v %v", preview, err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Prune(before, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{path, expired} {
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expired entry still exists: %v", err)
		}
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("fresh snapshot removed: %v", err)
	}
}
