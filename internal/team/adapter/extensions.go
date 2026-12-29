package adapter

import (
	"github.com/tomasz-tomczyk/crit/plugins"
	"os/exec"
	"path/filepath"
	"slices"
)

// Enabled observes explicit opt-outs even when this version bundles a default.
func (c Config) Enabled(name string) bool {
	spec, ok := plugins.Lookup(name)
	if !ok || c.Minimal {
		return false
	}
	if enabled, ok := c.Extensions[name]; ok {
		return enabled
	}
	return spec.Default
}

func (c Config) Extension(name string) (Command, bool) {
	if !c.Enabled(name) {
		return Command{}, false
	}
	spec, _ := plugins.Lookup(name)
	if c.Extensions[name] {
		cmd, ok := c.Plugins[name]
		if !ok || cmd.validate() != nil || !sameOperations(cmd.Operations, spec.Operations) {
			return Command{}, false
		}
		return cmd, true
	}
	python, err := exec.LookPath("python3")
	if !spec.Default || err != nil || !filepath.IsAbs(python) {
		return Command{}, false
	}
	return Command{policyRoot: c.root, policyName: name, Program: python, bundled: name, state: filepath.Join(c.root, "catalog", name, "data"), Operations: spec.Operations}, true
}

func sameOperations(a, b []string) bool {
	return len(a) == len(b) && !slices.ContainsFunc(b, func(op string) bool { return !slices.Contains(a, op) })
}
