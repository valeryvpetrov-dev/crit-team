package team

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestGuideFromHunks(t *testing.T) {
	hunks := []GuideHunk{
		{"README.md", 2}, {"src/hours.py", 0}, {"src/hours.py", 15},
		{"src/test_hours.py", 4}, {"build.gradle.kts", 9}, {"src/note.py", 1},
	}
	req := GuideRequest{Title: "Sunday", Hunks: hunks, Details: map[GuideHunk]GuideDetail{
		hunks[1]: {Added: 5}, hunks[2]: {Removed: 3},
		hunks[5]: {FollowUp: true, Added: 1, Removed: 1, Before: "14", After: "16"},
	}}
	g := BuildGuide(req)
	if len(g.Chapters) != 5 || !strings.Contains(g.Prologue.Overview, "+6 / −4") {
		t.Fatalf("incorrect guide: %+v", g)
	}
	for i, kind := range []string{"Review feedback", "Code", "Build & configuration", "Tests", "Documentation"} {
		if !strings.HasPrefix(g.Chapters[i].Title, kind) {
			t.Fatalf("wrong order: %+v", g.Chapters)
		}
	}
	pair := g.Chapters[0].Comparison
	if pair == nil || pair.Before != "14" || pair.After != "16" || g.Chapters[1].Comparison != nil {
		t.Fatalf("incorrect comparison: %+v", g.Chapters)
	}
	visits := map[GuideHunk]int{}
	for _, c := range g.Chapters {
		for _, h := range c.Hunks {
			visits[h]++
		}
	}
	for _, h := range hunks {
		if visits[h] != 1 {
			t.Fatalf("lost or duplicated hunk %+v", h)
		}
	}
}

func TestGuideBoundedTitles(t *testing.T) {
	long := strings.Repeat("資料", 64)
	g := BuildGuide(GuideRequest{Title: long, Hunks: []GuideHunk{{long + "/a`[link](file).go", 1}}})
	for _, title := range []string{g.Chapters[0].Title, g.Prologue.Title} {
		if !utf8.ValidString(title) || utf8.RuneCountInString(title) > 48 {
			t.Error(title)
		}
	}
	if strings.Count(g.Chapters[0].Summary, "`") != 2 {
		t.Error(g.Chapters[0].Summary)
	}
}
