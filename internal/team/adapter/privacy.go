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
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/daemon"
	"github.com/tomasz-tomczyk/crit/internal/session"
	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/plugins"
)

// Keep policy separate from team.json, which old daemons also read. No
// credentials, project names or provider arguments belong in this file.
type Privacy struct {
	Version      int               `json:"version"`
	AI           string            `json:"ai"`
	Repositories map[string]string `json:"repositories"`
	Isolate      map[string]bool   `json:"isolate"`
}

var errPolicy = errors.New("invalid privacy.json: providers are blocked. Restore a valid policy before changing access")

func readPrivacy(root string) (Privacy, error) {
	defaults := Privacy{1, "selected", map[string]string{}, map[string]bool{}}
	if root == "" {
		return defaults, nil
	}
	file := filepath.Join(root, "privacy.json")
	info, err := os.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return defaults, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return Privacy{}, errPolicy
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return Privacy{}, errPolicy
	}
	// encoding/json normally accepts duplicate keys and folds case. Neither
	// behavior is appropriate for consent settings.
	if !uniquePolicyKeys(json.NewDecoder(bytes.NewReader(raw)), true) {
		return Privacy{}, errPolicy
	}
	var p Privacy
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || dec.Decode(new(any)) != io.EOF || p.Version != 1 || (p.AI != "off" && p.AI != "selected") || p.Repositories == nil || p.Isolate == nil {
		return Privacy{}, errPolicy
	}
	for id, grant := range p.Repositories {
		if _, err := hex.DecodeString(id); err != nil || len(id) != 64 || (grant != "manual" && grant != "background") {
			return Privacy{}, errPolicy
		}
	}
	for name, on := range p.Isolate {
		if !team.ValidID(name) || !on {
			return Privacy{}, errPolicy
		}
	}
	return p, nil
}

func uniquePolicyKeys(d *json.Decoder, root bool) bool {
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		k, err := d.Token()
		key, ok := k.(string)
		if err != nil || !ok || seen[key] {
			return false
		}
		seen[key] = true
		if root {
			switch key {
			case "repositories", "isolate":
				if !uniquePolicyKeys(d, false) {
					return false
				}
				continue
			case "version", "ai":
			default:
				return false
			}
		}
		value, err := d.Token()
		if _, delim := value.(json.Delim); err != nil || value == nil || delim {
			return false
		}
	}
	end, err := d.Token()
	return err == nil && end == json.Delim('}')
}

func (c Config) Privacy() (Privacy, error) { return readPrivacy(c.root) }

func (p Privacy) Disabled() bool {
	// An environment override can only tighten the saved policy.
	return p.AI != "selected" || os.Getenv("CRIT_TEAM_AI") != ""
}

func (p Privacy) Access(key string) string {
	if !p.Disabled() {
		if mode := p.Repositories[key]; mode != "" {
			return mode
		}
	}
	return "off"
}

// A worktree shares the original object store. A second clone has its own
// identity, even with the same project label, Git remote or commit.
func objectID(objects string) string {
	path, err := filepath.EvalSymlinks(objects)
	if err != nil || !filepath.IsAbs(path) {
		return ""
	}
	instance, err := directoryIdentity(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(path+"\x00"+instance)))
}

// Do not authorize a diff selected by a Git environment override using
// the identity of the shell's working directory.
func overriddenRepository() bool {
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_INDEX_FILE", "GIT_CONFIG_PARAMETERS", "GIT_CEILING_DIRECTORIES", "GIT_DISCOVERY_ACROSS_FILESYSTEM"} {
		if os.Getenv(name) != "" {
			return true
		}
	}
	// IDEs and CI often inject credentials and maintenance settings. They
	// cannot select the source tree. Refuse all other injected config.
	if raw := os.Getenv("GIT_CONFIG_COUNT"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 1024 {
			return true
		}
		for i := 0; i < n; i++ {
			key := strings.ToLower(os.Getenv("GIT_CONFIG_KEY_" + strconv.Itoa(i)))
			if !strings.HasPrefix(key, "credential.") && !strings.HasPrefix(key, "http.") && key != "maintenance.auto" && key != "gc.auto" {
				return true
			}
		}
	}
	return false
}

func RepositoryID(dir string) (string, error) {
	if overriddenRepository() {
		return "", errors.New("unset Git repository overrides before checking repository access")
	}
	if dir == "" {
		return "", errors.New("specify a local Git repository")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	objects, err := git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err == nil && !strings.ContainsAny(objects, "\r\n") {
		if id := objectID(objects); id != "" {
			return id, nil
		}
	}
	return "", errors.New("cannot identify the Git object store for this repository")
}

func (c Config) ChangePrivacy(action, value string, background bool) error {
	if c.root == "" {
		return errors.New("missing settings directory")
	}
	if err := os.MkdirAll(c.root, 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(c.root, ".privacy.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = daemon.FlockExclusive(f); err != nil {
		return err
	}
	p, err := c.Privacy()
	if err != nil {
		return err
	}
	switch action {
	case "ai":
		switch value {
		case "off":
			p.AI = "off"
		case "on":
			p.AI = "selected"
		default:
			return errors.New("use privacy ai on or off")
		}
	case "allow", "deny":
		id, err := RepositoryID(value)
		if err != nil {
			return err
		}
		if action == "deny" {
			delete(p.Repositories, id)
		} else if background {
			p.Repositories[id] = "background"
		} else {
			p.Repositories[id] = "manual"
		}
	case "isolate", "unrestrict":
		spec, _ := plugins.Lookup(value)
		if !team.ValidID(value) || action == "isolate" && len(c.Plugins[value].Operations) == 0 && !(spec.Default && len(spec.Operations) > 0) {
			return errors.New("choose an installed executable plugin")
		}
		if action == "isolate" {
			p.Isolate[value] = true
		} else {
			delete(p.Isolate, value)
		}
	default:
		return errors.New("unknown privacy action")
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if len(data) >= 1<<20 {
		return errors.New("too many privacy rules")
	}
	return session.AtomicWriteFile(filepath.Join(c.root, "privacy.json"), append(data, '\n'), 0600)
}

// CaptureReviewID pins the origin before loading a diff. Inbox snapshots
// borrow their source clone's objects through a single Git alternate.
func CaptureReviewID(dir string, meta Snapshot) string {
	if meta.Track == "" && meta.RepositoryID == "" {
		id, _ := RepositoryID(dir)
		return id
	}
	if dir == "" || meta.RepositoryID == "" || overriddenRepository() {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(dir, ".git", "objects", "info", "alternates"))
	if err != nil || objectID(strings.TrimSuffix(string(data), "\n")) != meta.RepositoryID {
		return ""
	}
	return meta.RepositoryID
}

// ForReview binds every provider check, including retries, to this review.
// An empty captured identity denies access even if a clone later appears.
func (c Config) ForReview(id string) Config {
	c.reviewID = &id
	return c
}

// AIAllowed applies to Crit Team providers and the optional in-app agent command.
func (c Config) AIAllowed(dir string, meta Snapshot, background bool) bool {
	p, err := c.Privacy()
	if overriddenRepository() {
		return false
	}
	if err != nil || p.Disabled() || len(p.Repositories) == 0 {
		return false
	}
	key := meta.RepositoryID
	if c.reviewID != nil {
		key = *c.reviewID
		if key == "" || key != CaptureReviewID(dir, meta) {
			return false
		}
	} else if key == "" && meta.Track == "" {
		key, _ = RepositoryID(dir)
	}
	mode := p.Access(key)
	return mode == "background" || mode == "manual" && !background
}

// WithGuidePolicy restricts a per-request copy, without changing installed extensions.
func (c Config) WithGuidePolicy(dir string, meta Snapshot, background bool) Config {
	if c.Story == "" && !c.Enabled("ai-review") && !c.Enabled("auto-review") {
		return c
	}
	if c.AIAllowed(dir, meta, background) {
		return c
	}
	if c.Story != "" && (c.Story != "file-guide" || c.CommandPermissions(c.Story).Origin != "bundled") {
		c.Story = ""
	}
	c.Extensions = maps.Clone(c.Extensions)
	if c.Extensions == nil {
		c.Extensions = map[string]bool{}
	}
	c.Extensions["ai-review"] = false
	c.Extensions["auto-review"] = false
	return c
}
