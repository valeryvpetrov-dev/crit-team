package adapter

import (
	"github.com/tomasz-tomczyk/crit/internal/team"
	"testing"
)

func TestSoundOnlyForNewAssignments(t *testing.T) {
	count := 0
	update := assignmentUpdates(func() { count++ })
	card := team.Card{Plugin: "sample", ID: "one", Head: "a", State: "assigned"}
	initial := team.Listing{Reviews: []team.Card{card}}
	update(initial)
	update(initial)
	update(team.Listing{Errors: []string{"source unavailable"}})
	update(initial)
	update(team.Listing{Reviews: []team.Card{{State: "open", ID: "local", SourceID: "one", Plugin: "sample", Head: "a"}}})
	update(initial)
	if count != 0 {
		t.Fatalf("unexpected alerts on initial load, repeat or recovery: %d", count)
	}
	card.Head = "b"
	second := team.Card{Plugin: "sample", ID: "two", Head: "c", State: "assigned"}
	next := team.Listing{Reviews: []team.Card{card, second}}
	update(next)
	update(next)
	if count != 1 {
		t.Fatalf("expected one signal per changed listing, got %d", count)
	}
	second.Head = "d"
	update(team.Listing{Reviews: []team.Card{card, second}})
	if count != 2 {
		t.Fatalf("expected an alert on a new revision, got %d", count)
	}
	if (Config{Sound: "off"}).AssignmentUpdates() != nil {
		t.Fatal("disabled sound registered a listener")
	}
}
