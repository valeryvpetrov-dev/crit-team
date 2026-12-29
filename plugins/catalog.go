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
//go:embed CATALOG.md AUTHORING.md ISOLATION.md forgejo/README.md
var Help embed.FS

// Keep this allowlist explicit. Local plugins are opt-in, even in a developer build.
//
//go:embed manage.py runner.py extensions.json upgrade.py migration.py transaction.py revisions.json
//go:embed review-priority/plugin.json review-priority/plugin.py review-priority/permissions.json
//go:embed review-followup/plugin.json review-followup/plugin.py review-followup/permissions.json
//go:embed review-preloader/plugin.json review-preloader/plugin.py review-preloader/permissions.json
//go:embed review-estimator/plugin.json review-estimator/plugin.py review-estimator/permissions.json
//go:embed review-analytics/plugin.json review-analytics/plugin.py review-analytics/plugin.js review-analytics/permissions.json
//go:embed review-delivery/plugin.json review-delivery/plugin.py review-delivery/plugin.js review-delivery/permissions.json
//go:embed agent-workflow/plugin.json agent-workflow/plugin.py agent-workflow/permissions.json
//go:embed review-sequence/plugin.json review-sequence/plugin.js review-sequence/permissions.json
//go:embed review-shortcuts/plugin.json review-shortcuts/plugin.js review-shortcuts/permissions.json
//go:embed guided-review/plugin.json guided-review/plugin.py guided-review/permissions.json
//go:embed incremental-review/plugin.json incremental-review/plugin.py incremental-review/permissions.json
//go:embed review-history/plugin.json review-history/plugin.py review-history/permissions.json
//go:embed auto-review/plugin.json auto-review/plugin.py auto-review/permissions.json
//go:embed review-editor/plugin.json review-editor/plugin.js review-editor/permissions.json
//go:embed ai-review/plugin.json ai-review/plugin.py ai-review/permissions.json
//go:embed visual-diff/plugin.json visual-diff/plugin.py visual-diff/permissions.json
//go:embed documents/plugin.json documents/plugin.py documents/permissions.json
//go:embed file-guide/plugin.json file-guide/plugin.py file-guide/permissions.json
//go:embed finish-board/plugin.json finish-board/plugin.py finish-board/permissions.json
//go:embed github/plugin.json github/plugin.py github/permissions.json
//go:embed gitlab/plugin.json gitlab/plugin.py gitlab/permissions.json
//go:embed inbox/plugin.json inbox/index.html inbox/inbox.css inbox/inbox.js inbox/theme.js inbox/permissions.json
//go:embed reactions/plugin.json reactions/reactions.js reactions/defaults.json reactions/permissions.json
//go:embed sound/plugin.json sound/plugin.py sound/browser.js sound/permissions.json
//go:embed permission-labels.json forgejo/permissions.json
//go:embed forgejo/plugin.json forgejo/plugin.py forgejo/api.py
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
