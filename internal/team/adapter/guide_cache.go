package adapter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/session"
	"github.com/tomasz-tomczyk/crit/internal/story"
	"github.com/tomasz-tomczyk/crit/internal/team"
)

// PrepareGuide is limited to a source's pinned full range. The review daemon
// rechecks this evidence when opening and never relies on preloaded comments.
func (c Config) PrepareGuide(ctx context.Context, dir string, scope session.StoryScope, meta Snapshot) error {
	_, ids, _ := story.FromScope(scope)
	if len(ids) == 0 {
		return nil
	}
	title := meta.Title
	if title == "" {
		title = meta.Project
	}
	req := team.GuideRequest{Base: scope.BaseSHA, Head: scope.HeadSHA, ScopeFingerprint: story.Fingerprint(ids), Title: title}
	for _, h := range ids {
		req.Hunks = append(req.Hunks, team.GuideHunk{Path: h.FilePath, OldStart: h.OldStart})
	}
	_, err := c.buildGuide(ctx, dir, scope, req, meta, nil, true)
	return err
}

type preparedGuide struct {
	Key   string        `json:"key"`
	Story session.Story `json:"story"`
}

const preparedFile = "crit-team-prepared-guide.json"

func (c Config) preparedGuideKey(dir string, meta Snapshot, input story.PrepInput, req team.GuideRequest) string {
	if dir == "" || !c.Enabled("review-preloader") || c.Story != "" ||
		(!c.Enabled("guided-review") && !c.Enabled("ai-review")) || !preparableRange(meta, req) {
		return ""
	}
	// The Story fingerprint covers positions only. Include the visible diff,
	// messages, source, full discussions, configuration and executable revisions.
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	if encoder.Encode([]any{dir, meta, input, req, c}) != nil {
		return ""
	}
	paths := c.preparedGuidePrograms()
	if len(paths) == 0 {
		return ""
	}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || encoder.Encode([]any{path, info.Size(), info.ModTime().UnixNano(), info.Mode()}) != nil {
			return ""
		}
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func preparableRange(meta Snapshot, req team.GuideRequest) bool {
	return !meta.AgentGuide && !meta.Stack && meta.Previous == "" && meta.Plugin != "" && meta.Track != "" && meta.SourceID != "" &&
		team.ValidCommit(meta.Head) && team.ValidCommit(meta.SourceBase) && meta.Head == req.Head && meta.SourceBase == req.Base
}

func (c Config) preparedGuidePrograms() []string {
	program, err := os.Executable()
	if err != nil {
		return nil
	}
	paths := []string{program}
	for _, name := range []string{"guided-review", "ai-review"} {
		if !c.Enabled(name) {
			continue
		}
		cmd, ok := c.Extension(name)
		if !ok {
			return nil
		}
		paths = append(paths, cmd.Program)
		if cmd.bundled != "" {
			continue
		}
		// Custom commands with other layouts have unknown dependencies.
		if len(cmd.Args) < 5 || filepath.Base(cmd.Args[3]) != "runner.py" {
			return nil
		}
		paths = append(paths, cmd.Args[3], filepath.Join(filepath.Dir(cmd.Args[3]), "plugin.py"))
		if name == "ai-review" {
			if len(cmd.Args) != 6 {
				return nil
			}
			paths = append(paths, cmd.Args[5])
		}
	}
	return paths
}

func readPreparedGuide(dir, key string) (session.Story, bool) {
	var cached preparedGuide
	if key == "" {
		return cached.Story, false
	}
	path := filepath.Join(dir, ".git", preparedFile)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxMessage || time.Since(info.ModTime()) > 30*time.Minute {
		return cached.Story, false
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &cached) != nil || cached.Key != key {
		return session.Story{}, false
	}
	return cached.Story, true
}

func writePreparedGuide(dir, key string, g session.Story) error {
	data, err := json.Marshal(preparedGuide{Key: key, Story: g})
	if err != nil || len(data) > maxMessage {
		return errGuide
	}
	return session.AtomicWriteFile(filepath.Join(dir, ".git", preparedFile), data, 0600)
}
