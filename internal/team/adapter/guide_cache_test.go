package adapter

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/story"
	"github.com/tomasz-tomczyk/crit/internal/team"
)

func TestPreparedGuideIntegrityAndAge(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".git", preparedFile)
	scope, req := guideFixture()
	_, ids, _ := story.FromScope(scope)
	guide := basicGuide(req, ids)
	if err := writePreparedGuide(dir, "current", guide); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatalf("expected private record: %v %v", info, err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	check := func(key string, want bool) {
		t.Helper()
		if _, hit := readPreparedGuide(dir, key); hit != want {
			t.Fatalf("cache hit = %v, want %v", hit, want)
		}
	}
	check("current", true)
	check("other", false)
	check("", false)
	for _, delta := range []time.Duration{-24 * time.Hour, -8 * 24 * time.Hour, time.Hour} {
		stamp := time.Now().Add(delta)
		if err = os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		check("current", delta == -24*time.Hour)
	}
	// A syntactically valid edit must not survive validation.
	if err = os.WriteFile(path, bytes.Replace(original, []byte("Review changes"), []byte("Other changes"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	check("current", false)
	// Copying a stale file gives it a new mtime. Also check the saved time.
	var old preparedGuide
	if err = json.Unmarshal(original, &old); err != nil {
		t.Fatal(err)
	}
	old.Saved = time.Now().Add(-8 * 24 * time.Hour)
	old.Checksum = old.checksum()
	data, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	check("current", false)
	if err = os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path+".saved", original, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(path+".saved", path); err != nil {
		t.Skip(err)
	}
	check("current", false)
}

func TestPreparedGuideRequiresCurrentProviderAndDiscussion(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("requires Python")
	}
	scope, req := guideFixture()
	input, _, _ := story.FromScope(scope)
	dir := t.TempDir()
	provider := filepath.Join(dir, "provider")
	runner := filepath.Join(dir, "runner.py")
	for _, path := range []string{runner, filepath.Join(dir, "plugin.py"), provider} {
		if err = os.WriteFile(path, []byte("version 1"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := Config{root: dir, Extensions: map[string]bool{"review-preloader": true, "ai-review": true},
		Plugins: map[string]Command{"ai-review": {Program: python, Args: []string{"-I", "-X", "utf8", runner, dir, provider}, Operations: []string{"guide.transform"}}}}
	meta := Snapshot{Track: "one", Plugin: "sample", SourceID: "change", Head: req.Head, SourceBase: req.Base}
	key := func() string { return cfg.preparedGuideKey(dir, meta, input, req) }
	first := key()
	if first == "" {
		t.Fatal("missing initial profile")
	}
	if err := os.WriteFile(filepath.Join(dir, "privacy.json"), []byte(`{"version":1,"ai":"selected","repositories":{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa":"background"},"isolate":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if key() != first {
		t.Fatal("unrelated clone invalidated the prepared guide")
	}
	cfg.Sound = "off"
	cfg.Priorities = map[string]int{"demo": 3}
	if key() != first {
		t.Fatal("display preferences forced a new analysis")
	}
	cfg.Extensions["auto-review"] = true
	cfg.Extensions["guided-review"] = false
	cfg.Plugins["auto-review"] = cfg.Plugins["ai-review"]
	if auto := key(); auto == "" || auto == first {
		t.Fatal("auto-review needs an independent profile")
	}
	cfg.Extensions["visual-diff"] = true
	if key() != "" {
		t.Fatal("ignored missing visual provider for auto-review")
	}
	delete(cfg.Extensions, "auto-review")
	delete(cfg.Extensions, "guided-review")
	delete(cfg.Extensions, "visual-diff")
	if key() != first {
		t.Fatal("disabled provider changed profile")
	}
	meta.Discussions = []team.Discussion{{Notice: "Unavailable"}}
	if key() != "" {
		t.Fatal("unavailable discussions were cacheable")
	}
	meta.Discussions = nil
	info, err := os.Stat(provider)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(provider, []byte("version 2"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(provider, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if second := key(); second == "" || second == first {
		t.Fatal("same-size provider update did not invalidate the guide")
	}
	if err = os.Remove(provider); err != nil {
		t.Fatal(err)
	}
	if key() != "" {
		t.Fatal("accepted missing provider")
	}
}

func TestPreloadPoolForgetsWithdrawnAssignments(t *testing.T) {
	card := team.Card{Plugin: "sample", ID: "change", State: "assigned"}
	key := revisionKey(card, "profile")
	pool := preloadPool{jobs: map[preloadKey]preparation{key: {status: "restored", expires: time.Now().Add(time.Minute)}}}
	pool.read(&team.Listing{}, "profile")
	listing := team.Listing{Polled: []string{"sample"}, Reviews: []team.Card{card}}
	pool.read(&listing, "updated provider")
	if listing.Reviews[0].Preparation != "" {
		t.Fatal("new profile inherited the old status")
	}
	pool.jobs[key] = preparation{status: "restored", expires: time.Now().Add(time.Minute)}
	pool.read(&listing, "profile")
	if listing.Reviews[0].Preparation != "restored" {
		t.Fatal("failed poll discarded a job")
	}
	pool.read(&team.Listing{Polled: listing.Polled}, "profile")
	listing.Reviews[0] = card
	pool.read(&listing, "profile")
	if listing.Reviews[0].Preparation != "" {
		t.Fatal("returned assignment skipped verification")
	}
}

func TestReassignmentIgnoresEarlierCompletion(t *testing.T) {
	card := team.Card{Plugin: "sample", ID: "change", State: "assigned"}
	key := revisionKey(card, "profile")
	first := preparation{status: "preparing", expires: time.Now().Add(time.Minute)}
	second := preparation{status: "preparing", expires: first.expires.Add(time.Second)}
	pool := preloadPool{jobs: map[preloadKey]preparation{key: first}, running: 1}
	list := team.Listing{Polled: []string{card.Plugin}}
	pool.read(&list, "profile")
	if _, ok := pool.jobs[key]; ok {
		t.Fatal("withdrawn assignment retained")
	}
	// Schedule the same revision again before the first worker finishes.
	list.Reviews = []team.Card{card}
	pool.jobs[key] = second
	pool.running++
	pool.complete(key, first, preparation{status: "ready", expires: first.expires})
	pool.read(&list, "profile")
	if pool.running != 1 || list.Reviews[0].Preparation != "preparing" {
		t.Fatal("previous worker replaced the current assignment")
	}
	pool.complete(key, second, preparation{status: "restored", expires: second.expires})
	pool.read(&list, "profile")
	if pool.running != 0 || list.Reviews[0].Preparation != "restored" {
		t.Fatal("new worker lost its assignment")
	}
}
