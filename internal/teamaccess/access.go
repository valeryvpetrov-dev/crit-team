// Package teamaccess restricts snapshots opened from the Team Inbox to their
// local owner. Ordinary Crit sessions keep their stock loopback behavior.
package teamaccess

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tomasz-tomczyk/crit/internal/userdirs"
)

const cookieName = "crit_team_review"

type Key string

func Find(home, cwd string) Key {
	if !userdirs.IsTeam() || home == "" || cwd == "" {
		return ""
	}
	root, err := filepath.EvalSymlinks(filepath.Join(userdirs.StateDir(home), "team-snapshots"))
	if err != nil {
		return ""
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil || filepath.Dir(cwd) != root {
		return ""
	}
	path := filepath.Join(cwd, ".team-access")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) != 43 {
		return ""
	}
	return Key(raw)
}

// Ensure is called while the Team snapshot creation lock is held.
func Ensure(home, cwd string) (Key, error) {
	if key := Find(home, cwd); key != "" {
		return key, nil
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	key := Key(base64.RawURLEncoding.EncodeToString(random[:]))
	f, err := os.OpenFile(filepath.Join(cwd, ".team-access"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	_, err = io.WriteString(f, string(key))
	return key, errors.Join(err, f.Close())
}

func (key Key) Matches(value string) bool {
	return subtle.ConstantTimeCompare([]byte(key), []byte(value)) == 1
}

func (key Key) Host() string {
	digest := sha256.Sum256([]byte("crit-team-review-origin\x00" + key))
	return "review-" + hex.EncodeToString(digest[:12]) + ".localhost"
}

func (key Key) BrowserURL(base, view string) string {
	address, err := url.Parse(key.BrowserAddress(base, view))
	if err != nil || key == "" {
		return base + view
	}
	address.Fragment = ""
	address.Path = "/team-access"
	address.RawQuery = url.Values{"key": {string(key)}, "view": {strings.TrimPrefix(view, "/#")}}.Encode()
	return address.String()
}

// BrowserAddress relies on the existing browser cookie and contains no key.
// It can be passed to a launcher or printed in an agent log.
func (key Key) BrowserAddress(base, view string) string {
	if key == "" {
		return base + view
	}
	address, err := url.Parse(base)
	if err != nil {
		return base + view
	}
	address.Host = net.JoinHostPort(key.Host(), address.Port())
	return strings.TrimSuffix(address.String(), "/") + view
}

// Allow guards every non-health route of a managed review. The browser
// exchanges its private URL for a host-only cookie on a per-review origin.
func (key Key) Allow(w http.ResponseWriter, r *http.Request) bool {
	if key == "" || (r.Method == http.MethodGet && r.URL.Path == "/api/health") {
		return true
	}
	host, _, _ := net.SplitHostPort(r.Host)
	if r.Method == http.MethodGet && r.URL.Path == "/team-access" && host == key.Host() &&
		key.Matches(r.URL.Query().Get("key")) {
		view := r.URL.Query().Get("view")
		switch view {
		case "story", "document":
			view = "#" + view
		default:
			view = ""
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: string(key), Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, "/"+view, http.StatusSeeOther)
		return false
	}
	if host == key.Host() {
		if cookie, err := r.Cookie(cookieName); err == nil && key.Matches(cookie.Value) {
			return true
		}
	}
	if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") &&
		key.Matches(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) {
		return true
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "Open this review from your authenticated Inbox", http.StatusUnauthorized)
	return false
}

type ownerTransport struct {
	key  Key
	port string
	next http.RoundTripper
}

func (transport ownerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	host := req.URL.Hostname()
	ip := net.ParseIP(host)
	if req.URL.Port() == transport.port && ((ip != nil && ip.IsLoopback()) || host == "localhost") {
		req = req.Clone(req.Context())
		req.Header.Set("Authorization", "Bearer "+string(transport.key))
	}
	return transport.next.RoundTrip(req)
}

func Client(client *http.Client, cwd string, port int) *http.Client {
	home, err := os.UserHomeDir()
	if err != nil {
		return client
	}
	key := Find(home, cwd)
	if key == "" {
		return client
	}
	copy := *client
	next := client.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	copy.Transport = ownerTransport{key: key, port: strconv.Itoa(port), next: next}
	return &copy
}
