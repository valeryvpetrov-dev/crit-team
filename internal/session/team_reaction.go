package session

// SetReaction records local feedback independently of replies, resolution and forge sync.
func (s *Session) SetReaction(path, id, replyID, value, label string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	var c *Comment
	if path == "" {
		for i := range s.reviewComments {
			if s.reviewComments[i].ID == id {
				c = &s.reviewComments[i]
				break
			}
		}
	} else if f, i := s.locateFileCommentLocked(path, id); f != nil {
		c = &f.Comments[i]
	}
	if c == nil {
		return false
	}
	if replyID == "" {
		c.Reaction, c.ReactionLabel = value, label
	} else {
		// Readers can still hold a shallow copy of the previous thread.
		for i, reply := range c.Replies {
			if reply.ID == replyID {
				c.Replies = append([]Reply(nil), c.Replies...)
				c.Replies[i].Reaction, c.Replies[i].ReactionLabel = value, label
				s.scheduleWrite()
				return true
			}
		}
		return false
	}
	s.scheduleWrite()
	return true
}

// CarryTeamThreads imports previously saved discussions as review-level
// threads. Old file anchors remain descriptive references; they never attach
// to an unverified line in a new diff.
func (s *Session) CarryTeamThreads(threads []Comment) {
	s.mu.Lock()
	defer s.mu.Unlock()
	known := make(map[string]bool, len(s.reviewComments))
	for _, existing := range s.reviewComments {
		known[existing.ID] = true
	}
	for _, thread := range threads {
		if thread.ID == "" || known[thread.ID] {
			continue
		}
		known[thread.ID] = true
		thread.Scope = "review"
		thread.CarriedForward = true
		thread.StartLine, thread.EndLine = 0, 0
		thread = StampWithFocus(thread, s.Focus)
		thread.ReviewRound = s.ReviewRound
		thread.AgentTurns = s.AgentTurns
		for i := range thread.Replies {
			thread.Replies[i].ReviewRound = s.ReviewRound
			thread.Replies[i].AgentTurns = s.AgentTurns
		}
		s.reviewComments = append(s.reviewComments, thread)
		s.scheduleWrite()
	}
}
