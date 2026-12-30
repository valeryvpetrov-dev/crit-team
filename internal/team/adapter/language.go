package adapter

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/tomasz-tomczyk/crit/internal/config"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
)

// Protected snapshots have distinct origins. Keep this single preference in
// the user's profile, independent of the checkout and plugin configuration.
func languagePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	dir := userdirs.PluginDir(home)
	if dir == "" {
		dir = userdirs.LegacyDir(home)
	}
	return filepath.Join(dir, "ui-language")
}

func LanguagePage(page []byte) []byte {
	lang := "en"
	path := languagePath()
	if st, err := os.Lstat(path); err == nil && st.Mode().IsRegular() && st.Size() == 2 {
		if data, err := os.ReadFile(path); err == nil && string(data) == "ru" {
			lang = "ru"
		}
	}
	return bytes.Replace(page, []byte(`<html lang="en">`), []byte(`<html lang="`+lang+`" data-crit-language="`+lang+`">`), 1)
}

// The two callers enforce the same access checks as for other Team writes.
func SaveLanguage(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64))
	var value string
	if err != nil || r.Header.Get("Content-Type") != "application/json" ||
		json.Unmarshal(raw, &value) != nil || (value != "ru" && value != "en") {
		http.Error(w, "Unsupported language", http.StatusBadRequest)
		return
	}
	path := languagePath()
	if path == "" || config.AtomicWriteFile(path, []byte(value), 0600) != nil {
		http.Error(w, "Could not save language", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
