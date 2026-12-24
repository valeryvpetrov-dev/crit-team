package teamaccess

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestKeyWriteFailureCanBeRetried(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires enforced POSIX write permissions")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, ".team-access")
	if err := os.WriteFile(path, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if key, err := ensureKey(path); key != "" || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("want permission error without a key, got %v", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	key, err := ensureKey(path)
	if err != nil || key == "" {
		t.Fatalf("retry failed: %v", err)
	}
	if again, err := ensureKey(path); err != nil || again != key {
		t.Fatalf("retry did not preserve the complete key: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode is %o", info.Mode().Perm())
	}
}

func TestInboxHandoffForwardsOnlyNavigationHint(t *testing.T) {
	key, err := ensureKey(filepath.Join(t.TempDir(), ".team-access"))
	if err != nil {
		t.Fatal(err)
	}
	address := key.BrowserURL("http://127.0.0.1:8000", "/#story") + "&from-inbox=1&extra=secret"
	rec := httptest.NewRecorder()
	key.Allow(rec, httptest.NewRequest(http.MethodGet, address, nil), 0)
	body := rec.Body.String()
	if !strings.Contains(body, "url=/?from-inbox=1#story") || strings.Contains(body, string(key)) || strings.Contains(body, "secret") {
		t.Fatal("unexpected browser handoff")
	}
}

func TestReviewFirstPageKeepsStrictCookie(t *testing.T) {
	key, err := ensureKey(filepath.Join(t.TempDir(), ".team-access"))
	if err != nil {
		t.Fatal(err)
	}
	for _, view := range []string{"story", "document", "https://example.invalid/"} {
		url := key.BrowserURL("http://127.0.0.1:8000", "/#"+view)
		rec := httptest.NewRecorder()
		if key.Allow(rec, httptest.NewRequest(http.MethodGet, url, nil), 0) {
			t.Fatal("expected handoff page")
		}
		response := rec.Result()
		if response.StatusCode != http.StatusOK || len(response.Cookies()) != 1 || !response.Cookies()[0].HttpOnly ||
			response.Cookies()[0].SameSite != http.SameSiteStrictMode || response.Header.Get("Referrer-Policy") != "no-referrer" {
			t.Fatal("expected a same-origin cookie handoff")
		}
		if strings.Contains(rec.Body.String(), string(key)) || strings.Contains(rec.Body.String(), "example.invalid") {
			t.Fatal("handoff page echoed private or arbitrary input")
		}
	}
}

func TestInboxCookieDoesNotReplaceStandaloneAccess(t *testing.T) {
	key := Key(strings.Repeat("k", 43))
	address := key.BrowserURL("http://127.0.0.1:8000", "/#story") + "&frame=" + strings.Repeat("x", 43)
	req := httptest.NewRequest(http.MethodGet, address, nil)
	req.Header.Set("Sec-Fetch-Dest", "iframe")
	rec := httptest.NewRecorder()
	if key.Allow(rec, req, 38002) {
		t.Fatal("handoff must not serve a review")
	}
	resp := rec.Result()
	cookies := resp.Cookies()
	if len(cookies) != 1 || cookies[0].Name != embeddedCookie || !cookies[0].Secure || !cookies[0].HttpOnly || !cookies[0].Partitioned || cookies[0].SameSite != http.SameSiteNoneMode {
		t.Fatal("expected a separate partitioned cookie")
	}
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "frame-ancestors http://127.0.0.1:38002;") || strings.Contains(rec.Body.String(), string(key)) {
		t.Fatal("invalid viewer handoff")
	}
	for _, site := range []string{"same-origin", "cross-site", "none", ""} {
		r := httptest.NewRequest(http.MethodGet, "http://"+key.Host()+":8000/api/session", nil)
		r.Header.Set("Sec-Fetch-Site", site)
		r.AddCookie(cookies[0])
		if key.Allow(httptest.NewRecorder(), r, 0) != (site == "same-origin") {
			t.Errorf("unexpected access from %q", site)
		}
	}
}
