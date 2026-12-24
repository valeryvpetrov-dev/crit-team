package share

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tomasz-tomczyk/crit/internal/session"
)

func TestAgentOnlyThreadStaysLocal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "review")
	path := session.ReviewPathsFor(dir).Review
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const content = `{"files":{"hours.go":{"comments":[{"body":"Explain this","agent_only":true},{"body":"Check holidays"}]}},"review_comments":[{"body":"Rewrite","agent_only":true}]}`
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	for _, resolved := range []bool{false, true} {
		got, _ := loadCommentsFromCritJSON(dir, []string{"hours.go"}, resolved, false, "")
		if len(got) != 1 || got[0].Body != "Check holidays" {
			t.Fatalf("unexpected shared comments: %+v", got)
		}
	}
}
