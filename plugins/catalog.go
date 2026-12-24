// Package plugins bundles the opt-in Crit Team catalog for standalone installs.
package plugins

import (
	"embed"
	"fmt"
	"os"
	"os/exec"
)

//go:embed manage.py runner.py */plugin.json */plugin.py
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
