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
	type anchor struct {
		path, side string
		line       int
	}
	available := map[anchor]bool{}
	hashes := make(map[string]string)
	for _, f := range scope.Files {
		if !f.Ignored {
			hashes[f.Path] = f.FileHash
		}
	}
	seen := map[session.StoryAgentDraft]bool{}
	for i, d := range prologue.ReviewDrafts {
		// Old lines and range heads are pinned by commit. For local edits,
		// an identical path and line can refer to new content next round.
		if scope.HeadSHA == "" && d.Side == "new" {
			hash := hashes[d.Path]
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
		available[anchor{d.Path, d.Side, d.Line}] = false
		prologue.ReviewDrafts[i] = d
	}
	mark := func(key anchor) {
		if _, needed := available[key]; needed && key.line > 0 {
			available[key] = true
		}
	}
	for _, file := range scope.Files {
		if file.Ignored {
			continue
		}
		for _, hunk := range file.Hunks {
			for _, line := range hunk.RawLines {
				if line.Type != "del" {
					mark(anchor{file.Path, "new", line.NewNum})
				}
				if line.Type != "add" {
					mark(anchor{file.Path, "old", line.OldNum})
				}
			}
		}
	}
	for i, d := range prologue.ReviewDrafts {
		if !available[anchor{d.Path, d.Side, d.Line}] {
			return fmt.Errorf("review_drafts[%d] must reference an old or new line in the visible diff", i)
		}
	}
	return nil
}
