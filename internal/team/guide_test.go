package team

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestGuideThreadOnlyExportsVerifiedAnchors(t *testing.T) {
	thread := GuideThread{ID: "first", Path: "unrelated.txt", Start: 31, End: 32}
	b, err := json.Marshal(thread)
	if err != nil || strings.Contains(string(b), "unrelated.txt") || strings.Contains(string(b), "31") {
		t.Fatalf("unverified anchor in %s, %v", b, err)
	}
	thread.Anchor = &GuideHunk{Path: "visible.txt", OldStart: 21}
	b, err = json.Marshal(thread)
	if err != nil || !strings.Contains(string(b), `"file_path":"visible.txt"`) {
		t.Fatalf("missing verified anchor in %s, %v", b, err)
	}
}
