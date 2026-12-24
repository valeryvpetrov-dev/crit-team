package adapter

import (
	"context"
	"errors"
	"strings"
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

type notificationStore struct{ team.Store }

func (notificationStore) Live(context.Context) ([]team.Card, error) { return nil, nil }
func (notificationStore) Recent(int) ([]team.Card, error)           { return nil, nil }

type notificationSource struct {
	card *team.Card
	err  error
}

func (s *notificationSource) Call(_ context.Context, _ string, _ any, result any) error {
	if s.card != nil {
		*result.(*[]team.Card) = []team.Card{*s.card}
	}
	return s.err
}

func TestSoundFollowsSuccessfulQueuePolls(t *testing.T) {
	source := &notificationSource{}
	q := team.Queue{Store: notificationStore{}, Sources: []team.Source{
		{Name: "docs", Plugin: source},
		{Name: "other", Plugin: &notificationSource{err: errors.New("offline")}},
	}}
	count := 0
	update := assignmentUpdates(func() { count++ })
	update(1, q.Listing(t.Context()))
	source.card = &team.Card{ID: "one", Title: "Schedule", Head: strings.Repeat("a", 40)}
	update(2, q.Listing(t.Context()))
	if count != 1 {
		t.Fatalf("expected one new assignment after an empty result, got %d", count)
	}
	finished := team.Card{State: "finished", Plugin: "docs", SourceID: "one", Head: source.card.Head}
	update(3, team.Listing{Polled: []string{"docs"}, Reviews: []team.Card{finished}})
	assigned := q.Listing(t.Context())
	assigned.Reviews = append(assigned.Reviews, finished)
	update(4, assigned)
	if count != 2 {
		t.Fatalf("missed reassignment after Finish, got %d signals", count)
	}
}
