package adapter

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/daemon"
	"github.com/tomasz-tomczyk/crit/internal/session"
	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/teamaccess"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
)

type GitReview struct {
	Home string
}

func (a GitReview) Open(ctx context.Context, target team.Target) (string, error) {
	return a.open(ctx, target, nil)
}

// OpenForAgent reserves a protected range for a guide supplied by the agent.
// Reuse the same daemon and snapshot as the interactive command.
func (a GitReview) OpenForAgent(ctx context.Context, target team.Target) (team.Card, error) {
	var card team.Card
	if target.Document != "" {
		return card, errors.New("expected a Git range")
	}
	target.Protected = true
	target.AgentGuide = true
	_, err := a.open(ctx, target, &card)
	return card, err
}

func (a GitReview) open(ctx context.Context, target team.Target, card *team.Card) (string, error) {
	if target.Previous != "" {
		cfg, err := Load(a.Home)
		if err != nil {
			return "", err
		}
		if !cfg.Enabled("incremental-review") {
			return "", errors.New("enable incremental-review first")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 140*time.Second)
	defer cancel()
	unlock, err := (LocalStore{Home: a.Home}).lockReviewStorage()
	if err != nil {
		return "", err
	}
	unlock = sync.OnceFunc(unlock)
	defer unlock()
	if target.Document != "" {
		return a.openDocument(ctx, target)
	}
	if !filepath.IsAbs(target.Repository) || !team.ValidCommit(target.Base) || !team.ValidCommit(target.Head) {
		return "", errors.New("review needs a local repository and exact commit IDs")
	}
	cwd, base, err := a.snapshot(ctx, target)
	if err != nil {
		return "", err
	}

	key := snapshotKey(cwd, base, target.Head)
	access, err := snapshotAccess(a.Home, cwd, key, target.Protected)
	if err != nil {
		return "", err
	}
	args := []string{"--range", base + ".." + target.Head, "--host", "127.0.0.1", "--no-open", "--vcs", "git"}
	entry, err := daemon.StartDaemonInDir(key, append(args, "--session-key", key), cwd)
	if err != nil {
		return "", errors.New("could not start the local review")
	}
	if card != nil {
		if err := a.agentCard(ctx, key, entry, card); err != nil {
			return "", err
		}
		if card.Head != target.Head || card.Base != base {
			return "", errors.New("review range changed while opening")
		}
		return "", nil
	}
	client := &http.Client{Timeout: 130 * time.Second, Transport: &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	client = teamaccess.Client(client, cwd, entry.Port)
	url := entry.ConnURL()
	if err := waitReady(ctx, client, url+"/api/team/card", nil); err != nil {
		return "", err
	}
	unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url+"/api/team/guide", strings.NewReader("{}"))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err == nil {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return access.BrowserURL(url, "/#story"), nil
		}
	}
	// The range and comments remain available if a story provider fails.
	return access.BrowserURL(url, ""), nil
}

// Current returns one local round without querying other sessions or sources.
func (a GitReview) Current(ctx context.Context, key string) (team.Card, error) {
	var card team.Card
	if !daemon.ValidSessionKey(key) {
		return card, errors.New("invalid session ID")
	}
	entry, alive := daemon.FindAliveSession(key)
	if !alive {
		return card, errors.New("session unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := a.agentCard(ctx, key, entry, &card)
	return card, err
}

func (a GitReview) agentCard(ctx context.Context, key string, entry daemon.SessionEntry, card *team.Card) error {
	client := &http.Client{Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	client = teamaccess.Client(client, entry.CWD, entry.Port)
	base := localReviewURL(entry.Host, entry.Port)
	if base == "" {
		return errors.New("expected a local review address")
	}
	url := base + "/api/team/card"
	if err := waitReady(ctx, client, url, card); err != nil {
		return err
	}
	if card.ID != key || card.Started.Format(time.RFC3339Nano) != entry.StartedAt {
		return errors.New("review identity changed while opening")
	}
	receipt, err := (LocalStore{Home: a.Home}).Read(card.ID, card.Generation, card.Round)
	if err == nil {
		if receipt.Session != key || receipt.Generation != card.Generation || receipt.Round != card.Round || receipt.Base != card.Base || receipt.Head != card.Head {
			return errors.New("saved Finish belongs to another review")
		}
		card.State = "finished"
	} else if !errors.Is(err, os.ErrNotExist) || card.State != "open" {
		return errors.New("could not verify review state")
	}
	return nil
}

func waitReady(ctx context.Context, client *http.Client, url string, card *team.Card) error {
	tick := time.NewTicker(120 * time.Millisecond)
	defer tick.Stop()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err == nil {
			if resp.StatusCode == http.StatusOK && card != nil {
				err = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(card)
			}
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return err
			}
			if resp.StatusCode != http.StatusServiceUnavailable {
				return errors.New("the local review did not become ready")
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func (a GitReview) snapshot(ctx context.Context, target team.Target) (string, string, error) {
	// Only the object database is shared. Repository hooks, project config,
	// worktree files and refs are outside the review snapshot.
	objects, err := git(ctx, target.Repository, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil || !filepath.IsAbs(objects) || strings.ContainsAny(objects, "\r\n") {
		return "", "", errors.New("could not read the project's Git objects")
	}
	format, err := git(ctx, target.Repository, "rev-parse", "--show-object-format")
	if err != nil || (format != "sha1" && format != "sha256") {
		return "", "", errors.New("unsupported Git object format")
	}
	identity := target.Track
	if target.Stack {
		identity += "\x00stack"
	}
	track := sha256.Sum256([]byte(objects + "\x00" + identity))
	if target.PreviousTrack != "" && target.PreviousTrack != hex.EncodeToString(track[:]) {
		return "", "", errors.New("the local repository changed since the last review. Open the full review")
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{hex.EncodeToString(track[:]), target.Base, target.Head, target.PreviousBase, target.Previous, fmt.Sprint(target.Protected)}, "\x00")))
	root := filepath.Join(userdirs.StateDir(a.Home), "team-snapshots")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", "", err
	}
	dst := filepath.Join(root, hex.EncodeToString(sum[:16]))
	meta := Snapshot{RepositoryID: objectID(objects), Head: target.Head, Stack: target.Stack, Title: target.Label, Project: target.Project, GroupLabel: target.GroupLabel, Track: hex.EncodeToString(track[:]), Plugin: target.Plugin, SourceID: target.SourceID, Own: target.Own,
		Previous: target.Previous, PreviousBase: target.PreviousBase, SourceBase: target.Base, Discussions: target.Discussions,
		Protected: target.Protected, AgentGuide: target.AgentGuide}
	if meta.Project == "" {
		meta.Project = filepath.Base(target.Repository)
	}
	if base, err := os.ReadFile(filepath.Join(dst, ".git", "crit-team-base")); err == nil && team.ValidCommit(string(base)) {
		return dst, string(base), writeSnapshot(dst, meta)
	}
	tmp, err := os.MkdirTemp(root, ".prepare-")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(tmp)
	if _, err := git(ctx, tmp, "init", "--quiet", "--template=", "--object-format="+format); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(filepath.Join(tmp, ".git", "objects", "info", "alternates"), []byte(objects+"\n"), 0o600); err != nil {
		return "", "", err
	}
	for _, rev := range []string{target.Base, target.Head} {
		if _, err := git(ctx, tmp, "cat-file", "-e", rev+"^{commit}"); err != nil {
			return "", "", errors.New("review commits are unavailable locally")
		}
	}
	if _, err := git(ctx, tmp, "update-ref", "--no-deref", "HEAD", target.Head); err != nil {
		return "", "", err
	}
	base, err := reviewBase(ctx, tmp, target)
	if err != nil {
		return "", "", err
	}
	if err := os.WriteFile(filepath.Join(tmp, ".git", "crit-team-base"), []byte(base), 0o600); err != nil {
		return "", "", err
	}
	if err := writeSnapshot(tmp, meta); err != nil {
		return "", "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		prior, readErr := os.ReadFile(filepath.Join(dst, ".git", "crit-team-base"))
		if readErr != nil || string(prior) != base {
			return "", "", err
		}
	}
	return dst, base, nil
}

type Snapshot struct {
	RepositoryID string            `json:"repository_id,omitempty"`
	GroupLabel   string            `json:"group_label,omitempty"`
	Own          bool              `json:"own,omitempty"`
	Stack        bool              `json:"stack,omitempty"`
	AgentGuide   bool              `json:"agent_guide,omitempty"`
	Protected    bool              `json:"protected,omitempty"`
	Track        string            `json:"track,omitempty"`
	Plugin       string            `json:"plugin,omitempty"`
	SourceID     string            `json:"source_id,omitempty"`
	Previous     string            `json:"previous,omitempty"`
	PreviousBase string            `json:"previous_base,omitempty"`
	SourceBase   string            `json:"source_base,omitempty"`
	Head         string            `json:"head,omitempty"`
	Title        string            `json:"title,omitempty"`
	Project      string            `json:"project,omitempty"`
	Discussions  []team.Discussion `json:"discussions,omitempty"`
}

func writeSnapshot(path string, value Snapshot) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return session.AtomicWriteFile(filepath.Join(path, teamaccess.SnapshotFilename), data, 0o600)
}

func snapshotKey(dir, base, head string) string {
	return daemon.SessionKey(dir, "", []string{"team", base, head})
}

// MatchesSnapshotRange checks the same path used at open time. The daemon
// resolves symlinks in cwd, while existing keys include the configured path.
func MatchesSnapshotRange(home, cwd string, card team.Card) bool {
	if !team.ValidCommit(card.Base) || !team.ValidCommit(card.Head) || ReadSnapshot(home, cwd).Head != card.Head {
		return false
	}
	dir := filepath.Join(userdirs.StateDir(home), "team-snapshots", filepath.Base(cwd))
	return snapshotKey(dir, card.Base, card.Head) == card.ID
}

func ReadSnapshot(home, cwd string) Snapshot {
	root := filepath.Join(userdirs.StateDir(home), "team-snapshots")
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	if filepath.Dir(cwd) != root {
		return Snapshot{}
	}
	data, err := os.ReadFile(filepath.Join(cwd, teamaccess.SnapshotFilename))
	var meta Snapshot
	if err != nil || json.Unmarshal(data, &meta) != nil {
		return Snapshot{}
	}
	return meta
}

func reviewBase(ctx context.Context, dir string, target team.Target) (string, error) {
	if target.Previous == "" {
		return target.Base, nil
	}
	if !team.ValidCommit(target.Previous) || !team.ValidCommit(target.PreviousBase) {
		return "", errors.New("invalid previous review range")
	}
	ancestor, err := git(ctx, dir, "merge-base", target.PreviousBase, target.Previous)
	if err != nil || ancestor != target.PreviousBase {
		return "", errors.New("the previous review range is unavailable")
	}
	if target.PreviousBase == target.Base {
		return target.Previous, nil
	}
	// Replay the previously reviewed patch on the current base, so changes
	// pulled in from the target branch don't count as review feedback.
	tree, err := git(ctx, dir, "merge-tree", "--write-tree", "--merge-base="+target.PreviousBase, "-Xtheirs", target.Base, target.Previous)
	if err != nil || !team.ValidCommit(tree) {
		return "", errors.New("could not replay the previous patch; open the current change instead")
	}
	return git(ctx, dir, "commit-tree", tree, "-p", target.Base, "-m", "Previous review "+target.Previous)
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	for _, row := range os.Environ() {
		if !strings.HasPrefix(row, "GIT_") {
			cmd.Env = append(cmd.Env, row)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_NO_LAZY_FETCH=1",
		"GIT_TERMINAL_PROMPT=0", "GIT_AUTHOR_NAME=Crit Team", "GIT_COMMITTER_NAME=Crit Team",
		"GIT_AUTHOR_EMAIL=crit-team@example.invalid", "GIT_COMMITTER_EMAIL=crit-team@example.invalid",
		"GIT_AUTHOR_DATE=2000-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2000-01-01T00:00:00Z")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return strings.TrimSpace(out.String()), nil
}

func snapshotAccess(home, path, sessionKey string, protected bool) (teamaccess.Key, error) {
	if !protected {
		return "", nil
	}
	access, err := teamaccess.Lookup(home, path)
	if access != "" {
		return access, nil
	}
	if err != nil && !errors.Is(err, teamaccess.ErrIncompleteKey) {
		return "", err
	}
	// A live daemon may still hold the previous key in memory. Restart only
	// this snapshot before replacing its invalid key on disk.
	if entry, alive := daemon.FindAliveSession(sessionKey); alive {
		if canonical(entry.CWD) != canonical(path) {
			return "", errors.New("running review belongs to a different snapshot")
		}
		if err := daemon.StopDaemon(sessionKey); err != nil {
			return "", err
		}
	}
	return teamaccess.Ensure(home, path)
}
