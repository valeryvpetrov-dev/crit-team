package server

import (
	"testing"

	"github.com/tomasz-tomczyk/crit/internal/session"
)

func TestTeamDraftAnchors(t *testing.T) {
	h := []session.StoryScopeHunk{{RawLines: []session.StoryScopeLine{
		{Type: "del", OldNum: 8}, {Type: "add", NewNum: 5}, {Type: "context", OldNum: 9, NewNum: 6},
	}}}
	scope := session.StoryScope{Files: []session.StoryScopeFile{
		{Path: "hours.go", Hunks: h}, {Path: "local.log", Ignored: true, Hunks: h},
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
	d.Path = "local.log"
	check(false, d)
	d.Path = "hours.go"
	d.Body = " "
	check(false, d)
}
