package session

import (
	"reflect"
	"slices"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/userdirs"
)

// TeamAnswerLocked protects an accepted review answer through the web and CLI.
// Unresolve is the explicit escape hatch for the reviewer.
func (c Comment) TeamAnswerLocked() bool {
	return c.Resolved && len(c.Replies) > 0 && (c.Replies[len(c.Replies)-1].AgentAnswer || userdirs.IsTeam() && (c.Scope == "review" || c.AgentOnly))
}

func (s *Session) teamThreadsLocked(path string) []Comment {
	if path == "" {
		return s.reviewComments
	}
	if f := s.fileByPathLocked(path); f != nil {
		return f.Comments
	}
	return nil
}

// TeamQuestion snapshots one saved Story conversation or private code request, never a
// provider discussion or a comment carried from an earlier revision.
func (s *Session) TeamQuestion(path, id string) (Comment, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, c := range s.teamThreadsLocked(path) {
		if c.ID != id || (!c.AgentOnly && (path != "" || c.StoryRef == "")) || c.Resolved || c.Drifted || c.CarriedForward || c.Live ||
			c.GitHubID != 0 || c.GitLabNoteID != 0 || !visibleInFocusKey(c, focusKeyFor(s.Focus), s.Focus) {
			continue
		}
		if n := len(c.Replies); n > 0 && c.Replies[n-1].AgentAnswer {
			return Comment{}, false
		}
		c.Replies = slices.Clone(c.Replies)
		return c, true
	}
	return Comment{}, false
}

// ReserveTeamQuestion makes the whole thread private before the command can
// run. A failed or interrupted command must never make the question public.
func (s *Session) ReserveTeamQuestion(path string, question Comment) (Comment, bool, error) {
	s.mu.Lock()
	threads := s.teamThreadsLocked(path)
	index := slices.IndexFunc(threads, func(c Comment) bool { return c.ID == question.ID })
	if index < 0 || !reflect.DeepEqual(threads[index], question) {
		s.mu.Unlock()
		return Comment{}, false, nil
	}
	threads[index].AgentOnly = true
	question.AgentOnly = true
	s.mu.Unlock()
	if err := s.SyncWriteFiles(); err != nil {
		return Comment{}, false, err
	}
	current, ok := s.TeamQuestion(path, question.ID)
	return current, ok && reflect.DeepEqual(current, question), nil
}

// Only verified corrections to prior replies may reopen a resolved discussion.
// Validate the whole group under one lock before appending anything.
// A false result without an error means the snapshot changed.
func (s *Session) SaveTeamAnswers(path string, round int, before []Comment, answers []Reply, guide *Story) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	critPath := s.critJSONPath()
	if critPath == "" {
		return s.saveTeamAnswersLocked(critPath, path, round, before, answers, guide)
	}
	// A CLI reply can resolve a question before the watcher sees the edit.
	// Import it before comparing snapshots, under the same lock as the write.
	matched := true
	err := WithReviewWriteLock(critPath, func() error {
		if s.handleExternalDeletion(critPath) {
			matched = false
			return nil
		}
		s.mergeRepliesWrittenSinceLastWrite(critPath, true)
		var writeErr error
		matched, writeErr = s.saveTeamAnswersLocked(critPath, path, round, before, answers, guide)
		return writeErr
	})
	return matched, err
}

func (s *Session) saveTeamAnswersLocked(critPath, path string, round int, before []Comment, answers []Reply, guide *Story) (bool, error) {
	s.mu.Lock()
	previous := s.story
	previousTurns := s.AgentTurns
	if !s.applyTeamAnswersLocked(s.teamThreadsLocked(path), round, before, answers, guide != nil) {
		s.mu.Unlock()
		return false, nil
	}
	if guide != nil {
		s.story = guide
	}
	s.cancelPendingWriteLocked()
	s.mu.Unlock()
	if critPath == "" {
		return true, nil
	}
	err := s.writeReviewFile(critPath, nil)
	if err != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.AgentTurns = previousTurns
		if guide != nil && s.story == guide {
			s.story = previous
		}
		// Preserve any edits the reviewer made while the disk write was in flight.
		for i, old := range before {
			for j, c := range s.teamThreadsLocked(path) {
				if c.ID == old.ID && len(c.Replies) == len(old.Replies)+1 && c.Replies[len(old.Replies)].ID == answers[i].ID && c.UpdatedAt == answers[i].CreatedAt && !c.Resolved {
					s.teamThreadsLocked(path)[j] = old
				}
			}
		}
	}
	return true, err
}

func (s *Session) applyTeamAnswersLocked(threads []Comment, round int, before []Comment, answers []Reply, correction bool) bool {
	if s.ReviewRound != round || len(before) == 0 || len(before) != len(answers) {
		return false
	}
	targets := make([]int, len(before))
	seen := map[string]bool{}
	for i, old := range before {
		if old.Resolved != correction || (correction && !old.CarriedForward) || seen[old.ID] {
			return false
		}
		seen[old.ID] = true
		index := slices.IndexFunc(threads, func(c Comment) bool { return c.ID == old.ID })
		if index < 0 || !reflect.DeepEqual(old, threads[index]) {
			return false
		}
		targets[i] = index
	}
	// An explicit question starts a discussion round. Corrections supplied
	// with a guide already belong to a new code revision.
	if !correction {
		s.AgentTurns++
	}
	for i, index := range targets {
		c := &threads[index]
		reply := answers[i]
		reply.ID, reply.ReviewRound, reply.AgentAnswer = RandomReplyID(), round, true
		reply.AgentTurns = s.AgentTurns
		reply.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		answers[i] = reply
		c.Replies = append(slices.Clone(c.Replies), reply)
		c.UpdatedAt = reply.CreatedAt
		c.AgentOnly = true
		c.Resolved, c.ResolvedRound = false, 0
		s.markResolvedDirtyLocked(c.ID)
	}
	return true
}
