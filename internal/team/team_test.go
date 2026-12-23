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

type recordingSource struct{ request map[string]string }

func (s *recordingSource) Call(_ context.Context, _ string, input, output any) error {
	s.request = input.(map[string]string)
	*(output.(*Target)) = Target{Base: s.request["head"], Head: s.request["head"]}
	return nil
}

func TestQueueSendsScopeOnlyOnRequest(t *testing.T) {
	head := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	for _, include := range []bool{false, true} {
		source := &recordingSource{}
		queue := Queue{Sources: []Source{{Name: "example", Plugin: source, IncludeScope: include}}, Reopen: &testReopen{}}
		if _, err := queue.Open(context.Background(), "example", "change", head, "layer"); err != nil {
			t.Fatal(err)
		}
		if scope, ok := source.request["scope"]; ok != include || (ok && scope != "layer") {
			t.Fatalf("unexpected scope: %#v", source.request)
		}
	}
}
