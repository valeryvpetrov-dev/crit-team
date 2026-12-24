package adapter

import (
	"testing"

	"github.com/tomasz-tomczyk/crit/internal/team"
)

func TestSoundOnlyForNewAssignments(t *testing.T) {
	count := 0
	apply := assignmentUpdates(func() { count++ })
	var poll uint64
	update := func(list team.Listing) {
		poll++
		if len(list.Errors) == 0 {
			list.Polled = []string{"sample"}
		}
		apply(poll, list)
	}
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

func TestIndependentSourceBaselines(t *testing.T) {
	count := 0
	update := assignmentUpdates(func() { count++ })
	partial := team.Listing{Polled: []string{"docs"}, Errors: []string{"remote failed"}}
	update(1, partial)
	doc := team.Card{Plugin: "docs", State: "assigned", ID: "file", Head: "a"}
	newer := partial
	newer.Reviews = []team.Card{doc}
	update(3, newer)
	if count != 1 {
		t.Fatal("unavailable remote suppressed local document")
	}
	update(2, partial)
	update(4, newer)
	remote := team.Card{Plugin: "remote", State: "assigned", ID: "pr", Head: "b"}
	complete := team.Listing{Polled: []string{"docs", "remote"}, Reviews: []team.Card{doc, remote}}
	update(5, complete)
	if count != 1 {
		t.Fatal("late poll or first remote result rang again")
	}
	update(6, partial)
	complete.Reviews = []team.Card{remote}
	update(7, complete)
	if count != 1 {
		t.Fatal("source recovery repeated an unchanged revision")
	}
	complete.Reviews[0].Head = "c"
	update(8, complete)
	if count != 2 {
		t.Fatal("missed remote update after recovery")
	}
}
