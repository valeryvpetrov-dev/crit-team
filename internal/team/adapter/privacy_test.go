package adapter

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func requireRepositoryIdentity(t *testing.T) {
	t.Helper()
	t.Setenv("CRIT_TEAM_AI", "")
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("repository grants require filesystem identity support")
	}
}

func TestUnsupportedIdentityDeniesConsent(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		t.Skip("supported platform")
	}
	t.Setenv("CRIT_TEAM_AI", "")
	repo := t.TempDir()
	if err := exec.Command("git", "init", "-q", repo).Run(); err != nil {
		t.Fatal(err)
	}
	cfg := Config{root: t.TempDir()}
	if _, err := RepositoryID(repo); err == nil || cfg.ChangePrivacy("allow", repo, true) == nil || cfg.AIAllowed(repo, Snapshot{}, true) {
		t.Fatal("granted access without repository identity")
	}
}

// Use a real Git object store for the same identity checks as a review.
func grantFixture(t *testing.T, cfg Config, repo string, background bool) string {
	t.Helper()
	if out, err := exec.Command("git", "init", "-q", "--template=", repo).CombinedOutput(); err != nil {
		t.Fatalf("init: %v %s", err, out)
	}
	if err := cfg.ChangePrivacy("allow", repo, background); err != nil {
		t.Fatal(err)
	}
	id, err := RepositoryID(repo)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestPrivacyRepositoryConsent(t *testing.T) {
	requireRepositoryIdentity(t)
	cfg := Config{root: t.TempDir(), Extensions: map[string]bool{"ai-review": true, "auto-review": true}}
	repo := t.TempDir()
	other := t.TempDir()
	check := func(dir string, meta Snapshot, background, want bool) {
		t.Helper()
		effective := cfg.WithGuidePolicy(dir, meta, background)
		for _, name := range []string{"ai-review", "auto-review"} {
			if effective.Enabled(name) != want || !cfg.Enabled(name) {
				t.Fatalf("%s, background=%v, expected %v", name, background, want)
			}
		}
		if !effective.Enabled("guided-review") {
			t.Fatal("local guide disabled")
		}
	}
	check(repo, Snapshot{}, false, false)
	key := grantFixture(t, cfg, repo, false)
	snap := Snapshot{Track: "change", RepositoryID: key}
	check(repo, Snapshot{}, false, true)
	check(other, snap, false, true)
	check(other, snap, true, false)
	check(other, Snapshot{Track: "old"}, false, false)
	if out, err := exec.Command("git", "clone", "-q", repo, other).CombinedOutput(); err != nil {
		t.Fatalf("clone %s: %v", out, err)
	}
	check(other, Snapshot{}, false, false)
	if err := cfg.ChangePrivacy("allow", repo, true); err != nil {
		t.Fatal(err)
	}
	check(other, snap, true, true)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(repo, alias); err == nil {
		check(alias, Snapshot{}, true, true)
	}
	if err := cfg.ChangePrivacy("ai", "off", false); err != nil {
		t.Fatal(err)
	}
	check(repo, snap, false, false)
	if err := cfg.ChangePrivacy("ai", "on", false); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CRIT_TEAM_AI", "off")
	check(other, snap, true, false)
	t.Setenv("CRIT_TEAM_AI", "")
	if err := cfg.ChangePrivacy("deny", repo, false); err != nil {
		t.Fatal(err)
	}
	check(repo, snap, false, false)
	if err := os.WriteFile(filepath.Join(cfg.root, "privacy.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	check(other, snap, true, false)
	if err := cfg.ChangePrivacy("ai", "on", false); err == nil {
		t.Fatal("silently replaced broken policy")
	}
}

func TestPrivacyWorktreeAndReplacement(t *testing.T) {
	requireRepositoryIdentity(t)
	cfg := Config{root: t.TempDir()}
	parent := t.TempDir()
	repo := filepath.Join(parent, "repo")
	grantFixture(t, cfg, repo, true)
	work := filepath.Join(parent, "work")
	for _, args := range [][]string{{"-c", "user.name=Demo", "-c", "user.email=demo@example.invalid", "commit", "--allow-empty", "-qm", "init"}, {"worktree", "add", "--detach", work}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	if !cfg.AIAllowed(work, Snapshot{}, true) {
		t.Fatal("linked worktree lost consent")
	}
	if err := os.Rename(repo, repo+".old"); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "init", "-q", repo).Run(); err != nil {
		t.Fatal(err)
	}
	if cfg.AIAllowed(repo, Snapshot{}, true) {
		t.Fatal("new clone inherited consent")
	}
}

func TestPrivacyRejectAmbiguousKeys(t *testing.T) {
	cfg := Config{root: t.TempDir()}
	for _, raw := range []string{
		`{"version":1,"ai":"off","ai":"selected","repositories":{},"isolate":{}}`,
		`{"version":1,"AI":"selected","repositories":{},"isolate":{}}`,
		`{"version":1,"ai":"selected","repositories":{},"isolate":{"abc":false,"abc":true}}`,
	} {
		if err := os.WriteFile(filepath.Join(cfg.root, "privacy.json"), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := cfg.Privacy(); err == nil {
			t.Fatal("ambiguous policy was accepted")
		}
	}
}

func TestPrivacyOpenReviewDoesNotInheritReplacementGrant(t *testing.T) {
	requireRepositoryIdentity(t)
	cfg := Config{root: t.TempDir(), Extensions: map[string]bool{"ai-review": true}}
	repo := t.TempDir()
	meta := Snapshot{}
	first := grantFixture(t, cfg, repo, false)
	open := cfg.ForReview(CaptureReviewID(repo, meta))
	if !open.WithGuidePolicy(repo, meta, false).Enabled("ai-review") {
		t.Fatal("initial access denied")
	}
	if err := os.Rename(filepath.Join(repo, ".git"), filepath.Join(repo, "old")); err != nil {
		t.Fatal(err)
	}
	second := grantFixture(t, cfg, repo, false)
	if first == second || !cfg.ForReview(second).AIAllowed(repo, meta, false) {
		t.Fatal("expected a new, authorized clone")
	}
	if open.WithGuidePolicy(repo, meta, false).Enabled("ai-review") || cfg.ForReview("").AIAllowed(repo, meta, false) {
		t.Fatal("an existing review inherited a replacement clone's grant")
	}
	snapshot := t.TempDir()
	info := filepath.Join(snapshot, ".git", "objects", "info")
	if err := os.MkdirAll(info, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(info, "alternates"), []byte(filepath.Join(repo, ".git", "objects")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	meta = Snapshot{Track: "example", RepositoryID: first}
	if open.AIAllowed(snapshot, meta, false) {
		t.Fatal("redirected Git alternate")
	}
	meta.RepositoryID = second
	if open.AIAllowed(snapshot, meta, false) || !cfg.ForReview(CaptureReviewID(snapshot, meta)).AIAllowed(snapshot, meta, false) {
		t.Fatal("expected only the reopened review to use the new source")
	}
}

func TestPrivacyGitConfigOverrides(t *testing.T) {
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "credential.helper")
	if overriddenRepository() {
		t.Fatal("credential settings should not change repository identity")
	}
	t.Setenv("GIT_CONFIG_KEY_0", "core.worktree")
	if !overriddenRepository() {
		t.Fatal("injected worktree override")
	}
}
