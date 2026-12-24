package story

import (
	"testing"

	"github.com/tomasz-tomczyk/crit/internal/session"
)

func TestTeamDraftAnchors(t *testing.T) {
	h := []session.StoryScopeHunk{{RawLines: []session.StoryScopeLine{
		{Type: "del", OldNum: 8}, {Type: "add", NewNum: 5}, {Type: "context", OldNum: 9, NewNum: 6},
	}}}
	scope := session.StoryScope{Files: []session.StoryScopeFile{
		{Path: "hours.go", Hunks: h, FileHash: "first"}, {Path: "local.log", Ignored: true, Hunks: h},
	}}
	d := session.StoryAgentDraft{Path: "hours.go", Side: "old", Line: 8, Body: "Check holidays"}
	check := func(want bool, ds ...session.StoryAgentDraft) {
		t.Helper()
		err := validateReviewDrafts(&session.StoryPrologue{ReviewDrafts: ds}, scope)
		if (err == nil) != want {
			t.Errorf("valid=%t for %+v, error %v", want, ds, err)
		}
	}
	check(true, d)
	check(false, d, d)
	d.Side = "new"
	check(false, d)
	d.Line = 5
	check(true, d)
	p := &session.StoryPrologue{ReviewDrafts: []session.StoryAgentDraft{d}}
	if err := validateReviewDrafts(p, scope); err != nil || p.ReviewDrafts[0].FileHash != "first" {
		t.Fatalf("working copy not pinned: %+v, %v", p, err)
	}
	scope.Files[0].FileHash = "second"
	if err := validateReviewDrafts(p, scope); err == nil {
		t.Fatal("stale proposal accepted after replacing the same line")
	}
	d.Path, d.Side, d.Line = "local.log", "old", 8
	check(false, d)
	scope.Files[1].Ignored = false
	check(true, d)
	d.Path = "hours.go"
	d.Body = " "
	check(false, d)
}

func TestRunValidatesProposalScope(t *testing.T) {
	st := &session.Story{Version: 1, Chapters: []session.StoryChapter{chapter("hours", "Hours", ref("hours.go", 3))}}
	in := baseScope(t, st, []HunkID{hunk("hours.go", 3)})
	st.Prologue.ReviewDrafts = []session.StoryAgentDraft{{Path: "hours.go", Side: "new", Line: 3, Body: "Check holidays"}}
	if _, err := Run(in); err == nil {
		t.Fatal("proposal accepted without line data")
	}
	in.Scope.Files = []session.StoryScopeFile{{Path: "hours.go", Hunks: []session.StoryScopeHunk{{OldStart: 3, RawLines: []session.StoryScopeLine{{Type: "add", NewNum: 3}}}}}}
	in.Scope.BaseSHA, in.Scope.HeadSHA = "original", "tip"
	if _, err := Run(in); err != nil {
		t.Fatal(err)
	}
	if st.BaseSHA != "original" || st.HeadSHA != "tip" {
		t.Fatal("proposal is missing revision information")
	}
	in.Scope.BaseSHA = "intermediate"
	if _, err := Run(in); err != ErrDrift {
		t.Fatalf("same hunk at a different base: %v", err)
	}
	in.Scope.BaseSHA, in.Scope.HeadSHA = "original", "new-tip"
	if _, err := Run(in); err != ErrDrift {
		t.Fatalf("same hunk at a different head: %v", err)
	}
}

func TestGuideExportDropsOnlyStaleDrafts(t *testing.T) {
	h := []session.StoryScopeHunk{{RawLines: []session.StoryScopeLine{{Type: "add", NewNum: 3}}}}
	scope := session.StoryScope{Files: []session.StoryScopeFile{
		{Path: "a.go", FileHash: "changed", Hunks: h},
		{Path: "b.go", FileHash: "same", Hunks: h},
	}}
	original := &session.Story{Prologue: &session.StoryPrologue{ReviewDrafts: []session.StoryAgentDraft{
		{Path: "a.go", Side: "new", Line: 3, Body: "Before", FileHash: "original"},
		{Path: "b.go", Side: "new", Line: 3, Body: "Keep", FileHash: "same"},
	}}}
	exported := ForGuideExport(original, scope)
	if got := exported.Prologue.ReviewDrafts; len(got) != 1 || got[0].Body != "Keep" {
		t.Fatalf("exported proposals: %+v", got)
	}
	if err := validateReviewDrafts(exported.Prologue, scope); err != nil {
		t.Fatal(err)
	}
	if got := original.Prologue.ReviewDrafts; len(got) != 2 || got[0].FileHash != "original" {
		t.Fatal("export modified the saved story")
	}
}
