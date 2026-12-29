// Package plugins bundles the opt-in Crit Team catalog for standalone installs.
package plugins

import (
	"context"
	"embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Help is served as read-only documentation by the local Inbox.
//
//go:embed CATALOG.md AUTHORING.md
var Help embed.FS

// Keep this allowlist explicit. Local plugins are opt-in, even in a developer build.
//
//go:embed manage.py runner.py extensions.json upgrade.py migration.py transaction.py revisions.json
//go:embed review-priority/plugin.json review-priority/plugin.py
//go:embed review-followup/plugin.json review-followup/plugin.py
//go:embed review-preloader/plugin.json review-preloader/plugin.py
//go:embed review-estimator/plugin.json review-estimator/plugin.py
//go:embed review-analytics/plugin.json review-analytics/plugin.py review-analytics/plugin.js
//go:embed review-delivery/plugin.json review-delivery/plugin.py review-delivery/plugin.js
//go:embed agent-workflow/plugin.json agent-workflow/plugin.py
//go:embed review-sequence/plugin.json review-sequence/plugin.js
//go:embed review-shortcuts/plugin.json review-shortcuts/plugin.js
//go:embed guided-review/plugin.json guided-review/plugin.py
//go:embed incremental-review/plugin.json incremental-review/plugin.py
//go:embed review-history/plugin.json review-history/plugin.py
//go:embed auto-review/plugin.json auto-review/plugin.py
//go:embed review-editor/plugin.json review-editor/plugin.js
//go:embed ai-review/plugin.json ai-review/plugin.py
//go:embed visual-diff/plugin.json visual-diff/plugin.py
//go:embed documents/plugin.json documents/plugin.py
//go:embed file-guide/plugin.json file-guide/plugin.py
//go:embed finish-board/plugin.json finish-board/plugin.py
//go:embed github/plugin.json github/plugin.py
//go:embed gitlab/plugin.json gitlab/plugin.py
//go:embed inbox/plugin.json inbox/index.html inbox/inbox.css inbox/inbox.js inbox/theme.js
//go:embed reactions/plugin.json reactions/reactions.js reactions/defaults.json
//go:embed sound/plugin.json sound/plugin.py sound/browser.js
var catalog embed.FS

// Run uses an isolated Python interpreter. Never discover an executable
// manager in the repository under review. Enabled plugins live in user config.
func Run(args []string) error {
	return runPython(context.Background(), args, nil)
}

// Upgrade runs the migration code embedded in this release, never a module
// discovered in the repository under review.
func Upgrade(ctx context.Context, command, version string, args []string, skill []byte) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return runPython(ctx, append([]string{exe, version, command}, args...), skill)
}

func runPython(ctx context.Context, args []string, skill []byte) error {
	python, err := exec.LookPath("python3")
	if err != nil {
		return fmt.Errorf("install Python 3.9+ to manage plugins")
	}
	dir, err := os.MkdirTemp("", "crit-catalog-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.CopyFS(dir, catalog); err != nil {
		return err
	}
	entry := "manage"
	if skill != nil {
		entry = "upgrade"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), skill, 0600); err != nil {
			return err
		}
	}
	const launch = "import runpy,sys; sys.path.insert(0,sys.argv.pop(1)); runpy.run_module(sys.argv.pop(1),run_name='__main__')"
	cmd := exec.CommandContext(ctx, python, append([]string{"-I", "-B", "-X", "utf8", "-c", launch, dir, entry}, args...)...)
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 4 * time.Second
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
