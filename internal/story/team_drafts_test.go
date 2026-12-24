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
	d.Path = "local.log"
	check(false, d)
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
}
