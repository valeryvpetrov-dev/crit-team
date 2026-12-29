package server

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/team/adapter"
	"github.com/tomasz-tomczyk/crit/plugins"
)

// Only expose the selected, pinned browser packages. Activity tracking is
// shared by two plugins so it always has a single timer per page.
func browserPackages(cfg adapter.Config, delivery bool) []string {
	var names []string
	if cfg.Enabled("review-editor") {
		names = append(names, "review-editor")
	}
	if cfg.Enabled("review-shortcuts") {
		names = append(names, "review-shortcuts")
	}
	if cfg.Enabled("review-analytics") || cfg.Enabled("review-estimator") {
		names = append(names, "review-analytics")
	}
	if delivery {
		names = append(names, "review-delivery")
	}
	return names
}

func (s *Server) handleExtensionScript(w http.ResponseWriter, r *http.Request) {
	cfg, err := adapter.Load(s.homeDir)
	name := r.PathValue("package")
	if err != nil || !slices.Contains(browserPackages(cfg, cfg.Enabled("review-delivery")), name) {
		http.NotFound(w, r)
		return
	}
	var assets map[string][]byte
	if name == "review-analytics" && !cfg.Enabled(name) {
		assets, err = plugins.UI("", name, "")
	} else {
		assets, err = cfg.UI(name)
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(assets["plugin.js"])
}

func readExtensionInput(w http.ResponseWriter, r *http.Request, input any) bool {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/json" || (r.Header.Get("Sec-Fetch-Site") != "" && r.Header.Get("Sec-Fetch-Site") != "same-origin") ||
		(r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+r.Host) {
		http.Error(w, "Expected same-origin JSON", http.StatusForbidden)
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(input) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return false
	}
	return true
}

func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Seconds int `json:"seconds"`
	}
	if !readExtensionInput(w, r, &payload) {
		return
	}
	if payload.Seconds < 1 || payload.Seconds > 30 {
		http.Error(w, "Invalid interval", 400)
		return
	}
	cfg, err := adapter.Load(s.homeDir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	card := s.teamCard()
	input := map[string]any{"seconds": payload.Seconds, "session": card.ID, "generation": card.Generation, "round": card.Round}
	saved := false
	for _, name := range []string{"review-analytics", "review-estimator"} {
		if cmd, ok := cfg.Extension(name); ok {
			var result json.RawMessage
			if cmd.Call(r.Context(), "activity.record", input, &result) == nil {
				saved = true
			}
		}
	}
	if !saved {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// Derive the target from an authenticated source snapshot and its configured
// source. Never accept a repository, host, review body or executable from JS.
func deliveryTarget(cfg adapter.Config, meta adapter.Snapshot, card team.Card) map[string]any {
	if _, ok := cfg.Extension("review-delivery"); !ok || !slices.Contains(cfg.Sources, meta.Plugin) ||
		!meta.Protected || meta.Stack || meta.Previous != "" || !team.ValidCommit(meta.Head) || meta.Head != card.Head ||
		!team.ValidCommit(meta.SourceBase) || meta.SourceBase != card.Base || card.State != "open" {
		return nil
	}
	source := cfg.Plugins[meta.Plugin]
	prefix, rawNumber, _ := strings.Cut(meta.SourceID, "-")
	number, err := strconv.Atoi(rawNumber)
	if err != nil || number <= 0 || len(source.Args) < 7 {
		return nil
	}
	args := source.Args[5:]
	var host string
	var projectID int
	switch meta.Plugin {
	case "github":
		host = "github.com"
		if !strings.EqualFold(args[0], meta.Project) {
			return nil
		}
		projectID, err = strconv.Atoi(prefix)
	case "gitlab":
		if len(args) < 3 {
			return nil
		}
		host = args[0]
		expected := sha256.Sum256([]byte(host + "/" + args[1]))
		if prefix != fmt.Sprintf("%x", expected[:12]) {
			return nil
		}
		projectID, err = strconv.Atoi(args[1])
	case "forgejo":
		if (len(args) != 3 && len(args) != 4) || !strings.EqualFold(args[1], meta.Project) ||
			(len(args) == 4 && args[3] != rawNumber) {
			return nil
		}
		host = args[0]
		key, id, ok := strings.Cut(prefix, ".")
		expected := sha256.Sum256([]byte(host + "/" + strings.ToLower(args[1])))
		if !ok || key != fmt.Sprintf("%x", expected[:12]) {
			return nil
		}
		projectID, err = strconv.Atoi(id)
	default:
		return nil
	}
	if err != nil || projectID <= 0 {
		return nil
	}
	return map[string]any{"provider": meta.Plugin, "project": meta.Project, "project_id": projectID, "host": host, "number": number, "base": card.Base, "head": card.Head}
}

func (s *Server) handleDelivery(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Event        string            `json:"event"`
		Message      string            `json:"message"`
		Confirmation string            `json:"confirmation"`
		Edits        map[string]string `json:"edits"`
		Threads      map[string]struct {
			Reply   string `json:"reply"`
			Resolve bool   `json:"resolve"`
		} `json:"threads"`
	}
	if !readExtensionInput(w, r, &request) {
		return
	}
	operation := r.PathValue("action")
	if operation != "delivery.preview" && operation != "delivery.send" {
		http.NotFound(w, r)
		return
	}
	cfg, err := adapter.Load(s.homeDir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	cmd, ok := cfg.Extension("review-delivery")
	if !ok {
		http.NotFound(w, r)
		return
	}
	sess := s.session.Load()
	info, snapshot := sess.TeamFinishSnapshot()
	card := s.teamCardFor(info)
	meta := adapter.ReadSnapshot(s.homeDir, s.projectDir)
	target := deliveryTarget(cfg, meta, card)
	_, receiptErr := (adapter.LocalStore{Home: s.homeDir}).Read(card.ID, card.Generation, card.Round)
	if target == nil || !errors.Is(receiptErr, os.ErrNotExist) {
		http.Error(w, "wrong_target", http.StatusConflict)
		return
	}
	input := map[string]any{"target": target, "review": snapshot, "event": request.Event, "message": request.Message, "confirmation": request.Confirmation}
	if meta.Plugin == "forgejo" && cfg.CommandPermissions("review-delivery").Origin == "bundled" {
		cmd.Environment = append(slices.Clone(cmd.Environment), "FORGEJO_URL", "FORGEJO_TOKEN")
	}
	if meta.Plugin == "gitlab" {
		input["edits"] = request.Edits
	}
	if meta.Plugin == "gitlab" || meta.Plugin == "forgejo" {
		input["threads"] = request.Threads
		selectedThreads := make(map[string]team.Discussion)
		target["discussions"] = selectedThreads
		for _, discussion := range meta.Discussions {
			if _, selected := request.Threads[discussion.ThreadID]; selected {
				selectedThreads[discussion.ThreadID] = discussion
			}
		}
	}
	var result json.RawMessage
	if err := cmd.Call(r.Context(), operation, input, &result); err != nil {
		code := "delivery_uncertain"
		if detail, ok := strings.CutPrefix(err.Error(), "plugin returned "); ok && team.ValidID(detail) {
			code = detail
		}
		http.Error(w, code, http.StatusConflict)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, result)
}
