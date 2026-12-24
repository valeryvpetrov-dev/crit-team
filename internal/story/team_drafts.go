package story

import (
	"errors"
	"fmt"
	"strings"

	"github.com/tomasz-tomczyk/crit/internal/session"
)

// Check proposals against the actual lines in the current diff, including the
// side. An ignored file or a line outside a displayed hunk is not an anchor.
func validateReviewDrafts(prologue *session.StoryPrologue, scope session.StoryScope) error {
	if prologue == nil || len(prologue.ReviewDrafts) == 0 {
		return nil
	}
	if len(prologue.ReviewDrafts) > 200 {
		return errors.New("review_drafts accepts at most 200 suggestions")
	}
	available := draftAnchors(prologue.ReviewDrafts, scope)
	seen := map[session.StoryAgentDraft]bool{}
	for i, d := range prologue.ReviewDrafts {
		// Old lines and range heads are pinned by commit. For local edits,
		// an identical path and line can refer to new content next round.
		if scope.HeadSHA == "" && d.Side == "new" {
			hash := available[anchorOf(d)]
			if hash == "" || (d.FileHash != "" && d.FileHash != hash) {
				return fmt.Errorf("review_drafts[%d] needs a fresh file snapshot", i)
			}
			d.FileHash = hash
		} else {
			d.FileHash = ""
		}
		d.Body = strings.TrimSpace(d.Body)
		if d.Body == "" || len(d.Body) > 16384 || seen[d] {
			return fmt.Errorf("review_drafts[%d] needs distinct, nonempty text up to 16 KiB", i)
		}
		seen[d] = true
		if _, ok := available[anchorOf(d)]; !ok {
			return fmt.Errorf("review_drafts[%d] must reference an old or new line in the visible diff", i)
		}
		prologue.ReviewDrafts[i] = d
	}
	return nil
}

type draftAnchor struct {
	path, side string
	line       int
}

func anchorOf(d session.StoryAgentDraft) draftAnchor {
	return draftAnchor{d.Path, d.Side, d.Line}
}

// Only index requested anchors, even when the diff is very large.
func draftAnchors(drafts []session.StoryAgentDraft, scope session.StoryScope) map[draftAnchor]string {
	needed := make(map[draftAnchor]bool, len(drafts))
	for _, d := range drafts {
		needed[anchorOf(d)] = true
	}
	available := make(map[draftAnchor]string, len(drafts))
	mark := func(key draftAnchor, hash string) {
		if needed[key] && key.line > 0 {
			available[key] = hash
		}
	}
	for _, file := range scope.Files {
		if file.Ignored {
			continue
		}
		for _, hunk := range file.Hunks {
			for _, line := range hunk.RawLines {
				if line.Type != "del" {
					mark(draftAnchor{file.Path, "new", line.NewNum}, file.FileHash)
				}
				if line.Type != "add" {
					mark(draftAnchor{file.Path, "old", line.OldNum}, "")
				}
			}
		}
	}
	return available
}

// ForGuideExport omits stale proposals without mutating the saved Story or
// rebinding an old proposal to the contents of a newly edited file.
func ForGuideExport(previous *session.Story, scope session.StoryScope) *session.Story {
	if previous.Prologue == nil || len(previous.Prologue.ReviewDrafts) == 0 {
		return previous
	}
	copyStory, prologue := *previous, *previous.Prologue
	copyStory.Prologue = &prologue
	drafts := prologue.ReviewDrafts
	prologue.ReviewDrafts = nil
	available := draftAnchors(drafts, scope)
	for _, d := range drafts {
		hash, ok := available[anchorOf(d)]
		if !ok || (scope.HeadSHA == "" && d.Side == "new" && (hash == "" || d.FileHash != hash)) {
			continue
		}
		prologue.ReviewDrafts = append(prologue.ReviewDrafts, d)
	}
	return &copyStory
}
