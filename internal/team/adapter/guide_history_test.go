package adapter

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/tomasz-tomczyk/crit/internal/session"
)

func TestGuideHistoryAcrossRounds(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("Python not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	cfg := Config{root: home}
	original := json.RawMessage(`{
 "review_comments":[{"id":"overall","body":"Keep the dates clear."}],
 "files":{
    "old.md":{"comments":[{"id":"missing","body":"Sunday?","side":"new","start_line":3,"reaction":"👍","replies":[{"id":"reply","body":"Updated."}]}]},
    "hours.py":{"comments":[{"id":"closed","resolved":true},{"id":"inline","body":"Confirm hours.","side":"new","start_line":1}]}
 }
 }`)
	prior, links, err := cfg.GuideHistory(t.Context(), original)
	if err != nil || len(prior) != 4 || len(links) != 4 || links[2].Path != "hours.py" || links[3].Path != "old.md" {
		t.Fatalf("history: %v %+v", err, links)
	}
	scope, req := guideFixture()
	guide, err := cfg.BuildGuide(t.Context(), "", scope, req, Snapshot{Previous: scope.BaseSHA}, links)
	if err != nil || len(guide.Chapters) != 4 || guide.Chapters[2].ThreadID != "missing" || len(guide.Chapters[2].HunkRefs) != 0 {
		t.Fatalf("missing file: %+v %v", guide, err)
	}
	second := &session.Session{Mode: "git", Ephemeral: true, ReviewRound: 2}
	second.CarryTeamThreads(prior)
	second.CarryTeamThreads(prior)
	review, err := json.Marshal(map[string]any{"review_comments": second.GetReviewComments()})
	if err != nil {
		t.Fatal(err)
	}
	carried, links, err := cfg.GuideHistory(t.Context(), review)
	if err != nil || len(carried) != 4 || len(links) != 4 || links[3].Path != "" {
		t.Fatalf("carried: %v %+v", err, links)
	}
	third := &session.Session{Mode: "git", Ephemeral: true, ReviewRound: 3}
	third.CarryTeamThreads(carried)
	comments := third.GetReviewComments()
	if len(comments) != 4 {
		t.Fatalf("third round: %+v", comments)
	}
	last := comments[3]
	if last.ID != "missing" || last.Reaction != "👍" || len(last.Replies) != 1 || last.Replies[0].Body != "Updated." ||
		last.ReviewRound != 3 || last.Replies[0].ReviewRound != 3 || strings.Count(last.Body, "Previous review · old.md") != 1 {
		t.Fatalf("lost original discussion: %+v", last)
	}
	cfg.Extensions = map[string]bool{"review-history": false}
	off, links, err := cfg.GuideHistory(t.Context(), original)
	if err != nil || off != nil || links != nil {
		t.Fatal("disabled history imported a thread")
	}
	guide, err = cfg.BuildGuide(t.Context(), "", scope, req, Snapshot{Previous: scope.BaseSHA}, links)
	if err != nil || len(guide.Chapters) != 1 || guide.Chapters[0].ThreadID != "" || strings.Contains(guide.Prologue.Overview, "Previous") {
		t.Fatal("disabled history influenced guide")
	}
}
