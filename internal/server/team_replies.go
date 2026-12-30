package server

import (
	"io/fs"
	"strings"
	"unicode"

	"github.com/tomasz-tomczyk/crit/internal/session"
)

// The agent judges whether a claim is obsolete. The host checks both
// citations against the sealed review and the actual delta, not the Story.
type replyUpdate struct {
	ThreadID string `json:"thread_id"`
	ReplyID  string `json:"reply_id"`
	FromHead string `json:"from_head"`
	Claim    string `json:"claim"`
	Path     string `json:"path"`
	DiffLine string `json:"diff_line"`
	Reason   string `json:"reason"`
	Body     string `json:"body"`
}

func (u replyUpdate) citesChange(scope session.StoryScope) bool {
	if !fs.ValidPath(u.Path) || strings.ContainsAny(u.Path, "\r\n\x00") || len(u.DiffLine) < 2 ||
		strings.IndexFunc(u.DiffLine[1:], func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }) < 0 {
		return false
	}
	for _, file := range scope.Files {
		if file.Path != u.Path || file.Ignored {
			continue
		}
		for _, hunk := range file.Hunks {
			for _, line := range hunk.RawLines {
				if (line.Type == "add" && u.DiffLine[0] == '+' || line.Type == "del" && u.DiffLine[0] == '-') && line.Content == u.DiffLine[1:] {
					return true
				}
			}
		}
	}
	return false
}

func verifiedReplies(previous string, scope session.StoryScope, prior, current []session.Comment, updates []replyUpdate) ([]session.Comment, []session.Reply, bool) {
	if previous == "" || scope.HeadSHA == "" || previous == scope.HeadSHA || len(updates) > len(prior) {
		return nil, nil, false
	}
	accepted := map[string]session.Comment{}
	for _, c := range prior {
		if c.Resolved && len(c.Replies) > 0 && c.GitHubID == 0 && c.GitLabNoteID == 0 {
			accepted[c.ID] = c
		}
	}
	live := map[string]session.Comment{}
	for _, c := range current {
		live[c.ID] = c
	}
	var before []session.Comment
	var answers []session.Reply
	for _, u := range updates {
		old, ok := accepted[u.ThreadID]
		c := live[u.ThreadID]
		if !ok || !c.Resolved || !c.CarriedForward || c.Body != old.Body || len(c.Replies) != len(old.Replies) ||
			u.FromHead != previous || strings.TrimSpace(u.Claim) == "" || strings.TrimSpace(u.Reason) == "" ||
			strings.TrimSpace(u.Body) == "" || strings.Contains(u.Body, u.Claim) || !u.citesChange(scope) {
			return nil, nil, false
		}
		last := old.Replies[len(old.Replies)-1]
		now := c.Replies[len(c.Replies)-1]
		if u.ReplyID == "" || u.ReplyID != last.ID || now.ID != last.ID || now.Body != last.Body || now.Author != last.Author ||
			last.GitHubID != 0 || last.GitLabNoteID != 0 || !strings.Contains(last.Body, u.Claim) {
			return nil, nil, false
		}
		delete(accepted, u.ThreadID)
		before = append(before, c)
		answers = append(answers, session.Reply{Author: "Agent", Body: u.Body, ChangeReason: u.Path + " · " + u.DiffLine + " · " + u.Reason})
	}
	return before, answers, true
}
