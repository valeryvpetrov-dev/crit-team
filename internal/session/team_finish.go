package session

import "slices"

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
