package plugins

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

// Permissions describes expected access. It does not grant, enforce, or verify
// what a plugin does. Unknown access is represented by Declared == false.
type Permissions struct {
	Declared bool
	Origin   string
	Access   []string
}

var permissionLabels = func() map[string]string {
	var labels map[string]string
	data, err := catalog.ReadFile("permission-labels.json")
	if err != nil || json.Unmarshal(data, &labels) != nil || len(labels) == 0 {
		panic("invalid embedded permission categories")
	}
	return labels
}()

var (
	permissionPluginName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	permissionRevision   = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// PermissionLabel returns the display label for a known access category.
func PermissionLabel(category string) string {
	return permissionLabels[category]
}

func declaration(origin string, access []string) Permissions {
	result := Permissions{Origin: origin}
	seen := make(map[string]bool)
	for _, category := range access {
		if PermissionLabel(category) == "" || seen[category] {
			return result
		}
		seen[category] = true
	}
	if len(access) > 0 {
		result.Declared, result.Access = true, access
	}
	return result
}

// BundledPermissions reads metadata embedded with this version of Crit.
func BundledPermissions(name string) Permissions {
	if !permissionPluginName.MatchString(name) {
		return Permissions{Origin: "unknown"}
	}
	data, err := catalog.ReadFile(name + "/permissions.json")
	var access []string
	if err != nil || json.Unmarshal(data, &access) != nil {
		return Permissions{Origin: "unknown"}
	}
	return declaration("bundled", access)
}

// ConfiguredCommandPermissions finds the declaration for an installed catalog
// command. Callers should use an unknown result for manually selected programs.
func ConfiguredCommandPermissions(root, name string, args []string) Permissions {
	if !permissionPluginName.MatchString(name) || len(args) < 5 ||
		!slices.Equal(args[:3], []string{"-I", "-X", "utf8"}) {
		return Permissions{Origin: "unknown"}
	}
	folder := filepath.Join(root, "catalog", name)
	revision := filepath.Base(filepath.Dir(args[3]))
	if args[3] != filepath.Join(folder, revision, "runner.py") || args[4] != filepath.Join(folder, "data") {
		return Permissions{Origin: "unknown"}
	}
	files := map[string]string{"runner.py": "runner.py", "plugin.py": name + "/plugin.py"}
	if name == "forgejo" || name == "review-delivery" {
		if _, err := fs.Stat(catalog, "forgejo/api.py"); err == nil {
			files["forgejo_api.py"] = "forgejo/api.py"
		}
	}
	return configuredPermissions(root, name, revision, files)
}

// ConfiguredUIPermissions resolves the selected UI package. An empty revision
// selects the UI provided by the current binary.
func ConfiguredUIPermissions(root, name, revision string) Permissions {
	if revision == "" {
		return BundledPermissions(name)
	}
	files := make(map[string]string)
	for _, file := range uiFiles[name] {
		files[file] = name + "/" + file
	}
	return configuredPermissions(root, name, revision, files)
}

func configuredPermissions(root, name, revision string, files map[string]string) Permissions {
	unknown := Permissions{Origin: "unknown"}
	if !permissionPluginName.MatchString(name) || !permissionRevision.MatchString(revision) || len(files) == 0 {
		return unknown
	}
	base := filepath.Join(root, "catalog")
	plugin := filepath.Join(base, name)
	dir := filepath.Join(plugin, revision)
	for _, path := range []string{base, plugin, dir} {
		if info, err := os.Lstat(path); err != nil || !info.IsDir() {
			return unknown
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "local.json")); !os.IsNotExist(err) {
		if name == "review-delivery" && files["forgejo_api.py"] != "" {
			// Older local delivery plugins have only a runner and a handler.
			// Never relax the byte checks for a bundled package.
			if _, e := os.Lstat(filepath.Join(dir, "forgejo_api.py")); os.IsNotExist(e) {
				if code, e := permissionFile(dir, "plugin.py", 2<<20); e == nil && !bytes.Contains(code, []byte("forgejo_api.py")) {
					delete(files, "forgejo_api.py")
				}
			}
		}
		return localPermissions(dir, files)
	}
	for installed, bundled := range files {
		actual, err := permissionFile(dir, installed, 2<<20)
		expected, embedErr := catalog.ReadFile(bundled)
		if err != nil || embedErr != nil || !bytes.Equal(actual, expected) {
			return unknown
		}
	}
	return BundledPermissions(name)
}

func localPermissions(dir string, files map[string]string) Permissions {
	unknown := Permissions{Origin: "local"}
	var snapshot struct {
		Access []string          `json:"access"`
		Files  map[string]string `json:"files"`
	}
	if _, err := permissionFile(dir, "local.json", 4096); err != nil {
		return unknown
	}
	data, err := permissionFile(dir, "permissions.json", 4096)
	if err != nil || json.Unmarshal(data, &snapshot) != nil || len(files) != len(snapshot.Files) {
		return unknown
	}
	for file := range files {
		content, err := permissionFile(dir, file, 2<<20)
		hash := sha256.Sum256(content)
		if err != nil || snapshot.Files[file] != hex.EncodeToString(hash[:]) {
			return unknown
		}
	}
	return declaration("local", snapshot.Access)
}

func permissionFile(dir, filename string, limit int64) ([]byte, error) {
	path := filepath.Join(dir, filename)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, os.ErrInvalid
	}
	return os.ReadFile(path)
}
