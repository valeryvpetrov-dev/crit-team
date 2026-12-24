package team

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"unicode/utf8"
)

type GuideHunk struct {
	Path     string `json:"file_path"`
	OldStart int    `json:"old_start"`
}

// GuideDetail is local evidence for the built-in generator. It never changes
// the hunk IDs or the protocol understood by existing Story plugins.
type GuideDetail struct {
	Added, Removed int
	Before, After  string
	FollowUp       bool
}

type GuideRequest struct {
	Details          map[GuideHunk]GuideDetail `json:"-"`
	Title            string                    `json:"title"`
	Base             string                    `json:"base"`
	Head             string                    `json:"head"`
	ScopeFingerprint string                    `json:"scope_fingerprint"`
	Hunks            []GuideHunk               `json:"hunks"`
	Diff             string                    `json:"diff"`
}

type Guide struct {
	Base     string         `json:"base_sha,omitempty"`
	Head     string         `json:"head_sha,omitempty"`
	Scope    string         `json:"scope_fingerprint"`
	Prologue GuidePrologue  `json:"prologue"`
	Chapters []GuideChapter `json:"chapters"`
}

type GuidePrologue struct {
	Title    string   `json:"title"`
	Overview string   `json:"overview"`
	Changes  []string `json:"key_changes"`
	Risks    []string `json:"risks"`
}

type Comparison struct {
	Before string `json:"before"`
	After  string `json:"after"`
}

type GuideChapter struct {
	Summary    string      `json:"summary"`
	Comparison *Comparison `json:"comparison,omitempty"`
	ID         string      `json:"id"`
	Title      string      `json:"title"`
	Hunks      []GuideHunk `json:"hunk_refs"`
}

type chapterKey struct {
	order  int
	folder string
}

const (
	followUp = iota
	implementation
	configuration
	tests
	documentation
)

var categories = []string{"Review feedback", "Code", "Build & configuration", "Tests", "Documentation"}

func category(file string, follow bool) int {
	if follow {
		return followUp
	}
	name := strings.ToLower(path.Base(file))
	folders := "/" + strings.ToLower(path.Dir(file)) + "/"
	stem := strings.TrimSuffix(name, path.Ext(name))
	switch {
	case strings.Contains(folders, "/test/"), strings.Contains(folders, "/tests/"),
		strings.Contains(folders, "/__tests__/"), strings.Contains(folders, "/androidtest/"),
		strings.HasPrefix(name, "test_"), strings.HasSuffix(stem, "_test"), strings.HasSuffix(stem, ".test"),
		strings.HasSuffix(stem, ".spec"), strings.HasSuffix(path.Base(file), "Test.kt"),
		strings.HasSuffix(path.Base(file), "Test.java"):
		return tests
	case strings.Contains(folders, "/docs/"), strings.HasSuffix(name, ".md"), strings.HasSuffix(name, ".rst"):
		return documentation
	case name == "go.mod", name == "go.sum", name == "makefile", name == "dockerfile",
		strings.HasSuffix(name, ".lock"), strings.Contains(name, ".gradle"),
		strings.HasSuffix(name, ".yml"), strings.HasSuffix(name, ".yaml"),
		strings.HasSuffix(name, ".toml"), name == "package.json", name == "package-lock.json":
		return configuration
	default:
		return implementation
	}
}

func count(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

// BuildGuide places each real hunk once, with previous discussions first.
// Only a single replacement is shown as a pair. Unrelated lines are never
// presented as each other's before/after state.
func BuildGuide(request GuideRequest) Guide {
	groups := map[chapterKey][]GuideHunk{}
	files := map[string]bool{}
	kinds := map[int]bool{}
	added, removed := 0, 0
	for _, hunk := range request.Hunks {
		detail := request.Details[hunk]
		kind := category(hunk.Path, detail.FollowUp)
		key := chapterKey{kind, path.Dir(hunk.Path)}
		if kind == followUp {
			key.folder = hunk.Path
		}
		groups[key] = append(groups[key], hunk)
		files[hunk.Path] = true
		kinds[category(hunk.Path, false)] = true
		added += detail.Added
		removed += detail.Removed
	}
	keys := make([]chapterKey, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].order != keys[j].order {
			return keys[i].order < keys[j].order
		}
		return keys[i].folder < keys[j].folder
	})
	guide := Guide{Base: request.Base, Head: request.Head, Scope: request.ScopeFingerprint}
	p := &guide.Prologue
	p.Title = shortTitle(request.Title)
	if strings.TrimSpace(p.Title) == "" {
		p.Title = "Review changes"
	}
	p.Overview = fmt.Sprintf("%s across %s · +%d / −%d lines", count(len(keys), "chapter"), count(len(files), "file"), added, removed)
	for i, key := range keys {
		hunks := groups[key]
		title := categories[key.order]
		if key.folder != "." {
			title += " · " + key.folder
		}
		var plus, minus int
		var names []string
		seen := map[string]bool{}
		for _, ref := range hunks {
			detail := request.Details[ref]
			plus += detail.Added
			minus += detail.Removed
			if !seen[ref.Path] {
				seen[ref.Path] = true
				if len(names) < 3 {
					names = append(names, codeName(path.Base(ref.Path)))
				}
			}
		}
		if len(seen) == 1 && key.order != followUp {
			title = categories[key.order] + " · " + hunks[0].Path
		}
		if len(seen) > len(names) {
			names = append(names, fmt.Sprintf("and %d more", len(seen)-len(names)))
		}
		summary := fmt.Sprintf("%s · +%d / −%d", strings.Join(names, ", "), plus, minus)
		chapter := GuideChapter{ID: fmt.Sprintf("chapter-%d", i+1), Title: chapterTitle(title), Summary: summary, Hunks: hunks}
		if len(hunks) == 1 {
			change := request.Details[hunks[0]]
			if plus == 1 && minus == 1 && change.Before != "" && change.After != "" && change.Before != change.After &&
				utf8.RuneCountInString(change.Before) <= 150 && utf8.RuneCountInString(change.After) <= 150 {
				chapter.Comparison = &Comparison{Before: change.Before, After: change.After}
			}
		}
		guide.Chapters = append(guide.Chapters, chapter)
	}
	if len(keys) > 0 && keys[0].order == followUp {
		p.Changes = append(p.Changes, "Start with the files that still have open feedback from the previous review.")
	}
	if kinds[implementation] && !kinds[tests] {
		p.Risks = append(p.Risks, "No test files were identified in this diff. Check that existing tests cover the changed behavior.")
	} else if kinds[tests] {
		p.Risks = append(p.Risks, "Check that the tests would fail on the old behavior and cover boundary cases.")
	}
	if kinds[configuration] {
		p.Risks = append(p.Risks, "Check defaults and upgrades for existing installations.")
	}
	if len(p.Risks) == 0 {
		p.Risks = []string{"Verify the examples and instructions against the current behavior."}
	}
	// Prefer a concrete example to a repeated count of the largest chapter.
	for _, ch := range guide.Chapters {
		pair := ch.Comparison
		if pair != nil && len([]rune(pair.Before)) <= 48 && len([]rune(pair.After)) <= 48 {
			p.Changes = append(p.Changes, fmt.Sprintf("%s → %s in %s", codeName(pair.Before), codeName(pair.After), codeName(path.Base(ch.Hunks[0].Path))))
			if len(p.Changes) == 3 {
				break
			}
		}
	}
	if len(p.Changes) == 0 && len(guide.Chapters) > 0 {
		biggest := guide.Chapters[0]
		for _, chapter := range guide.Chapters[1:] {
			if len(chapter.Hunks) > len(biggest.Hunks) {
				biggest = chapter
			}
		}
		p.Changes = append(p.Changes, fmt.Sprintf("%s in %s", count(len(biggest.Hunks), "changed block"), codeName(biggest.Title)))
	}
	return guide
}

// Chapter summaries are rendered as Markdown. Filenames are data, not links.
func codeName(name string) string {
	clean := strings.Join(strings.Fields(strings.ReplaceAll(name, "`", "′")), " ")
	return "`" + chapterTitle(clean) + "`"
}

func chapterTitle(value string) string {
	if utf8.RuneCountInString(value) <= 48 {
		return value
	}
	r := []rune(value)
	return string(r[:14]) + "…" + string(r[len(r)-33:])
}

func shortTitle(value string) string {
	if utf8.RuneCountInString(value) <= 48 {
		return value
	}
	return string([]rune(value)[:47]) + "…"
}
