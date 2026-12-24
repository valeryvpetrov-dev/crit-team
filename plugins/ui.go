package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// Only the two trusted UI packages may supply browser code. Never serve a
// directory from the profile, or discover assets in the reviewed checkout.
var uiFiles = map[string][]string{
	"inbox":     {"inbox.css", "inbox.js", "index.html", "theme.js"},
	"reactions": {"defaults.json", "reactions.js"},
}

// UI loads the shipped version when no selection has been made, preserving
// standalone installs. An explicit installation pins the exact bytes reviewed.
func UI(root, name, revision string) (map[string][]byte, error) {
	files, ok := uiFiles[name]
	if !ok || revision == "off" {
		return nil, fmt.Errorf("%s is disabled. Run crit-team plugins enable %s", name, name)
	}
	if revision != "" {
		if _, err := hex.DecodeString(revision); err != nil || len(revision) != 64 {
			return nil, fmt.Errorf("invalid %s revision", name)
		}
	}
	assets := make(map[string][]byte)
	digest := sha256.New()
	for _, file := range files {
		var data []byte
		var err error
		if revision == "" {
			data, err = catalog.ReadFile(name + "/" + file)
		} else {
			path := filepath.Join(root, "catalog", name, revision, file)
			info, statErr := os.Lstat(path)
			if statErr != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 {
				return nil, fmt.Errorf("check %s or run crit-team plugins enable %s", file, name)
			}
			data, err = os.ReadFile(path)
		}
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(digest, "%s:%d:", file, len(data))
		digest.Write(data)
		assets[file] = data
	}
	if revision != "" && hex.EncodeToString(digest.Sum(nil)) != revision {
		return nil, fmt.Errorf("%s files changed. Check and enable the plugin again", name)
	}
	return assets, nil
}

func BrowserSound() []byte {
	data, _ := catalog.ReadFile("sound/browser.js")
	return data
}
