package team

import (
	"fmt"
	"path"
	"sort"
	"unicode/utf8"
)

type GuideHunk struct {
	Path     string `json:"file_path"`
	OldStart int    `json:"old_start"`
}

type GuideRequest struct {
	Title            string      `json:"title"`
	Base             string      `json:"base"`
	Head             string      `json:"head"`
	ScopeFingerprint string      `json:"scope_fingerprint"`
	Hunks            []GuideHunk `json:"hunks"`
	Diff             string      `json:"diff"`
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

type GuideChapter struct {
	ID    string      `json:"id"`
	Title string      `json:"title"`
	Hunks []GuideHunk `json:"hunk_refs"`
}

// BuildGuide groups hunks without external services. An authored guide can
// replace it through the story.build port.
func BuildGuide(request GuideRequest) Guide {
	groups := map[string][]GuideHunk{}
	for _, hunk := range request.Hunks {
		folder := path.Dir(hunk.Path)
		if folder == "." {
			folder = "Files in the repository root"
		}
		groups[folder] = append(groups[folder], hunk)
	}
	names := make([]string, 0, len(groups))
	for name := range groups {
		names = append(names, name)
	}
	sort.Strings(names)
	guide := Guide{Base: request.Base, Head: request.Head, Scope: request.ScopeFingerprint,
		Prologue: GuidePrologue{
			Title:    shortTitle(request.Title),
			Overview: "The chapters group changes by directory.",
			Changes:  []string{fmt.Sprintf("%d changed hunks in %d groups.", len(request.Hunks), len(names))},
			Risks:    []string{"Check behavior and edge cases in the diff."},
		}}
	for i, name := range names {
		guide.Chapters = append(guide.Chapters, GuideChapter{
			ID: fmt.Sprintf("chapter-%d", i+1), Title: shortTitle(name), Hunks: groups[name],
		})
	}
	return guide
}

func shortTitle(value string) string {
	if utf8.RuneCountInString(value) <= 48 {
		return value
	}
	return string([]rune(value)[:47]) + "…"
}
