package adapter

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
)

func TestIncomingAutoReview(t *testing.T) {
	requireRepositoryIdentity(t)
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	provider := filepath.Join(home, "review provider")
	source := `#!/usr/bin/env python3
from pathlib import Path
import json,sys
req = json.load(sys.stdin)
ctx = req["data"]
assert "private.txt" not in str(ctx) and "Secret discussion" not in str(ctx)
with (Path.home()/"calls").open("a") as out:
    print(req["operation"],file=out)
if req["operation"] == "review.prepare":
    assert "+16" in ctx["diff"] and len(ctx["hunks"]) == 2
    data = {"overview":"Longer hours", "chapters":[{"blocks":[0,1],"title":"Hours","summary":"Closes later",
            "before":"Closes at two","after":"Closes at four"}],
            "review_drafts":[{"path":"hours.py","line":1,"side":"new","body":"Check holidays."}]}
elif req["operation"] == "visual.compare":
    assert "diff" not in ctx and "review_drafts" not in str(ctx)
    image="` + guideImage(t) + `"
    data = {"chapters":[{"id":ctx["chapters"][0]["id"],"comparison":{"before":"2 pm","after":"4 pm"},
            "screenshots":{"before":image,"after":image}}]}
else:
    raise ValueError("unexpected call")
print(json.dumps({"version":1,"id":req["id"],"data":data}))
`
	if err := os.WriteFile(provider, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"auto-review", "visual-diff", "review-preloader"} {
		args := []string{"-I", "-B", "../../../plugins/manage.py", "enable", name}
		if name != "review-preloader" {
			args = append(args, provider)
		}
		if out, err := exec.Command(python, args...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	if !userdirs.IsTeam() {
		if err := os.Symlink(filepath.Join(home, "crit-team"), userdirs.ConfigDir(home)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(home, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	scope, req := guideFixture()
	meta := Snapshot{RepositoryID: grantFixture(t, cfg, home, false), Plugin: "sample", SourceID: "one", Title: req.Title, SourceBase: req.Base, Head: req.Head, Track: "project",
		Discussions: []team.Discussion{{Messages: []team.Message{{Body: "Secret discussion"}}}}}
	if err := cfg.PrepareGuide(t.Context(), home, scope, meta); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "calls")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("manual grant triggered background provider")
	}
	if err = cfg.ChangePrivacy("allow", home, true); err != nil {
		t.Fatal(err)
	}
	if err = cfg.PrepareGuide(t.Context(), home, scope, meta); err != nil {
		t.Fatal(err)
	}
	calls, err := os.ReadFile(path)
	if err != nil || string(calls) != "review.prepare\nvisual.compare\n" {
		t.Fatalf("warm: %q %v", calls, err)
	}
	g, err := cfg.BuildGuide(t.Context(), home, scope, req, meta, nil)
	if err != nil || g.Prologue.Overview != "Longer hours" || len(g.Prologue.ReviewDrafts) != 1 || g.Chapters[0].Screenshots == nil {
		t.Fatalf("open: %v %v", g.Prologue, err)
	}
	calls, err = os.ReadFile(path)
	if err != nil || string(calls) != "review.prepare\nvisual.compare\n" {
		t.Fatalf("cache miss: %q %v", calls, err)
	}
	if err = cfg.ChangePrivacy("deny", home, false); err != nil {
		t.Fatal(err)
	}
	cfg.Extensions["visual-diff"] = false
	blocked, err := cfg.BuildGuide(t.Context(), home, scope, req, meta, nil)
	if err != nil || len(blocked.Prologue.ReviewDrafts) != 0 || blocked.Prologue.Overview == "Longer hours" {
		t.Fatal("revoked provider result reused", err)
	}
	if err = cfg.ChangePrivacy("allow", home, true); err != nil {
		t.Fatal(err)
	}
	own := meta
	own.Own = true
	agent, stack, followup, incomplete := meta, meta, meta, meta
	agent.AgentGuide, stack.Stack, followup.Previous = true, true, req.Head
	incomplete.Discussions = []team.Discussion{{Notice: "not verified"}}
	for _, other := range []Snapshot{{}, own, agent, stack, followup, incomplete} {
		if _, err := cfg.BuildGuide(t.Context(), home, scope, req, other, nil); err != nil {
			t.Fatal(err)
		}
	}
	if latest, _ := os.ReadFile(path); string(latest) != string(calls) {
		t.Fatalf("unexpected disclosure: %q", latest)
	}
	// Invalid block references must not silently produce a partial guide.
	if err := os.WriteFile(provider, []byte(strings.Replace(source, "[0,1]", "[0,0]", 1)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := cfg.PrepareGuide(t.Context(), home, scope, meta); err == nil {
		t.Fatal("invalid provider accepted")
	}
	fallback, err := cfg.BuildGuide(t.Context(), home, scope, req, meta, nil)
	if err != nil || len(fallback.Prologue.ReviewDrafts) != 0 || fallback.Prologue.Overview == "Longer hours" {
		t.Fatal("provider failure lost local fallback", err)
	}
}
