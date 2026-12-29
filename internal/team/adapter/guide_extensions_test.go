package adapter

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tomasz-tomczyk/crit/internal/session"
	"github.com/tomasz-tomczyk/crit/internal/story"
	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
)

func guideFixture() (session.StoryScope, team.GuideRequest) {
	scope := session.StoryScope{BaseSHA: strings.Repeat("a", 40), HeadSHA: strings.Repeat("b", 40),
		Files: []session.StoryScopeFile{
			{Path: "hours.py", Hunks: []session.StoryScopeHunk{
				{OldStart: 1, RawLines: []session.StoryScopeLine{{Type: "del", OldNum: 1, Content: "14"}, {Type: "add", NewNum: 1, Content: "16"}}},
				{OldStart: 10, RawLines: []session.StoryScopeLine{{Type: "del", OldNum: 10, Content: "no"}, {Type: "context", OldNum: 11, NewNum: 10, Content: "wait"}, {Type: "add", NewNum: 11, Content: "yes"}}},
			}},
			{Path: "private.txt", Ignored: true, Hunks: []session.StoryScopeHunk{{OldStart: 1}}},
		}}
	_, ids, _ := story.FromScope(scope)
	req := team.GuideRequest{Base: scope.BaseSHA, Head: scope.HeadSHA, ScopeFingerprint: story.Fingerprint(ids), Title: "Opening time"}
	for _, id := range ids {
		req.Hunks = append(req.Hunks, team.GuideHunk{Path: id.FilePath, OldStart: id.OldStart})
	}
	return scope, req
}

func TestGuideFollowUpEvidence(t *testing.T) {
	scope, req := guideFixture()
	threads := []team.GuideThread{{ID: "first", Path: "hours.py", Start: 1, End: 1}, {ID: "second", Path: "hours.py", Start: 1, End: 1},
		{ID: "third", Path: "hours.py", Start: 10, End: 10}, {ID: "missing"}, {ID: "resolved", Resolved: true}}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("Python not installed")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg := Config{root: dir}
	g, err := cfg.BuildGuide(t.Context(), "", scope, req, Snapshot{Previous: scope.BaseSHA}, threads)
	if err != nil || len(g.Chapters) != 4 || !g.Coverage.OK || !strings.Contains(g.Prologue.Overview, "4 open, 1 resolved") {
		t.Fatalf("incomplete guide: %+v %+v %v", g, g.Prologue, err)
	}
	for i, id := range []string{"first", "second", "third", "missing"} {
		ch := g.Chapters[i]
		if ch.ThreadID != id || (i == 0 || i == 2) != (len(ch.HunkRefs) == 1) || (i == 0) != (ch.Comparison != nil) {
			t.Fatalf("wrong chapter %d: %+v", i, ch)
		}
	}
	replayed, err := cfg.BuildGuide(t.Context(), "", scope, req, Snapshot{Previous: strings.Repeat("c", 40)}, threads)
	if err != nil || len(replayed.Chapters) != 5 || len(replayed.Chapters[0].HunkRefs) != 0 || !strings.Contains(replayed.Prologue.Overview, "replayed") {
		t.Fatalf("guessed anchor after replay: %+v %v", replayed, err)
	}
	noReceipt, err := cfg.BuildGuide(t.Context(), "", scope, req, Snapshot{Previous: scope.BaseSHA}, nil)
	if err != nil || !strings.Contains(noReceipt.Prologue.Overview, "No saved review") {
		t.Fatalf("guessed receipt: %+v %v", noReceipt, err)
	}
}

func TestGuideRejectsInvalidTransforms(t *testing.T) {
	scope, req := guideFixture()
	_, ids, _ := story.FromScope(scope)
	cfg := Config{Minimal: true}
	for name, edit := range map[string]func(g *session.Story){
		"unknown": func(g *session.Story) {
			g.Chapters[0].HunkRefs = append(g.Chapters[0].HunkRefs, session.StoryHunkRef{FilePath: "private.txt", OldStart: 1})
		},
		"missing": func(g *session.Story) { g.Chapters[0].HunkRefs = g.Chapters[0].HunkRefs[:1] },
		"duplicate": func(g *session.Story) {
			g.Chapters[0].HunkRefs = append(g.Chapters[0].HunkRefs, g.Chapters[0].HunkRefs[0])
		},
		"thread": func(g *session.Story) { g.Chapters[0].ThreadID = "other" },
		"draft": func(g *session.Story) {
			g.Prologue.ReviewDrafts = []session.StoryAgentDraft{{Path: "hours.py", Side: "new", Line: 999, Body: "Check."}}
		},
		"revision": func(g *session.Story) { g.HeadSHA = "stale" },
	} {
		g, err := cfg.BuildGuide(t.Context(), "", scope, req, Snapshot{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		edit(&g)
		if checkGuide(&g, scope, ids, req, nil) == nil {
			t.Errorf("accepted %s transform", name)
		}
	}
}

func guideImage(t *testing.T) string {
	t.Helper()
	var pngBytes bytes.Buffer
	pic := image.NewRGBA(image.Rect(0, 0, 1, 1))
	pic.Set(0, 0, color.White)
	if err := png.Encode(&pngBytes, pic); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes.Bytes())
}

func TestGuideScreenshots(t *testing.T) {
	uri := guideImage(t)
	if !validScreenshots(&session.StoryScreenshots{Before: uri, After: uri, Focus: []float64{25, 25, 75, 75}}) {
		t.Fatal("valid image rejected")
	}
	for _, bad := range []string{"", "https://example.invalid/a.png", strings.Replace(uri, "png", "jpeg", 1), uri[:len(uri)-4], "data:image/png;base64,QQ=="} {
		if validScreenshots(&session.StoryScreenshots{Before: uri, After: bad}) {
			t.Errorf("invalid image accepted: %s", bad)
		}
	}
	if validScreenshots(&session.StoryScreenshots{Before: uri, After: uri, Focus: []float64{80, 10, 50, 5}}) {
		t.Fatal("invalid focus accepted")
	}
}

func TestGuideInstalledProviders(t *testing.T) {
	requireRepositoryIdentity(t)
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	provider := filepath.Join(home, "trusted provider")
	source := `#!/usr/bin/env python3
import json,sys
from pathlib import Path
req=json.load(sys.stdin)
with (Path.home()/"calls").open("a") as log:
    print(req["operation"],file=log)
data=req["data"]
assert "private.txt" not in str(data)
if req["operation"]=="review.suggest":
    assert "+16" in data["diff"]
    out={"review_drafts":[{"path":"hours.py","side":"new","line":1,"body":"Confirm the closing time."}]}
else:
    assert "diff" not in data and "review_drafts" not in str(data)
    image="` + guideImage(t) + `"
    out={"chapters":[{"id":data["chapters"][0]["id"],"comparison":{"before":"Closes at two","after":"Closes at four"},"screenshots":{"before":image,"after":image}}]}
print(json.dumps({"version":1,"id":req["id"],"data":out}))
`
	if err = os.WriteFile(provider, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"guided-review", "incremental-review", "review-history", "ai-review", "visual-diff"} {
		args := []string{"-I", "-B", "../../../plugins/manage.py", "enable", name}
		if name == "ai-review" || name == "visual-diff" {
			args = append(args, provider)
		}
		if out, err := exec.Command(python, args...).CombinedOutput(); err != nil {
			t.Fatalf("install %s: %v %s", name, err, out)
		}
	}
	// Ordinary Go tests use the upstream namespace. The installed Team
	// binary selects crit-team at link time.
	if !userdirs.IsTeam() {
		if err := os.Symlink(filepath.Join(home, "crit-team"), userdirs.ConfigDir(home)); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	scope, req := guideFixture()
	g, err := cfg.BuildGuide(t.Context(), home, scope, req, Snapshot{}, nil)
	if err != nil || len(g.Prologue.ReviewDrafts) != 0 {
		t.Fatal("unapproved repository sent to AI")
	}
	if err = os.Remove(filepath.Join(home, "calls")); err != nil {
		t.Fatal(err)
	}
	key := grantFixture(t, cfg, home, true)
	g, err = cfg.BuildGuide(t.Context(), home, scope, req, Snapshot{}, nil)
	if err != nil || len(g.Prologue.ReviewDrafts) != 1 || len(g.Chapters) != 1 || g.Chapters[0].Screenshots == nil {
		t.Fatalf("installed providers: %+v %v", g, err)
	}
	// Only AI and chapter generation run during preload. Opening must
	// reuse the draft and still call the visual provider.
	cfg.Extensions["review-preloader"] = true
	meta := Snapshot{RepositoryID: key, Plugin: "sample", SourceID: "one", Title: req.Title, SourceBase: req.Base, Head: req.Head, Track: "project"}

	// A user can open the same review while its assignment is warming.
	warm := make(chan error, 1)
	go func() { warm <- cfg.PrepareGuide(t.Context(), home, scope, meta) }()
	g, err = cfg.BuildGuide(t.Context(), home, scope, req, meta, nil)
	if warmErr := <-warm; warmErr != nil {
		t.Fatal(warmErr)
	}
	if err != nil || len(g.Prologue.ReviewDrafts) != 1 || g.Chapters[0].Screenshots == nil {
		t.Fatalf("invalid prepared story: %+v %v", g, err)
	}
	calls, err := os.ReadFile(filepath.Join(home, "calls"))
	if err != nil || string(calls) != "review.suggest\nvisual.compare\nreview.suggest\nvisual.compare\n" {
		t.Fatalf("unexpected provider calls %q %v", calls, err)
	}
	meta.Discussions = []team.Discussion{{Messages: []team.Message{{Body: "Check holiday hours."}}}}
	_, err = cfg.BuildGuide(t.Context(), home, scope, req, meta, nil)
	if err != nil {
		t.Fatal(err)
	}
	// A preloader arriving just after an interactive open must reuse it.
	if err = cfg.PrepareGuide(t.Context(), home, scope, meta); err != nil {
		t.Fatal(err)
	}
	calls, err = os.ReadFile(filepath.Join(home, "calls"))
	if err != nil || strings.Count(string(calls), "review.suggest") != 3 {
		t.Fatalf("used stale discussion cache %q %v", calls, err)
	}
	threads := []team.GuideThread{{ID: "hours", Path: "hours.py", Start: 1, End: 1}}
	g, err = cfg.BuildGuide(t.Context(), "", scope, req, Snapshot{Previous: req.Base}, threads)
	if err != nil || len(g.Chapters) == 0 || g.Chapters[0].ThreadID != "hours" || g.Chapters[0].Screenshots == nil || threads[0].Anchor != nil {
		t.Fatalf("lost follow-up comparison or changed caller threads: %+v %v", g.Chapters, err)
	}
	meta.Discussions = nil
	if err = os.WriteFile(provider, []byte(strings.Replace(source, `"line":1`, `"line":99`, 1)), 0700); err != nil {
		t.Fatal(err)
	}
	g, err = cfg.BuildGuide(t.Context(), home, scope, req, meta, nil)
	if err != nil || len(g.Prologue.ReviewDrafts) != 0 || g.Chapters[0].Screenshots == nil {
		t.Fatalf("failure was not isolated: %+v %v", g, err)
	}
}

func TestGuideCacheIdentity(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("Python not installed")
	}
	dir := t.TempDir()
	cfg := Config{root: dir, Extensions: map[string]bool{"review-preloader": true}}
	scope, req := guideFixture()
	input, _, _ := story.FromScope(scope)
	meta := Snapshot{Track: "one", Plugin: "sample", SourceID: "one", Head: req.Head, SourceBase: req.Base}
	key := cfg.preparedGuideKey(dir, meta, input, req)
	if key == "" {
		t.Fatal("valid pinned scope was not cacheable")
	}
	for name, change := range map[string]func(*Snapshot){
		"source":     func(m *Snapshot) { m.SourceID = "another" },
		"repository": func(m *Snapshot) { m.Track = "another" },
		"head":       func(m *Snapshot) { m.Head = strings.Repeat("c", 40) },
		"base":       func(m *Snapshot) { m.SourceBase = strings.Repeat("d", 40) },
		"stack":      func(m *Snapshot) { m.Stack = true },
		"delta":      func(m *Snapshot) { m.Previous = req.Base },
		"agent":      func(m *Snapshot) { m.AgentGuide = true },
	} {
		other := meta
		change(&other)
		if cfg.preparedGuideKey(dir, other, input, req) == key {
			t.Errorf("reused cache for %s", name)
		}
	}
	input.Files[0].Hunks[0].Body = "replacement at the same line"
	if cfg.preparedGuideKey(dir, meta, input, req) == key {
		t.Fatal("ignored changed lines")
	}
	input, _, _ = story.FromScope(scope)
	cfg.Extensions["review-history"] = false
	if cfg.preparedGuideKey(dir, meta, input, req) == key {
		t.Fatal("ignored plugin settings")
	}
}
