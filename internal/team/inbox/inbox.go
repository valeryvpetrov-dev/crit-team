// Package inbox is the loopback HTTP adapter for the review queue.
package inbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"html"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/team/adapter"
	"github.com/tomasz-tomczyk/crit/plugins"
	webassets "github.com/tomasz-tomczyk/crit/web"
)

func Handler(queue team.Queue, port, refresh int, notifications bool, accessToken string, assets map[string][]byte, updates func(uint64, team.Listing), extensions ...func(context.Context, *team.Listing)) http.Handler {
	origin := "http://127.0.0.1:" + strconv.Itoa(port)
	mux := http.NewServeMux()
	for name, data := range assets {
		path := "/" + name
		if name == "index.html" {
			path = "/{$}"
		}
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			body := data
			if name == "index.html" {
				body = adapter.LanguagePage(body)
			}
			http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(body))
		})
	}
	// Expose only Crit's shared design assets, not the review application.
	for _, name := range []string{"theme.css", "crit-palette.css", "style.css", "crit-team.css", "crit-team-ui.js", "crit-theme-palette.js", "favicon.svg", "markdown-it.min.js", "dompurify.min.js", "crit-team-docs.js"} {
		mux.HandleFunc("GET /"+name, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, webassets.FS, name)
		})
	}
	mux.Handle("GET /pierre/palettes.js", webassets.ServePrecompressed(webassets.FS))
	for _, name := range []string{"CATALOG.md", "AUTHORING.md", "ISOLATION.md", "forgejo/README.md"} {
		mux.HandleFunc("GET /plugins/"+name, func(w http.ResponseWriter, r *http.Request) {
			data, err := plugins.Help.ReadFile(name)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, pluginPage, html.EscapeString(string(data)))
		})
	}
	mux.HandleFunc("POST /api/team/language", adapter.SaveLanguage)
	var sequence atomic.Uint64
	mux.HandleFunc("GET /api/reviews", func(w http.ResponseWriter, r *http.Request) {
		poll := sequence.Add(1)
		data := queue.Listing(r.Context())
		for _, update := range extensions {
			if update != nil {
				update(r.Context(), &data)
			}
		}
		if updates != nil {
			updates(poll, data)
		}
		writeJSON(w, map[string]any{
			"frame_key": queue.FrameKey,
			"update":    data.Update,
			"reviews":   inboxCards(data.Reviews), "analytics": data.Analytics, "errors": data.Errors, "refresh": refresh, "notifications": notifications,
		})
	})
	mux.HandleFunc("POST /api/open", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			http.Error(w, "Expected JSON", http.StatusUnsupportedMediaType)
			return
		}
		var req team.Selection
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid review request", http.StatusBadRequest)
			return
		}
		url, err := queue.Open(r.Context(), req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		writeJSON(w, map[string]string{"url": url})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, actual, err := net.SplitHostPort(r.Host)
		if err != nil || host != "127.0.0.1" || actual != strconv.Itoa(port) {
			http.Error(w, "Invalid Inbox host", http.StatusForbidden)
			return
		}
		site := r.Header.Get("Sec-Fetch-Site")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if supplied := r.Header.Get("Origin"); (supplied != "" && supplied != origin) || (site != "" && site != "same-origin") {
				http.Error(w, "Invalid Inbox origin", http.StatusForbidden)
				return
			}
		} else if strings.HasPrefix(r.URL.Path, "/api/") && site != "" && site != "same-origin" && site != "none" {
			http.Error(w, "Invalid Inbox origin", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		policy := "default-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
		if queue.FrameKey != "" {
			policy += "; frame-src http://127.0.0.1:* http://*.localhost:*"
		}
		w.Header().Set("Content-Security-Policy", policy)
		if strings.HasPrefix(r.URL.Path, "/api/") && subtle.ConstantTimeCompare(
			[]byte(r.Header.Get("Authorization")), []byte("Bearer "+accessToken),
		) != 1 {
			http.Error(w, "Open the private Inbox URL from the terminal", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		fmt.Fprintln(w, "Could not render response")
	}
}

// Keep the stored browser preference opaque and stable across revisions.
// Never include the access key or a private project label in a storage key.
type inboxCard struct {
	team.Card
	PinKey string `json:"pin_key"`
}

func inboxCards(cards []team.Card) []inboxCard {
	result := make([]inboxCard, len(cards))
	for i, card := range cards {
		id := card.ID
		if card.Plugin != "" && card.SourceID != "" {
			id = card.SourceID
		}
		digest := sha256.Sum256([]byte(card.Plugin + "\x00" + id))
		result[i] = inboxCard{card, fmt.Sprintf("%x", digest)}
	}
	return result
}

const pluginPage = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Plugins · Crit Team</title>
  <link rel="icon" href="/favicon.svg">
  <link rel="stylesheet" href="/theme.css">
  <link rel="stylesheet" href="/crit-palette.css">
  <link rel="stylesheet" href="/style.css">
  <link rel="stylesheet" href="/crit-team.css">
  <link rel="stylesheet" href="/inbox.css">
  <script src="/pierre/palettes.js"></script>
  <script src="/crit-theme-palette.js"></script>
  <script src="/theme.js"></script>
  <script defer src="/markdown-it.min.js"></script>
  <script defer src="/dompurify.min.js"></script>
  <script defer src="/crit-team-docs.js"></script>
</head>
<body id="home">
  <main class="plugin-doc">
    <nav class="plugin-links"><a href="/">← Inbox</a><a href="/plugins/CATALOG.md">Plugin catalog</a><a href="/plugins/AUTHORING.md">Create a plugin</a></nav>
    <article><pre>%s</pre></article>
  </main>
</body></html>`
