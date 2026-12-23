package session

import (
	"errors"
	"slices"
)

// WriteTeamFinishGeneration preserves the reconnect metadata even for a
// comment-free review. A generation only counts as finished when its receipt exists.
func (s *Session) WriteTeamFinishGeneration(generation string, round int) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	identity := s.critJSONPath()
	if identity == "" {
		return errors.New("review has no reconnect path")
	}
	return WithReviewWriteLock(identity, func() error {
		written := false
		err := s.writeReviewFile(identity, func(review *CritJSON) {
			if review.ReviewRound == round {
				review.TeamFinishGeneration = generation
				review.TeamManifest = true
				written = true
			}
		})
		if err == nil && !written {
			return errors.New("review changed while saving reconnect state")
		}
		return err
	})
}

// TeamFinishSnapshot captures the selected range and its discussion state
// together. Receipts omit credentials, launch commands, and share metadata.
func (s *Session) TeamFinishSnapshot() (SessionInfo, CritJSON) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	info := s.sessionInfoLocked()
	review := CritJSON{
		ReviewRound:    s.ReviewRound,
		ReviewComments: copyTeamComments(s.reviewComments),
		Files:          make(map[string]CritJSONFile),
	}
	for _, file := range s.Files {
		if len(file.Comments) != 0 {
			review.Files[file.Path] = CritJSONFile{Status: file.Status, Comments: copyTeamComments(file.Comments)}
		}
	}
	return info, review
}

func copyTeamComments(source []Comment) []Comment {
	result := slices.Clone(source)
	for i := range result {
		result[i].Replies = slices.Clone(result[i].Replies)
	}
	return result
}
