package adapter

import (
	"encoding/json"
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
	actual, found := store.Previous(receipt.Track, receipt.Base, receipt.Head)
	if !found || string(actual.Result) != string(receipt.Result) {
		t.Fatalf("missing finish result: %#v", actual)
	}
}
