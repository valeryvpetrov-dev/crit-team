package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBundledPermissionDeclarations(t *testing.T) {
	manifests, err := fs.Glob(catalog, "*/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, manifest := range manifests {
		name := strings.Split(manifest, "/")[0]
		p := BundledPermissions(name)
		if !p.Declared || p.Origin != "bundled" {
			t.Errorf("%s: expected bundled declaration, got %#v", name, p)
		}
	}
	p := BundledPermissions("../file-guide")
	if p.Declared || p.Origin != "unknown" {
		t.Fatalf("unexpected declaration for invalid ID: %#v", p)
	}
}

func TestConfiguredCommandPermissions(t *testing.T) {
	root := t.TempDir()
	name := "file-guide"
	dir := filepath.Join(root, "catalog", name, strings.Repeat("a", 64))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	args := []string{"-I", "-X", "utf8", filepath.Join(dir, "runner.py"), filepath.Join(filepath.Dir(dir), "data")}
	files := map[string]string{"runner.py": "runner.py", "plugin.py": name + "/plugin.py"}
	pins := make(map[string]string)
	for filename, embedded := range files {
		code, err := catalog.ReadFile(embedded)
		if err != nil {
			t.Fatal(err)
		}
		writePermissionFixture(t, dir, filename, code)
		hash := sha256.Sum256(code)
		pins[filename] = hex.EncodeToString(hash[:])
	}
	if p := ConfiguredCommandPermissions(root, name, args); !p.Declared || p.Origin != "bundled" {
		t.Fatalf("matching legacy catalog code should report bundled access: %#v", p)
	}
	writePermissionFixture(t, dir, "local.json", []byte(`{"protocol":1}`))
	if p := ConfiguredCommandPermissions(root, name, args); p.Declared || p.Origin != "local" {
		t.Fatalf("old local copies must show unknown access: %#v", p)
	}

	snapshot, err := json.Marshal(map[string]any{"access": []string{"configured_files"}, "files": pins})
	if err != nil {
		t.Fatal(err)
	}
	writePermissionFixture(t, dir, "permissions.json", snapshot)
	if p := ConfiguredCommandPermissions(root, name, args); !p.Declared || p.Origin != "local" ||
		len(p.Access) != 1 || p.Access[0] != "configured_files" {
		t.Fatalf("expected the installed declaration in place of the catalog declaration: %#v", p)
	}
	writePermissionFixture(t, dir, "plugin.py", []byte("# modified"))
	if p := ConfiguredCommandPermissions(root, name, args); p.Declared || p.Origin != "local" {
		t.Fatalf("changed code must invalidate the declaration: %#v", p)
	}
	args[3] = "/example/external.py"
	if p := ConfiguredCommandPermissions(root, name, args); p.Declared || p.Origin != "unknown" {
		t.Fatalf("manual commands must have unknown access: %#v", p)
	}
}

func TestConfiguredUIPermissions(t *testing.T) {
	root := t.TempDir()
	name := "reactions"
	if p := ConfiguredUIPermissions(root, name, ""); !p.Declared || p.Origin != "bundled" {
		t.Fatalf("expected bundled declaration: %#v", p)
	}
	if p := ConfiguredUIPermissions(root, name, "off"); p.Declared {
		t.Fatalf("disabled interface should have no declaration: %#v", p)
	}
	revision := strings.Repeat("b", 64)
	dir := filepath.Join(root, "catalog", name, revision)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	writePermissionFixture(t, dir, "local.json", []byte(`{"protocol":1}`))
	if p := ConfiguredUIPermissions(root, name, revision); p.Declared || p.Origin != "local" {
		t.Fatalf("an undeclared local copy must not inherit the bundled declaration: %#v", p)
	}
}

func writePermissionFixture(t *testing.T, dir, filename string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, filename), data, 0600); err != nil {
		t.Fatal(err)
	}
}
