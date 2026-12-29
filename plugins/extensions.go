package plugins

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

type Definition struct {
	Operations []string `json:"operations"`
	Default    bool     `json:"default"`
	Browser    bool     `json:"browser"`
}

var definitions = func() map[string]Definition {
	var registry map[string]Definition
	data, err := catalog.ReadFile("extensions.json")
	if err != nil || json.Unmarshal(data, &registry) != nil {
		panic("invalid embedded extension registry")
	}
	for name, spec := range registry {
		if spec.Browser {
			uiFiles[name] = []string{"plugin.js"}
		}
	}
	return registry
}()

func Lookup(name string) (Definition, bool) {
	spec, ok := definitions[name]
	return spec, ok
}
func ValidOperation(op string) bool {
	for _, spec := range definitions {
		if slices.Contains(spec.Operations, op) {
			return true
		}
	}
	return false
}

// Materialize only the requested bundled provider, never code from the checkout.
func Materialize(name, dir string) error {
	spec, ok := Lookup(name)
	if !ok || !spec.Default {
		return fmt.Errorf("unknown bundled provider")
	}
	for path, file := range map[string]string{"runner.py": "runner.py", name + "/plugin.py": "plugin.py"} {
		data, err := catalog.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, file), data, 0600); err != nil {
			return err
		}
	}
	return nil
}

// ExtensionNames lists registered capabilities, including bundled defaults.
func ExtensionNames() []string {
	names := make([]string, 0, len(definitions))
	for name := range definitions {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
