package adapter

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tomasz-tomczyk/crit/internal/daemon"
	"github.com/tomasz-tomczyk/crit/internal/session"
	"github.com/tomasz-tomczyk/crit/internal/story"
	"github.com/tomasz-tomczyk/crit/internal/team"
)

type guideInput struct {
	Context  team.GuideRequest  `json:"context"`
	Story    session.Story      `json:"story"`
	Details  []team.GuideDetail `json:"details,omitempty"`
	Threads  []team.GuideThread `json:"threads,omitempty"`
	Previous *previousRange     `json:"previous,omitempty"`
}

type previousRange struct {
	Head     string `json:"head"`
	Replayed bool   `json:"replayed"`
	Found    bool   `json:"found"`
}

// BuildGuide starts from a valid, editable Story even if Python is unavailable.
// Every extension gets a separate JSON copy. A provider failure never replaces
// a verified Story, publishes feedback, or changes the review range.
func (c Config) BuildGuide(ctx context.Context, dir string, scope session.StoryScope, request team.GuideRequest, meta Snapshot, threads []team.GuideThread) (session.Story, error) {
	return c.buildGuide(ctx, dir, scope, request, meta, threads, nil)
}

func (c Config) buildGuide(ctx context.Context, dir string, scope session.StoryScope, request team.GuideRequest, meta Snapshot, threads []team.GuideThread, preparing *guidePreparation) (session.Story, error) {
	ctx, cancel := context.WithTimeout(ctx, 115*time.Second)
	defer cancel()
	input, indexed, _ := story.FromScope(scope)
	if len(indexed) == 0 || story.Fingerprint(indexed) != request.ScopeFingerprint || request.Head != scope.HeadSHA || request.Base != scope.BaseSHA {
		return session.Story{}, story.ErrDrift
	}
	c = c.WithGuidePolicy(dir, meta, preparing != nil)
	run := guideRun{dir: dir, background: preparing != nil, scope: scope, indexed: indexed, input: input, request: request}
	// Chapter generation anchors comments on this private copy. Visual
	// comparisons must validate against exactly the same anchors.
	threads = slices.Clone(threads)
	result, err := run.chapters(ctx, c, dir, meta, threads, preparing)
	if err != nil || preparing != nil || run.auto {
		return result, err
	}
	// Without auto-review, screenshot providers only run on demand.
	return run.transform(ctx, c, result, []string{"visual-diff"}, meta, threads, false)
}

// AutoReviewFor keeps guide discovery and execution on the same verified range.
func (c Config) AutoReviewFor(meta Snapshot, req team.GuideRequest) bool {
	return c.Enabled("auto-review") && preparableRange(meta, req)
}

func (run *guideRun) chapters(ctx context.Context, c Config, dir string, meta Snapshot, threads []team.GuideThread, preparing *guidePreparation) (session.Story, error) {
	guide := basicGuide(run.request, run.indexed)
	// Only incoming full snapshots may go to this provider. Local work,
	// agent exports, stacks, and follow-ups keep their existing pipelines.
	run.auto = c.AutoReviewFor(meta, run.request)
	key := c.preparedGuideKey(dir, meta, run.input, run.request)
	if key != "" {
		lock, err := os.OpenFile(filepath.Join(dir, ".git", preparedFile+".lock"), os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return guide, err
		}
		defer lock.Close()
		// The preloader and the review daemon are separate processes. Check
		// the cache after acquiring the lock, whichever process got here first.
		if err = daemon.FlockExclusive(lock); err != nil {
			return guide, err
		}
		if ctx.Err() != nil {
			return guide, ctx.Err()
		}
		if cached, hit := readPreparedGuide(dir, key); hit && checkGuide(&cached, run.scope, run.indexed, run.request, nil) == nil {
			if key != c.preparedGuideKey(dir, meta, run.input, run.request) || ((run.auto || c.Enabled("ai-review")) && !c.AIAllowed(dir, meta, run.background)) {
				if preparing != nil {
					return guide, errGuide
				}
				return guide, nil
			}
			if preparing != nil {
				preparing.restored = true
			}
			return cached, nil
		}
	} else if preparing != nil {
		return guide, errGuide
	}
	steps := []string{"guided-review", "incremental-review", "review-history", "ai-review"}
	if run.auto {
		// A single provider supplies both the narrative and the drafts.
		steps = []string{"guided-review", "auto-review", "visual-diff"}
	}
	result, err := run.transform(ctx, c, guide, steps, meta, threads, preparing != nil)
	if err != nil || key == "" || run.failed {
		return result, err
	}
	if key != c.preparedGuideKey(dir, meta, run.input, run.request) {
		return session.Story{}, story.ErrDrift
	}
	if err = writePreparedGuide(dir, key, result); err != nil && preparing != nil {
		return result, err
	}
	return result, nil
}

func basicGuide(request team.GuideRequest, indexed []story.HunkID) session.Story {
	guide := session.Story{Version: 1, BaseSHA: request.Base, HeadSHA: request.Head, ScopeFingerprint: request.ScopeFingerprint,
		Prologue: &session.StoryPrologue{Title: "Review changes", Overview: "Review all visible changes together.",
			KeyChanges: []string{fmt.Sprintf("Changed blocks · %d", len(indexed))}, Risks: []string{"Check the changed behavior against its tests."}},
		Chapters: []session.StoryChapter{{ID: "changes", Title: "All changes"}}}
	for _, h := range indexed {
		guide.Chapters[0].HunkRefs = append(guide.Chapters[0].HunkRefs, session.StoryHunkRef{FilePath: h.FilePath, OldStart: h.OldStart})
	}
	return guide
}

type guideRun struct {
	dir        string
	background bool
	auto       bool
	failed     bool
	scope      session.StoryScope
	indexed    []story.HunkID
	input      story.PrepInput
	request    team.GuideRequest
}

func (run *guideRun) transform(ctx context.Context, c Config, guide session.Story, steps []string, meta Snapshot, threads []team.GuideThread, strict bool) (session.Story, error) {
	var previous *previousRange
	if team.ValidCommit(meta.Previous) {
		previous = &previousRange{Head: meta.Previous, Replayed: meta.Previous != run.request.Base, Found: threads != nil}
	}
	var details []team.GuideDetail
	if slices.Contains(steps, "guided-review") || slices.Contains(steps, "incremental-review") {
		details = guideDetails(run.scope, threads, previous != nil && !previous.Replayed)
	}
	for _, name := range steps {
		if !c.Enabled(name) {
			continue
		}
		data := guideInput{Story: guide, Context: run.request}
		switch name {
		case "guided-review":
			data.Details = details
		case "incremental-review":
			if previous == nil || len(threads) == 0 {
				continue
			}
			data.Details, data.Threads = details, threads
		case "review-history":
			if previous == nil {
				continue
			}
			data.Previous, data.Threads = previous, threads
		case "ai-review", "auto-review":
			if !c.WithGuidePolicy(run.dir, meta, run.background).Enabled(name) {
				return guide, errGuide
			}
			data.Context.Diff = story.BuildPrep(run.input).Text
		}
		candidate, err := run.transformStep(ctx, c, name, data, threads)
		if ctx.Err() != nil {
			return session.Story{}, ctx.Err()
		}
		if err != nil {
			run.failed = true
			if strict {
				return session.Story{}, errGuide
			}
			// Never log untrusted provider output or private paths.
			fmt.Fprintf(os.Stderr, "Crit Team guide: %s failed. Kept the last valid guide.\n", name)
			continue
		}
		if (name == "ai-review" || name == "auto-review") && !c.AIAllowed(run.dir, meta, run.background) {
			if strict {
				return session.Story{}, errGuide
			}
			return guide, nil
		}
		guide = candidate
	}
	return guide, nil
}

func (run guideRun) transformStep(ctx context.Context, c Config, name string, data guideInput, threads []team.GuideThread) (session.Story, error) {
	cmd, ok := c.Extension(name)
	if !ok {
		return session.Story{}, errGuide
	}
	// A stalled transform must leave time for the rest of the chain.
	budget := 3 * time.Second
	if name == "ai-review" || name == "auto-review" || name == "visual-diff" {
		budget = 52 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var candidate session.Story
	if err := cmd.Call(ctx, "guide.transform", data, &candidate); err != nil {
		return session.Story{}, err
	}
	err := checkGuide(&candidate, run.scope, run.indexed, run.request, threads)
	return candidate, err
}

func guideDetails(scope session.StoryScope, threads []team.GuideThread, direct bool) []team.GuideDetail {
	var details []team.GuideDetail
	byPath := map[string][]*team.GuideThread{}
	if direct {
		for i := range threads {
			t := &threads[i]
			if !t.Resolved && t.Path != "" && t.Start > 0 {
				byPath[t.Path] = append(byPath[t.Path], t)
			}
		}
	}
	for _, file := range scope.Files {
		if file.Ignored {
			continue
		}
		for _, h := range file.Hunks {
			d := hunkDetail(file.Path, h, byPath[file.Path])
			details = append(details, d)
		}
	}
	return details
}

func hunkDetail(path string, h session.StoryScopeHunk, threads []*team.GuideThread) team.GuideDetail {
	d := team.GuideDetail{Ref: team.GuideHunk{Path: path, OldStart: h.OldStart}}
	var del, add int
	for i, line := range h.RawLines {
		switch line.Type {
		case "del":
			del = i
			d.Removed++
			for _, t := range threads {
				if t.Anchor == nil && line.OldNum >= t.Start && line.OldNum <= t.End {
					ref := d.Ref
					t.Anchor = &ref
				}
			}
		case "add":
			add = i
			d.Added++
		}
	}
	// Never pair an insertion and deletion separated by unchanged context.
	if d.Added == 1 && d.Removed == 1 && del+1 == add {
		d.Comparison = shortComparison(h.RawLines[del].Content, h.RawLines[add].Content)
	}
	return d
}

func shortComparison(before, after string) *team.Comparison {
	before, after = strings.TrimSpace(before), strings.TrimSpace(after)
	if before == "" || after == "" || before == after || utf8.RuneCountInString(before) > 150 || utf8.RuneCountInString(after) > 150 {
		return nil
	}
	return &team.Comparison{Before: before, After: after}
}

var errGuide = errors.New("invalid guide extension response")

func checkGuide(g *session.Story, scope session.StoryScope, indexed []story.HunkID, req team.GuideRequest, threads []team.GuideThread) error {
	if g.Version != 1 || g.BaseSHA != req.Base || g.HeadSHA != req.Head || g.ScopeFingerprint != req.ScopeFingerprint || len(g.Support) != 0 || len(g.Chapters) == 0 {
		return errGuide
	}
	allowed := map[string]*team.GuideHunk{}
	for _, t := range threads {
		if !t.Resolved && t.ID != "" {
			allowed[t.ID] = t.Anchor
		}
	}
	known := map[story.HunkID]bool{}
	for _, id := range indexed {
		known[id] = true
	}
	for _, ch := range g.Chapters {
		if !validGuideChapter(ch, allowed, known) {
			return errGuide
		}
	}
	result, err := story.Run(story.Ingest{Story: g, Scope: scope, Indexed: indexed, LiveFingerprint: req.ScopeFingerprint})
	if err != nil || !result.Saved || !result.Coverage.OK {
		return errGuide
	}
	return nil
}

func validGuideChapter(ch session.StoryChapter, allowed map[string]*team.GuideHunk, known map[story.HunkID]bool) bool {
	if strings.TrimSpace(ch.Title) == "" {
		return false
	}
	for _, ref := range ch.HunkRefs {
		if !known[story.HunkID{FilePath: ref.FilePath, OldStart: ref.OldStart}] {
			return false
		}
	}
	if ch.ThreadID != "" {
		anchor, ok := allowed[ch.ThreadID]
		if !ok {
			return false
		}
		delete(allowed, ch.ThreadID)
		if len(ch.HunkRefs) > 0 && (anchor == nil || len(ch.HunkRefs) != 1 || anchor.Path != ch.HunkRefs[0].FilePath || anchor.OldStart != ch.HunkRefs[0].OldStart) {
			return false
		}
	}
	if ch.Screenshots != nil {
		return ch.Comparison != nil && strings.TrimSpace(ch.Comparison.Before) != "" && strings.TrimSpace(ch.Comparison.After) != "" && validScreenshots(ch.Screenshots)
	}
	return true
}

func validScreenshots(pair *session.StoryScreenshots) bool {
	if f := pair.Focus; len(f) > 0 && (len(f) != 4 || f[0] < 0 || f[1] < 0 || f[2] <= 0 || f[3] <= 0 || f[0]+f[2] > 100 || f[1]+f[3] > 100) {
		return false
	}
	return validImage(pair.Before) && validImage(pair.After)
}

func validImage(data string) bool {
	prefix, raw, ok := strings.Cut(data, ",")
	if !ok || (prefix != "data:image/png;base64" && prefix != "data:image/jpeg;base64") || strings.ContainsAny(raw, "\r\n") {
		return false
	}
	body, err := base64.StdEncoding.Strict().DecodeString(raw)
	if err != nil {
		return false
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || prefix != "data:image/"+format+";base64" || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 16_000_000 {
		return false
	}
	_, _, err = image.Decode(bytes.NewReader(body))
	return err == nil
}
