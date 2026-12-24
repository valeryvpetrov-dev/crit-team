package adapter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
)

// ResolveRange pins names once. Use the fork point rather than showing changes
// that only landed on the target branch. No checkout or network access.
func ResolveRange(ctx context.Context, repo, base, head, since string) (team.Target, error) {
	var target team.Target
	root, err := git(ctx, repo, "rev-parse", "--show-toplevel")
	if err != nil || !filepath.IsAbs(root) {
		return target, errors.New("run inside a Git working tree or pass --repo PATH")
	}
	resolve := func(ref string) (string, error) {
		if ref == "" || strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, "\r\n\x00") {
			return "", errors.New("expected a Git revision")
		}
		id, err := git(ctx, root, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
		if err != nil || !team.ValidCommit(id) {
			return "", fmt.Errorf("cannot resolve %q to a local commit. Check the name or fetch the branch first", ref)
		}
		return id, nil
	}
	if head == "" {
		head = "HEAD"
	}
	target.Head, err = resolve(head)
	if err != nil {
		return target, err
	}
	var baseID string
	if base == "" {
		baseID, err = resolve(target.Head + "^")
		if err != nil {
			return target, errors.New("no parent for the latest commit. Try crit-team review or fetch more history")
		}
		target.Label = "Latest commit · " + target.Head[:8]
	} else {
		baseID, err = resolve(base)
		if err != nil {
			return target, err
		}
		label := head
		if head == "HEAD" {
			if branch, err := git(ctx, root, "symbolic-ref", "--short", "HEAD"); err == nil {
				label = branch
			}
		}
		target.Label = label + " → " + base
	}
	target.Repository = root
	target.Base, err = git(ctx, root, "merge-base", baseID, target.Head)
	if err != nil || !team.ValidCommit(target.Base) {
		return target, errors.New("no common ancestor. Check both revisions and fetch missing history")
	}
	if target.Base == target.Head {
		return target, errors.New("this branch has no new commits against the selected base. Use crit-team review for local edits")
	}
	if since != "" {
		target.Previous, err = resolve(since)
		if err != nil {
			return target, err
		}
		if target.Previous == target.Head {
			return target, errors.New("the previous revision is already the current head")
		}
		target.PreviousBase, err = git(ctx, root, "merge-base", baseID, target.Previous)
		if err != nil || !team.ValidCommit(target.PreviousBase) || target.PreviousBase == target.Previous {
			return target, errors.New("cannot infer the previous range. Use team open with explicit --previous-base and --previous")
		}
		target.Label += " · since " + target.Previous[:8]
	}
	return target, nil
}

// Demo builds a synthetic repository in Team state. The snapshot uses its
// objects as alternates, so keep them across daemon restarts.
func Demo(ctx context.Context, home string) (team.Target, error) {
	var target team.Target
	dir := filepath.Join(userdirs.StateDir(home), "team-demo-v1")
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if err := createDemo(ctx, dir); err != nil {
			return target, err
		}
	}
	target, err := ResolveRange(ctx, dir, "", "", "")
	target.Project = "Library"
	target.Label = "Extend Sunday opening hours"
	return target, err
}

func createDemo(ctx context.Context, dir string) error {
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".demo-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if _, err := git(ctx, tmp, "init", "-q", "--template=", "-b", "main"); err != nil {
		return errors.New("the demo needs Git 2.31 or newer on PATH")
	}
	for i, closeAt := range []int{14, 16} {
		files := map[string]string{
			"hours.py":      fmt.Sprintf("def open_sunday(hour):\n    return 10 <= hour < %d\n", closeAt),
			"test_hours.py": fmt.Sprintf("from hours import open_sunday\n\n\ndef test_sunday():\n    assert open_sunday(10)\n    assert open_sunday(%d)\n    assert not open_sunday(%d)\n", closeAt-1, closeAt),
			"README.md":     fmt.Sprintf("# Library hours\n\nSunday hours are 10:00 to %d:00.\n", closeAt),
		}
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(tmp, name), []byte(content), 0o600); err != nil {
				return err
			}
		}
		if _, err := git(ctx, tmp, "add", "--all"); err != nil {
			return err
		}
		if _, err := git(ctx, tmp, "commit", "-q", "-m", []string{"Add Sunday schedule", "Extend Sunday opening hours"}[i]); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, dir); err != nil {
		if _, statErr := os.Stat(dir); statErr != nil {
			return err
		}
	}
	return nil
}
