package adapter

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLanguagePreference(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	page := func() string { return string(LanguagePage([]byte(`<html lang="en"><p>Sample</p>`))) }
	if !strings.Contains(page(), `data-crit-language="en"`) {
		t.Fatal(page())
	}
	path := languagePath()
	if !strings.HasPrefix(path, dir+string(filepath.Separator)) {
		t.Fatal("expected isolated profile")
	}
	for _, tc := range []struct {
		body, contentType, expected string
		code                        int
	}{
		{`"ru"`, "application/json", "ru", 204},
		{`"de"`, "application/json", "ru", 400},
		{`"en"`, "text/plain", "ru", 400},
		{`"en" "ru"`, "application/json", "ru", 400},
		{`"en"` + strings.Repeat(" ", 61), "application/json", "ru", 400},
		{`"en"` + strings.Repeat(" ", 60), "application/json", "en", 204},
		{`"en"`, "application/json", "en", 204},
	} {
		r := httptest.NewRequest(http.MethodPost, "/api/team/language", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.contentType)
		w := httptest.NewRecorder()
		SaveLanguage(w, r)
		if w.Code != tc.code || !strings.Contains(page(), `data-crit-language="`+tc.expected+`"`) {
			t.Fatal(tc, w.Code, page())
		}
	}
	if err := os.WriteFile(path, []byte(`invalid`), 0600); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page(), `data-crit-language="en"`) {
		t.Fatal(page())
	}
}
