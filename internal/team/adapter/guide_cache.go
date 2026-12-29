package adapter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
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
	return c.prepareGuide(ctx, dir, scope, meta, &guidePreparation{})
}

type guidePreparation struct {
	restored bool
}

func (c Config) prepareGuide(ctx context.Context, dir string, scope session.StoryScope, meta Snapshot, state *guidePreparation) error {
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
	_, err := c.buildGuide(ctx, dir, scope, req, meta, nil, state)
	return err
}

type preparedGuide struct {
	Key      string          `json:"key"`
	Saved    time.Time       `json:"saved"`
	Story    json.RawMessage `json:"story"`
	Checksum string          `json:"checksum"`
}

const preparedFile = "crit-team-prepared-guide.json"
const preparedTTL = 7 * 24 * time.Hour

func (c Config) canPrepareGuide() bool {
	return c.Enabled("review-preloader") && c.Story == "" &&
		(c.Enabled("guided-review") || c.Enabled("auto-review") || c.Enabled("ai-review"))
}

func (c Config) preparedGuideKey(dir string, meta Snapshot, input story.PrepInput, req team.GuideRequest) string {
	if dir == "" || !c.canPrepareGuide() || !preparableRange(meta, req) {
		return ""
	}
	profile := c.preparationProfile(true, meta.RepositoryID)
	if profile == "" {
		return ""
	}
	// A hunk fingerprint covers positions only. Include visible changes,
	// messages, repository, source and the current conversation.
	hash := sha256.New()
	if json.NewEncoder(hash).Encode([]any{dir, meta, input, req, profile}) != nil {
		return ""
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// Cache only a digest. Neither provider arguments nor environment values
// belong in the persisted guide or in the queue plugin input.
func (c Config) preparationProfile(content bool, repository string) string {
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	policy, err := c.Privacy()
	if err != nil {
		return ""
	}
	if content {
		// Only settings affecting this snapshot invalidate its saved chapters.
		_ = encoder.Encode([]any{policy.Access(repository), policy.Disabled()})
		for _, name := range []string{"guided-review", "ai-review", "auto-review", "visual-diff"} {
			if c.Enabled(name) {
				_ = encoder.Encode([]any{name, policy.Isolate[name]})
			}
		}
	} else {
		// Refresh the queue on any grant change. A listing need not contain
		// the clone identity until the source resolves the selected card.
		_ = encoder.Encode([]any{policy, policy.Disabled()})
	}
	// UI preferences, reminders and priorities do not affect the guide.
	_ = encoder.Encode([]any{c.Story, c.Enabled("incremental-review"), c.Enabled("review-history")})
	for _, name := range c.Sources {
		_ = encoder.Encode([]any{name, c.Plugins[name]})
	}
	for _, name := range []string{"PATH", "HOME", "LANG"} {
		_ = encoder.Encode(os.Getenv(name))
	}
	paths := c.preparedGuidePrograms(encoder)
	if len(paths) == 0 {
		return ""
	}
	for i, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || encoder.Encode([]any{path, info.Size(), info.ModTime().UnixNano(), info.Mode()}) != nil {
			return ""
		}
		// An update can preserve file size and modification time. Check
		// installed provider code by content as well, even across restarts.
		if content && i > 0 {
			f, err := os.Open(path)
			if err != nil {
				return ""
			}
			n, err := io.Copy(hash, f)
			f.Close()
			if err != nil || n != info.Size() {
				return ""
			}
		}
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func preparableRange(meta Snapshot, req team.GuideRequest) bool {
	for _, d := range meta.Discussions {
		if d.Notice != "" {
			return false
		}
	}
	return !meta.Own && !meta.AgentGuide && !meta.Stack && meta.Previous == "" && meta.Plugin != "" && meta.Track != "" && meta.SourceID != "" &&
		team.ValidCommit(meta.Head) && team.ValidCommit(meta.SourceBase) && meta.Head == req.Head && meta.SourceBase == req.Base
}

func (c Config) preparedGuidePrograms(encoder *json.Encoder) []string {
	program, err := os.Executable()
	if err != nil {
		return nil
	}
	paths := []string{program}
	names := []string{"guided-review", "ai-review"}
	if c.Enabled("auto-review") {
		names = []string{"guided-review", "auto-review", "visual-diff"}
	}
	for _, name := range names {
		if !c.Enabled(name) {
			continue
		}
		cmd, ok := c.Extension(name)
		if !ok {
			return nil
		}
		_ = encoder.Encode([]any{name, cmd})
		for _, key := range cmd.Environment {
			value, set := os.LookupEnv(key)
			_ = encoder.Encode([]any{key, set, value})
		}
		paths = append(paths, cmd.Program)
		if cmd.bundled != "" {
			continue
		}
		// Custom commands with other layouts have unknown dependencies.
		if len(cmd.Args) < 5 || !filepath.IsAbs(cmd.Args[3]) || filepath.Base(cmd.Args[3]) != "runner.py" {
			return nil
		}
		paths = append(paths, cmd.Args[3], filepath.Join(filepath.Dir(cmd.Args[3]), "plugin.py"))
		if name != "guided-review" {
			if len(cmd.Args) != 6 || !filepath.IsAbs(cmd.Args[5]) {
				return nil
			}
			paths = append(paths, cmd.Args[5])
		}
	}
	return paths
}

func (p preparedGuide) checksum() string {
	hash := sha256.New()
	_ = json.NewEncoder(hash).Encode([]any{p.Key, p.Saved})
	hash.Write(p.Story)
	return hex.EncodeToString(hash.Sum(nil))
}

func freshPreparation(t time.Time) bool {
	age := time.Since(t)
	return age >= 0 && age <= preparedTTL
}

func readPreparedGuide(dir, key string) (session.Story, bool) {
	var cached preparedGuide
	if key == "" {
		return session.Story{}, false
	}
	path := filepath.Join(dir, ".git", preparedFile)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxMessage || !freshPreparation(info.ModTime()) {
		return session.Story{}, false
	}
	data, err := os.ReadFile(path)
	var guide session.Story
	if err != nil || json.Unmarshal(data, &cached) != nil || cached.Key != key ||
		!freshPreparation(cached.Saved) || cached.Checksum != cached.checksum() ||
		json.Unmarshal(cached.Story, &guide) != nil {
		return session.Story{}, false
	}
	return guide, true
}

func writePreparedGuide(dir, key string, g session.Story) error {
	storyData, err := json.Marshal(g)
	if err != nil || key == "" || len(storyData) > maxMessage {
		return errGuide
	}
	record := preparedGuide{Key: key, Saved: time.Now().UTC(), Story: storyData}
	record.Checksum = record.checksum()
	data, err := json.Marshal(record)
	if err != nil || len(data) > maxMessage {
		return errGuide
	}
	return session.AtomicWriteFile(filepath.Join(dir, ".git", preparedFile), data, 0600)
}
