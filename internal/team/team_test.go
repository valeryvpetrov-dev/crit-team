package team

import (
	"context"
	"testing"
)

type testSource struct{ target Target }

func (s testSource) Call(_ context.Context, _ string, _ any, output any) error {
	*(output.(*Target)) = s.target
	return nil
}

type testReopen struct{ target Target }

func (r *testReopen) Open(_ context.Context, target Target) (string, error) {
	r.target = target
	return "http://127.0.0.1:8000", nil
}

func TestQueueOpensPinnedSelections(t *testing.T) {
	layer := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	head := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	stack := "cccccccccccccccccccccccccccccccccccccccc"
	previous := "dddddddddddddddddddddddddddddddddddddddd"
	target := Target{Base: layer, Head: head, FullBase: stack, Previous: previous, PreviousBase: layer}
	reopen := &testReopen{}
	queue := Queue{Sources: []Source{{Name: "example", Plugin: testSource{target}}}, Reopen: reopen}
	for _, test := range []struct {
		scope, base, previous string
	}{
		{"layer", layer, ""},
		{"stack", stack, ""},
		{"delta", layer, previous},
	} {
		t.Run(test.scope, func(t *testing.T) {
			if _, err := queue.Open(context.Background(), "example", "change", head, test.scope); err != nil {
				t.Fatal(err)
			}
			if reopen.target.Base != test.base || reopen.target.Previous != test.previous ||
				reopen.target.Track != "example:change" || reopen.target.Head != head {
				t.Fatalf("wrong scope: %#v", reopen.target)
			}
		})
	}
	if _, err := queue.Open(context.Background(), "example", "change", layer, "layer"); err == nil {
		t.Fatal("opened a different revision")
	}
	queue.DisableDelta = true
	if _, err := queue.Open(context.Background(), "example", "change", head, "delta"); err == nil {
		t.Fatal("opened a disabled delta")
	}
}

func TestQueueDoesNotSubstituteSingleLayerForUnavailableStack(t *testing.T) {
	head := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	target := Target{Base: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Head: head}
	reopen := &testReopen{}
	queue := Queue{Sources: []Source{{Name: "example", Plugin: testSource{target}}}, Reopen: reopen}
	if _, err := queue.Open(context.Background(), "example", "change", head, "stack"); err == nil || reopen.target.Head != "" {
		t.Fatal("opened just one layer after the stack became unavailable")
	}
}

type priorStore struct {
	Store
	cards []Card
}

func (s priorStore) Recent(int) ([]Card, error) { return s.cards, nil }

func TestDeltaFromLocalFinish(t *testing.T) {
	base := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	head := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	old := "cccccccccccccccccccccccccccccccccccccccc"
	target := Target{Base: base, Head: head}
	reopen := &testReopen{}
	q := Queue{Sources: []Source{{Name: "example", Plugin: testSource{target}}}, Reopen: reopen}
	prior := Card{Plugin: "example", SourceID: "change", Track: "local", Head: old, SourceBase: base}
	for _, mutate := range []func(*Card){
		func(c *Card) { c.Stack = true }, func(c *Card) { c.Plugin = "other" },
		func(c *Card) { c.SourceID = "other" }, func(c *Card) { c.Head = head },
		func(c *Card) { c.SourceBase = "" },
	} {
		c := prior
		mutate(&c)
		q.Store = priorStore{cards: []Card{c}}
		if _, err := q.Open(context.Background(), "example", "change", head, "delta"); err == nil {
			t.Fatal("opened stale delta or silently substituted full review")
		}
	}
	q.Store = priorStore{cards: []Card{prior}}
	if _, err := q.Open(context.Background(), "example", "change", head, "delta"); err != nil {
		t.Fatal(err)
	}
	if reopen.target.Previous != old || reopen.target.PreviousBase != base || reopen.target.PreviousTrack != "local" {
		t.Fatalf("wrong previous range: %+v", reopen.target)
	}
}

func TestEqualStackAndLayerShareSingleLayerHistory(t *testing.T) {
	base := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	head := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	target := Target{Base: base, Head: head, FullBase: base}
	reopen := &testReopen{}
	q := Queue{Sources: []Source{{Name: "example", Plugin: testSource{target}}}, Reopen: reopen}
	for _, scope := range []string{"stack", "layer", "stack"} {
		if _, err := q.Open(context.Background(), "example", "change", head, scope); err != nil {
			t.Fatal(err)
		}
		if reopen.target.Stack || reopen.target.Track != "example:change" {
			t.Fatal("equal stack replaced layer")
		}
	}
}
