package inbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/team/adapter"
	"github.com/tomasz-tomczyk/crit/internal/team/inbox"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
	"github.com/tomasz-tomczyk/crit/plugins"
)

func installExtensions(t *testing.T, names ...string) string {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("requires Python")
	}
	home := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME"} {
		t.Setenv(key, home)
	}
	for _, name := range names {
		if err := plugins.Run([]string{"enable", name}); err != nil {
			t.Fatal(err)
		}
	}
	syncTeamConfig(t, home)
	return home
}

func syncTeamConfig(t *testing.T, home string) {
	t.Helper()
	if !userdirs.IsTeam() {
		source := filepath.Join(home, "crit-team", "team.json")
		data, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		dir := userdirs.ConfigDir(home)
		if err = os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, "team.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

type fakeAssignments struct {
	target team.Target
	reply  time.Time
	opened atomic.Int32
}

func (s *fakeAssignments) Call(_ context.Context, operation string, input, output any) error {
	switch operation {
	case team.OpenReview:
		s.opened.Add(1)
		*output.(*team.Target) = s.target
	case team.ListReviews:
		card := team.Card{ID: "change", Title: "Review", Head: s.target.Head, Started: time.Unix(100, 0)}
		request, _ := input.(map[string]any)
		finished, _ := request["followup"].(map[string]time.Time)
		if !finished["change"].IsZero() {
			card.ActivityAt = s.reply
		}
		*output.(*[]team.Card) = []team.Card{card}
	default:
		return errors.New("unexpected operation")
	}
	return nil
}

func TestInboxReturnsRepliesOnSameCommit(t *testing.T) {
	home := installExtensions(t, "review-followup", "review-priority", "review-estimator", "review-analytics")
	source := &fakeAssignments{target: team.Target{Head: strings.Repeat("a", 40)}}
	store := adapter.LocalStore{Home: home}
	receipt := team.Completion{Plugin: "demo", SourceID: "change", Generation: "2026-03-01T10:00:00Z", Round: 1,
		Session: "abcdabcdabcd", Head: source.target.Head, CompletedAt: time.Unix(110, 0), Result: json.RawMessage(`{"approved":true}`)}
	if _, err := store.Save(receipt); err != nil {
		t.Fatal(err)
	}
	queue := team.Queue{Store: store, Followup: true, Sources: []team.Source{{Name: "demo", Plugin: source, QueueHints: true}}}
	handler := inbox.Handler(queue, 12345, 30, false, "sample", nil, nil, adapter.QueueExtensions(home, queue))
	poll := func() team.Listing {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:12345/api/reviews", nil)
		r.Header.Set("Authorization", "Bearer sample")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		var list team.Listing
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list.Errors) > 0 {
			t.Fatal(w.Body.String())
		}
		return list
	}
	if list := poll(); len(list.Reviews) != 1 || list.Analytics["approved"] != 1 {
		t.Fatalf("expected one Finish: %+v", list)
	}
	// A legacy source cannot distinguish a quiet review from an unseen reply.
	queue.Sources[0].QueueHints = false
	if list := poll(); len(list.Reviews) != 2 || list.Reviews[0].Followup != "unknown" {
		t.Fatalf("hid assignment from legacy source: %+v", list)
	}
	queue.Sources[0].QueueHints = true
	source.reply = time.Unix(120, 0)
	list := poll()
	if len(list.Reviews) != 2 || list.Reviews[0].Followup != "reply" || list.Reviews[0].Priority != 3 || list.Reviews[0].EstimateMinutes < 1 || list.Analytics["approved"] != 1 {
		t.Fatalf("missing reply: %+v", list)
	}
	if err := plugins.Run([]string{"disable", "review-analytics"}); err != nil {
		t.Fatal(err)
	}
	syncTeamConfig(t, home)
	list = poll()
	if list.Analytics != nil || list.Reviews[0].EstimateMinutes < 1 {
		t.Fatalf("unexpected analytics after opt-out: %+v", list)
	}
}

func TestPreloaderCreatesReusableSnapshotWithoutOpeningReview(t *testing.T) {
	t.Setenv("CRIT_TEAM_AI", "")
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("repository grants require filesystem identity support")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("requires Git")
	}
	home := installExtensions(t, "review-preloader")
	provider := filepath.Join(home, "example-provider")
	code := `#!/usr/bin/env python3
import json,sys,os
request=json.load(sys.stdin)
assert request["operation"]=="review.suggest" and "after" in request["data"]["diff"]
with open(os.path.join(os.environ["HOME"],"calls"),"a") as log:
    log.write("call\n")
draft=dict(path="example.txt",side="new",line=1,body="Review this change.")
print(json.dumps(dict(id=request["id"],version=1,data=dict(review_drafts=[draft]))))
`
	if err := os.WriteFile(provider, []byte(code), 0700); err != nil {
		t.Fatal(err)
	}
	if err := plugins.Run([]string{"enable", "ai-review", provider}); err != nil {
		t.Fatal(err)
	}
	syncTeamConfig(t, home)
	dir := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "--quiet", "--template=")
	cfg, err := adapter.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.ChangePrivacy("allow", dir, true); err != nil {
		t.Fatal(err)
	}
	revision := func(body string) string {
		if err := os.WriteFile(filepath.Join(dir, "example.txt"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		git("add", "example.txt")
		return git("-c", "user.name=Example", "-c", "user.email=demo@example.invalid", "commit-tree", git("write-tree"), "-m", "fixture")
	}
	source := &fakeAssignments{target: team.Target{Base: revision("before\n"), Head: revision("after\n"), Repository: dir, Label: "Example"}}
	queue := team.Queue{Store: adapter.LocalStore{Home: home}, Sources: []team.Source{{Name: "demo", Plugin: source}}}
	update := adapter.QueueExtensions(home, queue)
	poll := func() team.Card {
		data := queue.Listing(t.Context())
		update(t.Context(), &data)
		if len(data.Errors) > 0 || len(data.Reviews) != 1 {
			t.Fatalf("unexpected queue: %+v", data)
		}
		return data.Reviews[0]
	}
	waitForSnapshot := func(expectedCalls int32, expectedState string) {
		t.Helper()
		if card := poll(); card.Preparation != "preparing" {
			t.Fatalf("expected background preparation, got %+v", card)
		}
		deadline := time.Now().Add(10 * time.Second)
		for {
			card := poll()
			if card.Preparation == expectedState {
				if (expectedState != "failed" && (card.Files != 1 || card.Lines != 2)) || source.opened.Load() != expectedCalls || card.URL != "" {
					t.Fatalf("wrong snapshot: %+v", card)
				}
				break
			}
			if card.Preparation != "preparing" || time.Now().After(deadline) {
				t.Fatalf("snapshot did not finish: %+v", card)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitForSnapshot(1, "ready")
	files, _ := filepath.Glob(filepath.Join(userdirs.StateDir(home), "team-snapshots", "*", ".git", "crit-team-base"))
	if len(files) != 1 {
		t.Fatalf("missing snapshot: %v", files)
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(files[0]), "crit-team-prepared-guide.json"))
	if err != nil || !strings.Contains(string(data), "Review this change.") {
		t.Fatalf("missing prepared suggestions: %v %s", err, data)
	}
	// Simulate a fresh Inbox with no in-memory jobs. The source must
	// verify the assignment again even when the guide is reusable.
	update = adapter.QueueExtensions(home, queue)
	waitForSnapshot(2, "restored")
	// The source can change the conversation without changing HEAD or
	// the list timestamp. A restart must then recompute the analysis.
	source.target.Discussions = []team.Discussion{{Messages: []team.Message{{Body: "Please check weekends."}}}}
	update = adapter.QueueExtensions(home, queue)
	waitForSnapshot(3, "ready")
	source.target.Own = true
	update = adapter.QueueExtensions(home, queue)
	waitForSnapshot(4, "failed")
	source.target.Own = false
	if err := plugins.Run([]string{"disable", "ai-review"}); err != nil {
		t.Fatal(err)
	}
	syncTeamConfig(t, home)
	source.target.Head = revision("after again\n")
	waitForSnapshot(5, "ready")
	if err := plugins.Run([]string{"enable", "ai-review", provider}); err != nil {
		t.Fatal(err)
	}
	if err := plugins.Run([]string{"disable", "review-preloader"}); err != nil {
		t.Fatal(err)
	}
	syncTeamConfig(t, home)
	source.target.Head = revision("after third\n")
	if card := poll(); card.Preparation != "" || source.opened.Load() != 5 {
		t.Fatalf("unexpected preparation after opt-out: %+v", card)
	}
	calls, err := os.ReadFile(filepath.Join(home, "calls"))
	if err != nil || string(calls) != "call\ncall\n" {
		t.Fatalf("unexpected provider calls: %v %q", err, calls)
	}
}

func TestUnavailableExtensionDoesNotBreakOtherProviders(t *testing.T) {
	home := installExtensions(t, "review-priority", "review-estimator")
	cfg, err := adapter.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	cmd, _ := cfg.Extension("review-priority")
	if err := os.Rename(cmd.Args[3], cmd.Args[3]+".disabled"); err != nil {
		t.Fatal(err)
	}
	queue := team.Queue{}
	data := team.Listing{Reviews: []team.Card{{State: "assigned", ID: "change"}}}
	adapter.QueueExtensions(home, queue)(t.Context(), &data)
	if len(data.Errors) != 1 || len(data.Reviews) != 1 || data.Reviews[0].EstimateMinutes == 0 {
		t.Fatalf("error isolation: %+v", data)
	}
}
