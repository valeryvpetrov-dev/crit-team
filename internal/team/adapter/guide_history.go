package adapter

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/tomasz-tomczyk/crit/internal/session"
	"github.com/tomasz-tomczyk/crit/internal/team"
)

type historyCandidate struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Side     string `json:"side"`
	Start    int    `json:"start"`
	Drifted  bool   `json:"drifted"`
	Resolved bool   `json:"resolved"`
	Carried  bool   `json:"carried"`
}

type historySelection struct {
	Threads []struct {
		Index int    `json:"index"`
		ID    string `json:"id"`
		Link  bool   `json:"link"`
	} `json:"threads"`
}

// GuideHistory uses a pinned receipt selected by LocalStore.Previous. The
// extension chooses IDs and candidate line anchors, never supplies comment
// bodies, authors, replies or reactions.
func (c Config) GuideHistory(ctx context.Context, review json.RawMessage) ([]session.Comment, []team.GuideThread, error) {
	if !c.Enabled("review-history") {
		return nil, nil, nil
	}
	cmd, ok := c.Extension("review-history")
	if !ok {
		return nil, nil, errGuide
	}
	var saved struct {
		Comments []session.Comment               `json:"review_comments"`
		Files    map[string]session.CritJSONFile `json:"files"`
	}
	if json.Unmarshal(review, &saved) != nil {
		return nil, nil, errGuide
	}
	var originals []session.Comment
	candidates := []historyCandidate{}
	add := func(path string, thread session.Comment) {
		originals = append(originals, thread)
		// Crit omits the canonical right side in saved comments.
		side := thread.Side
		if side == "" && path != "" && thread.StartLine > 0 {
			side = "new"
		}
		candidates = append(candidates, historyCandidate{ID: thread.ID, Path: path, Side: side, Start: thread.StartLine,
			Drifted: thread.Drifted, Resolved: thread.Resolved, Carried: thread.CarriedForward})
	}
	for _, thread := range saved.Comments {
		add("", thread)
	}
	for path, file := range saved.Files {
		for _, thread := range file.Comments {
			add(path, thread)
		}
	}
	var selected historySelection
	if err := cmd.Call(ctx, "history.load", map[string]any{"candidates": candidates}, &selected); err != nil {
		return nil, nil, err
	}
	return selected.restore(originals, candidates)
}

func (selection historySelection) restore(originals []session.Comment, candidates []historyCandidate) ([]session.Comment, []team.GuideThread, error) {
	if selection.Threads == nil {
		return nil, nil, errGuide
	}
	threads := make([]team.GuideThread, 0, len(selection.Threads))
	restored := make([]session.Comment, 0, len(selection.Threads))
	seen := map[string]bool{}
	for _, pick := range selection.Threads {
		if pick.Index < 0 || pick.Index >= len(originals) || pick.ID == "" || seen[pick.ID] || originals[pick.Index].ID != pick.ID {
			return nil, nil, errGuide
		}
		seen[pick.ID] = true
		item := candidates[pick.Index]
		thread := originals[pick.Index]
		link := team.GuideThread{ID: thread.ID, Resolved: thread.Resolved}
		if pick.Link {
			if !item.validAnchor() {
				return nil, nil, errGuide
			}
			link.Path, link.Start, link.End = item.Path, item.Start, max(item.Start, thread.EndLine)
		}
		if item.Path != "" && !item.Carried {
			thread.Body = fmt.Sprintf("Previous review · %s\n\n%s", item.Path, thread.Body)
		}
		restored = append(restored, thread)
		threads = append(threads, link)
	}
	return restored, threads, nil
}

func (c historyCandidate) validAnchor() bool {
	return c.Path != "" && c.Side == "new" && c.Start > 0 && !c.Drifted && !c.Carried && !c.Resolved
}
