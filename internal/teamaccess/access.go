// Package teamaccess restricts snapshots opened from the Team Inbox to their
// local owner. Ordinary Crit sessions keep their stock loopback behavior.
package teamaccess

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tomasz-tomczyk/crit/internal/config"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
)

const cookieName = "crit_team_review"
const embeddedCookie = "__Host-crit_team_frame"
const SnapshotFilename = ".team-snapshot.json"

// ErrIncompleteKey identifies a missing or incomplete key in a protected snapshot.
var ErrIncompleteKey = errors.New("incomplete Team review access key")

type Key string

func Find(home, cwd string) Key {
	key, _ := Lookup(home, cwd)
	return key
}

func snapshotDir(home, cwd string) string {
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
	return cwd
}

func readKey(path string) (Key, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("Team review access key is not a regular file")
	}
	if info.Size() != 43 {
		return "", ErrIncompleteKey
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(string(raw))
	if err != nil || len(decoded) != 32 {
		return "", ErrIncompleteKey
	}
	return Key(raw), nil
}

// Lookup distinguishes an ordinary review from a protected snapshot without
// a usable key. A daemon can only serve the former without authentication.
func Lookup(home, cwd string) (Key, error) {
	dir := snapshotDir(home, cwd)
	if dir == "" {
		return "", nil
	}
	key, err := readKey(filepath.Join(dir, ".team-access"))
	if !errors.Is(err, os.ErrNotExist) {
		return key, err
	}
	manifest, err := os.Open(filepath.Join(dir, SnapshotFilename))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer manifest.Close()
	var snapshot struct {
		Protected bool   `json:"protected"`
		Plugin    string `json:"plugin"`
		SourceID  string `json:"source_id"`
	}
	if err := json.NewDecoder(manifest).Decode(&snapshot); err != nil {
		return "", err
	}
	// Older Inbox snapshots used the source identity to distinguish assignments.
	if snapshot.Protected || (snapshot.Plugin != "" && snapshot.SourceID != "") {
		return "", ErrIncompleteKey
	}
	return "", nil
}

// Ensure is called while the Team snapshot creation lock is held.
func Ensure(home, cwd string) (Key, error) {
	dir := snapshotDir(home, cwd)
	if dir == "" {
		return "", errors.New("Team review snapshot is unavailable")
	}
	return ensureKey(filepath.Join(dir, ".team-access"))
}

func ensureKey(path string) (Key, error) {
	key, err := readKey(path)
	if err == nil {
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, ErrIncompleteKey) {
		return "", err
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	key = Key(base64.RawURLEncoding.EncodeToString(random[:]))
	if err := config.AtomicWriteFile(path, []byte(key), 0o600); err != nil {
		return "", fmt.Errorf("saving Team review access key: %w", err)
	}
	return key, nil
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
func (key Key) Allow(w http.ResponseWriter, r *http.Request, framePort int) bool {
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
		// The embedded view uses a separate, partitioned browser session.
		// Keep the standalone Strict cookie and its exchange unchanged.
		ancestors := "'none'"
		if framePort > 0 && r.Header.Get("Sec-Fetch-Dest") == "iframe" {
			ancestors = "http://127.0.0.1:" + strconv.Itoa(framePort)
			http.SetCookie(w, &http.Cookie{Name: embeddedCookie, Value: string(key), Path: "/", HttpOnly: true, Secure: true, Partitioned: true, SameSite: http.SameSiteNoneMode})
			view = "?frame=" + url.QueryEscape(r.URL.Query().Get("frame")) + view
		} else {
			http.SetCookie(w, &http.Cookie{Name: cookieName, Value: string(key), Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		}
		// Inbox and the protected snapshot are different sites. A server redirect
		// stays in the cross-site chain, so a Strict cookie would be omitted
		// on the first page load. Commit a minimal same-origin document first.
		// Forward one fixed navigation hint, never a caller-provided return URL.
		if framePort == 0 && r.URL.Query().Get("from-inbox") == "1" {
			view = "?from-inbox=1" + view
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors "+ancestors+"; base-uri 'none'")
		fmt.Fprintf(w, `<!doctype html><meta http-equiv="refresh" content="0;url=/%s"><title>Opening review</title><a href="/%s">Open review</a>`, view, view)
		return false
	}
	if host == key.Host() {
		if framePort > 0 || r.Header.Get("Sec-Fetch-Site") == "same-origin" {
			if cookie, err := r.Cookie(embeddedCookie); err == nil && key.Matches(cookie.Value) {
				return true
			}
		}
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
