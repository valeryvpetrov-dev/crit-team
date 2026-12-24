// Package plugins bundles the opt-in Crit Team catalog for standalone installs.
package plugins

import (
	"embed"
	"fmt"
	"os"
	"os/exec"
)

// Help is served as read-only documentation by the local Inbox.
//
//go:embed CATALOG.md AUTHORING.md
var Help embed.FS

// Keep this allowlist explicit. Local plugins are opt-in, even in a developer build.
//
//go:embed manage.py runner.py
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
	cmd := exec.Command(python, append([]string{"-I", "-B", "-X", "utf8", dir + "/manage.py"}, args...)...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
