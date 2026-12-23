package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/session"
	"github.com/tomasz-tomczyk/crit/internal/story"
	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/team/adapter"
)

func (s *Server) teamCard() team.Card {
	info := s.session.Load().GetSessionInfo()
	title := info.RepoName
	kind := info.Mode
	switch {
	case info.Mode == "files" && len(info.Files) == 1:
		title = filepath.Base(info.Files[0].Path)
	case info.Story != nil && info.Story.Prologue != nil && info.Story.Prologue.Title != "":
		title = info.Story.Prologue.Title
	}
	if title == "" {
		title = "Local review"
	}
	meta := adapter.ReadSnapshot(s.homeDir, s.projectDir)
	project := info.RepoName
	if meta.Project != "" {
		project = meta.Project
		if title == info.RepoName {
			title = project
		}
	}
	if meta.Title != "" {
		title = meta.Title
	}
	head := info.Focus.HeadSHA
	if head == "" {
		head = meta.Head
	}
	return team.Card{
		Plugin: meta.Plugin, SourceID: meta.SourceID,
		ID: info.SessionKey, Title: title, Kind: kind, Project: project,
		Base: info.Focus.DiffBaseSHA(), Head: head, Round: info.ReviewRound,
		Started: s.sessionStartedAt, Generation: s.sessionStartedAt.Format(time.RFC3339Nano), State: "open",
	}
}

func (s *Server) handleTeamCard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, s.teamCard())
}

func (s *Server) handleTeamDiscussions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	meta := adapter.ReadSnapshot(s.homeDir, s.projectDir)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, meta.Discussions)
}

func (s *Server) handleTeamConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cfg, err := adapter.Load(s.homeDir)
	if err != nil {
		http.Error(w, "Check team.json", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, map[string]any{
		"inbox": fmt.Sprintf("http://127.0.0.1:%d/", cfg.Port), "reactions": cfg.Reactions,
	})
}

func (s *Server) finishTeamReview(result map[string]any) (team.Card, bool, error) {
	card := s.teamCard()
	store := adapter.LocalStore{Home: s.homeDir}
	previous, err := store.Read(card.ID, card.Generation, card.Round)
	if err == nil && previous.Base == card.Base && previous.Head == card.Head {
		clear(result)
		return card, false, json.Unmarshal(previous.Result, &result)
	}
	// Keep thread state and reactions, including resolved threads. The source
	// review file can also contain share tokens and local launch parameters.
	var snapshot struct {
		Comments []session.Comment               `json:"review_comments"`
		Files    map[string]session.CritJSONFile `json:"files"`
		Round    int                             `json:"review_round"`
	}
	data, err := os.ReadFile(session.ReviewPathsFor(s.reviewPath).Review)
	switch {
	case errors.Is(err, os.ErrNotExist):
		snapshot.Round = card.Round
	case err != nil:
		return card, false, err
	default:
		if err := json.Unmarshal(data, &snapshot); err != nil {
			return card, false, err
		}
	}

	if snapshot.Round != card.Round {
		return card, false, errors.New("review round changed during finish")
	}
	review, err := json.Marshal(snapshot)
	if err != nil {
		return card, false, err
	}
	payload, err := json.Marshal(result)
	if err != nil {
		return card, false, err
	}
	meta := adapter.ReadSnapshot(s.homeDir, s.projectDir)
	receipt := team.Completion{
		Session: card.ID, Generation: card.Generation, Round: card.Round, Base: card.Base, Head: card.Head,
		Track: meta.Track, SourceBase: meta.SourceBase,
		Title: card.Title, Kind: card.Kind, Result: payload, Review: review, CompletedAt: time.Now().UTC(),
	}
	created, err := store.Save(receipt)
	card.State = "finished"
	return card, created, err
}

func (s *Server) NotifyTeamReady() {
	s.notifyTeam(team.Event{Kind: "review.ready", Card: s.teamCard()})
}

func (s *Server) notifyTeam(event team.Event) {
	cfg, err := adapter.Load(s.homeDir)
	if err != nil || cfg.Notifier == "" {
		return
	}
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var result struct{}
		if err := cfg.Plugins[cfg.Notifier].Call(ctx, team.Notify, event, &result); err != nil {
			fmt.Fprintln(os.Stderr, "Crit Team notification:", err)
		}
	}()
}

func (s *Server) handleTeamReaction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Path     string  `json:"path"`
		ID       string  `json:"id"`
		ReplyID  string  `json:"reply_id"`
		Reaction *string `json:"reaction"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" || req.Reaction == nil {
		http.Error(w, "Invalid reaction", http.StatusBadRequest)
		return
	}
	cfg, err := adapter.Load(s.homeDir)
	if err != nil {
		http.Error(w, "Check team.json", http.StatusInternalServerError)
		return
	}
	if _, ok := cfg.Reactions[*req.Reaction]; !ok && *req.Reaction != "" {
		http.Error(w, "Unsupported reaction", http.StatusBadRequest)
		return
	}
	sess := s.session.Load()
	if !sess.SetReaction(req.Path, req.ID, req.ReplyID, *req.Reaction) {
		http.Error(w, "Comment or reply not found", http.StatusNotFound)
		return
	}
	sess.Notify(SSEEvent{Type: "comments-changed"})
	writeJSON(w, map[string]string{"reaction": *req.Reaction})
}

func (s *Server) handleTeamGuide(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.teamGuideMu.Lock()
	defer s.teamGuideMu.Unlock()
	sess := s.session.Load()
	if guide := sess.GetStory(); guide != nil {
		writeJSON(w, guide)
		return
	}
	scope := sess.StoryScope(sess.IgnorePatterns)
	input, indexed, _ := story.FromScope(scope)
	prior, byFile := s.teamPreviousThreads()
	if len(indexed) == 0 {
		if len(prior) > 0 {
			sess.CarryTeamThreads(prior)
			if err := sess.SyncWriteFiles(); err != nil {
				http.Error(w, "Could not save previous discussions", http.StatusInternalServerError)
				return
			}
			sess.Notify(SSEEvent{Type: "comments-changed"})
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	card := s.teamCard()
	request := team.GuideRequest{
		Title: card.Title, Base: scope.BaseSHA, Head: scope.HeadSHA, ScopeFingerprint: story.Fingerprint(indexed),
	}
	for _, hunk := range indexed {
		request.Hunks = append(request.Hunks, team.GuideHunk{Path: hunk.FilePath, OldStart: hunk.OldStart})
	}
	cfg, err := adapter.Load(s.homeDir)
	if err != nil {
		http.Error(w, "Check team.json", http.StatusInternalServerError)
		return
	}
	var guide session.Story
	if cfg.Story == "" {
		data, err := json.Marshal(team.BuildGuide(request))
		if err != nil || json.Unmarshal(data, &guide) != nil {
			http.Error(w, "Could not build the guide", http.StatusInternalServerError)
			return
		}
	} else {
		ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
		defer cancel()
		request.Diff = story.BuildPrep(input).Text
		if err := cfg.Plugins[cfg.Story].Call(ctx, team.BuildStory, request, &guide); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
	}
	// Recompute the scope after the plugin returns. This also covers a user
	// switching ranges or an agent changing the working tree while it runs.
	live := sess.StoryScope(sess.IgnorePatterns)
	_, liveIndexed, liveIgnored := story.FromScope(live)
	liveFingerprint := story.Fingerprint(liveIndexed)
	if live.BaseSHA != scope.BaseSHA || live.HeadSHA != scope.HeadSHA || liveFingerprint != request.ScopeFingerprint {
		http.Error(w, "The review changed while generating the guide", http.StatusConflict)
		return
	}
	guide.BaseSHA = scope.BaseSHA
	guide.HeadSHA = scope.HeadSHA
	guide.ScopeFingerprint = request.ScopeFingerprint
	_, err = story.Run(story.Ingest{
		Story: &guide, Indexed: liveIndexed, Ignored: liveIgnored, LiveFingerprint: liveFingerprint,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if len(prior) > 0 {
		sess.CarryTeamThreads(prior)
		used := map[string]bool{}
		for i := range guide.Chapters {
			chapter := &guide.Chapters[i]
			for _, ref := range chapter.HunkRefs {
				if id := byFile[ref.FilePath]; chapter.ThreadID == "" && id != "" && !used[id] {
					chapter.ThreadID = id
					used[id] = true
					break
				}
			}
		}
	}
	sess.SetStory(&guide)
	if err := sess.SyncWriteFiles(); err != nil {
		http.Error(w, "Could not save the guide", http.StatusInternalServerError)
		return
	}
	notifyStoryUpdated(sess, &guide)
	writeJSON(w, &guide)
}

func (s *Server) teamPreviousThreads() ([]session.Comment, map[string]string) {
	meta := adapter.ReadSnapshot(s.homeDir, s.projectDir)
	previous, found := (adapter.LocalStore{Home: s.homeDir}).Previous(meta.Track, meta.PreviousBase, meta.Previous)
	if !found {
		return nil, nil
	}
	var saved struct {
		Comments []session.Comment               `json:"review_comments"`
		Files    map[string]session.CritJSONFile `json:"files"`
	}
	if err := json.Unmarshal(previous.Review, &saved); err != nil {
		return nil, nil
	}
	paths := make([]string, 0, len(saved.Files))
	for path := range saved.Files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	byFile := map[string]string{}
	for _, path := range paths {
		for _, thread := range saved.Files[path].Comments {
			if byFile[path] == "" && !thread.Resolved {
				byFile[path] = thread.ID
			}
			thread.Body = fmt.Sprintf("Previous review · %s", path) + "\n\n" + thread.Body
			saved.Comments = append(saved.Comments, thread)
		}
	}
	return saved.Comments, byFile
}
