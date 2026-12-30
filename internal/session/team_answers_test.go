package session

import (
	"os"
	"strings"
	"testing"
)

func TestTeamQuestionRejectsLateOrDuplicateAnswers(t *testing.T) {
	s := newTestSession(t)
	s.OutputDir = s.RepoRoot
	c := s.AddReviewCommentForAudience("Why this change?", "Reviewer", "", "overview", false)
	ask := func() Comment {
		t.Helper()
		before, ok := s.TeamQuestion("", c.ID)
		if !ok {
			t.Fatal("missing saved question")
		}
		return before
	}
	save := func(before Comment, round int) bool {
		t.Helper()
		ok, err := s.SaveTeamAnswers("", round, []Comment{before}, []Reply{{Body: "Original answer."}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	initial := ask()
	s.UpdateReviewComment(c.ID, "Clarify this change.")
	if save(initial, 1) {
		t.Fatal("accepted answer to an edited question")
	}
	updated := ask()
	s.ResolveReviewComment(c.ID, true)
	if save(updated, 1) {
		t.Fatal("late answer reopened discussion")
	}
	s.ResolveReviewComment(c.ID, false)
	reopened := ask()
	if save(reopened, 2) || !save(reopened, 1) || save(reopened, 1) {
		t.Fatal("answer was not bound to one question in one round")
	}
	if _, ok := s.TeamQuestion("", c.ID); ok {
		t.Fatal("already answered")
	}
	locked, _ := s.ResolveReviewComment(c.ID, true)
	r := locked.Replies[0]
	if _, ok := s.UpdateReviewCommentReply(c.ID, r.ID, "Reworded"); ok {
		t.Fatal("accepted answer edited")
	}
	if _, ok := s.AddReviewCommentReply(c.ID, "Late", "Agent", ""); ok {
		t.Fatal("accepted answer reopened")
	}
	if s.DeleteReviewCommentReply(c.ID, r.ID) || s.DeleteReviewComment(c.ID) {
		t.Fatal("accepted answer deleted")
	}
	s.ResolveReviewComment(c.ID, false)
	s.AddReviewCommentReply(c.ID, "One more question", "Reviewer", "")
	if len(ask().Replies) != 2 || s.AgentTurns != 1 || r.AgentTurns != 1 {
		t.Fatal("follow-up lost the original answer")
	}
}

func TestTeamFailedQuestionDoesNotAdvanceRound(t *testing.T) {
	s := newTestSession(t)
	s.OutputDir = s.RepoRoot
	// Acquire the file lock normally, then fail the atomic replacement.
	if err := os.MkdirAll(ReviewPathsFor(s.critJSONPath()).Review, 0700); err != nil {
		t.Fatal(err)
	}
	c := s.AddReviewCommentForAudience("Why?", "Reviewer", "", "overview", false)
	matched, err := s.SaveTeamAnswers("", 1, []Comment{c}, []Reply{{Body: "Answer"}}, nil)
	saved, pending := s.TeamQuestion("", c.ID)
	if !matched || err == nil || !strings.Contains(err.Error(), "writing review file") || !pending || len(saved.Replies) != 0 || s.AgentTurns != 0 {
		t.Fatalf("unexpected rollback: matched=%v, err=%v, saved=%+v", matched, err, saved)
	}
}

func TestTeamFailedWriteRestoresAcceptedAnswerAndGuide(t *testing.T) {
	s := newTestSession(t)
	s.OutputDir = s.RepoRoot
	// Acquire the file lock normally, then fail the atomic replacement.
	if err := os.MkdirAll(ReviewPathsFor(s.critJSONPath()).Review, 0700); err != nil {
		t.Fatal(err)
	}
	original := &Story{HeadSHA: "before"}
	s.SetStory(original)
	s.CarryTeamThreads([]Comment{{ID: "old", Resolved: true, Replies: []Reply{{ID: "accepted", Body: "Original", AgentAnswer: true}}}})
	_, snapshot := s.TeamFinishSnapshot()
	_, err := s.SaveTeamAnswers("", 1, snapshot.ReviewComments, []Reply{{Body: "Correction"}}, &Story{HeadSHA: "after"})
	if err == nil || !strings.Contains(err.Error(), "writing review file") {
		t.Fatalf("expected write error, got %v", err)
	}
	c, _ := s.FindReviewCommentByID("old")
	if !c.Resolved || len(c.Replies) != 1 || c.Replies[0].Body != "Original" || s.GetStory().HeadSHA != "before" {
		t.Fatal("failed write changed the answer or guide")
	}
}

func TestTeamQuestionFilters(t *testing.T) {
	for name, c := range map[string]Comment{
		"remote": {GitLabNoteID: 2}, "published": {GitHubID: 2}, "live": {Live: true}, "drifted": {Drifted: true},
		"resolved": {Resolved: true}, "carried": {CarriedForward: true}, "answered": {Replies: []Reply{{AgentAnswer: true}}},
	} {
		c.ID, c.StoryRef = "note", "chapter"
		s := &Session{reviewComments: []Comment{c}}
		if _, ok := s.TeamQuestion("", c.ID); ok {
			t.Errorf("%s unexpectedly eligible", name)
		}
	}
}

func TestTeamCLIResolutionWinsBeforeWatcherRuns(t *testing.T) {
	s := newTestSession(t)
	s.OutputDir = s.RepoRoot
	c := s.AddReviewCommentForAudience("Why?", "Reviewer", "", "overview", false)
	before, ok, err := s.ReserveTeamQuestion("", c)
	if err != nil || !ok || !before.AgentOnly {
		t.Fatalf("reserve: %v %v", ok, err)
	}
	path := s.critJSONPath()
	disk, err := readCritJSONFromDisk(path)
	if err != nil || !disk.ReviewComments[0].AgentOnly {
		t.Fatal("private flag not persisted", err)
	}
	thread := &disk.ReviewComments[0]
	thread.Replies = []Reply{{ID: "cli", Body: "Understood."}}
	thread.Resolved = true
	thread.ResolvedRound = 1
	if err := SaveCritJSON(path, disk); err != nil {
		t.Fatal(err)
	}
	// Simulate a filesystem where the CLI write and our write share a timestamp.
	info, err := os.Stat(ReviewPathsFor(path).Review)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.lastCritJSONMtime = info.ModTime()
	s.mu.Unlock()
	matched, err := s.SaveTeamAnswers("", 1, []Comment{before}, []Reply{{Body: "Late answer."}}, nil)
	if err != nil || matched || s.AgentTurns != 0 {
		t.Fatalf("stale answer: %v %v", matched, err)
	}
	current, _ := s.FindReviewCommentByID(c.ID)
	disk, err = readCritJSONFromDisk(path)
	if err != nil || disk.AgentTurns != 0 {
		t.Fatal("unexpected saved round", err)
	}
	for _, note := range []Comment{current, disk.ReviewComments[0]} {
		if !note.Resolved || len(note.Replies) != 1 || note.Replies[0].ID != "cli" {
			t.Fatalf("lost CLI resolution: %+v", note)
		}
	}
}
