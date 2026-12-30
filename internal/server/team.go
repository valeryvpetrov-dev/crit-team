package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/session"
	"github.com/tomasz-tomczyk/crit/internal/story"
	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/team/adapter"
)

var errFinishChanged = errors.New("This round already has a saved Finish. Start a new round to send your changes.")

func (s *Server) teamCard() team.Card {
	return s.teamCardFor(s.session.Load().GetSessionInfo())
}

func (s *Server) teamCardFor(info session.SessionInfo) team.Card {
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
	if meta.GroupLabel != "" {
		project = meta.GroupLabel
	}
	head := info.Focus.HeadSHA
	if head == "" {
		head = meta.Head
	}
	card := team.Card{
		Plugin: meta.Plugin, SourceID: meta.SourceID, Own: meta.Own,
		Files: len(info.Files), ID: info.SessionKey, Title: title, Kind: kind, Project: project,
		Base: info.Focus.DiffBaseSHA(), Head: head, Round: info.ReviewRound, AgentTurns: info.AgentTurns,
		Started: s.sessionStartedAt, Generation: s.sessionStartedAt.Format(time.RFC3339Nano), State: "open",
	}
	if meta.Stack {
		card.Scope = "stack"
	} else if meta.Previous != "" {
		card.Scope = "delta"
	}
	for _, file := range info.Files {
		card.Lines += file.Additions + file.Deletions
	}
	if meta.AgentGuide {
		card.AgentGuide = "preparing"
		if info.Story != nil {
			card.AgentGuide = "ready"
		}
	}
	// Started identifies the running process. Generation identifies the round
	// an agent is waiting for and can outlive that process.
	if open := s.teamResumedOpen; open != nil && open.Round == card.Round {
		if open.ID == card.ID && open.Base == card.Base && open.Head == card.Head {
			card.Generation = open.Generation
		} else {
			// Current must refuse a workflow bookmark for an unfinishable range.
			card.State = "range_changed"
		}
	}
	if prior := s.teamResumedFinish; prior != nil && prior.Round == card.Round &&
		prior.Base == card.Base && prior.Head == card.Head {
		card.Generation = prior.Generation
		card.State = "finished"
	}
	if job := s.teamAsk.Load(); job != nil && job.session == s.session.Load() &&
		job.round == card.Round && card.State != "finished" {
		card.AgentJob = job.status
	}
	return card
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
	card := s.teamCard()
	meta := adapter.ReadSnapshot(s.homeDir, s.projectDir)
	cfg = cfg.ForReview(s.teamReviewID)
	if s.session.Load().IsExternalReview() {
		cfg = cfg.WithGuidePolicy("", adapter.Snapshot{}, false)
	} else {
		cfg = cfg.WithGuidePolicy(s.projectDir, meta, false)
	}
	auto := cfg.AutoReviewFor(meta, team.GuideRequest{Base: card.Base, Head: card.Head})
	response := map[string]any{"can_guide": card.Kind != "files" && (cfg.Enabled("guided-review") || cfg.Story != "" || cfg.Enabled("ai-review") || auto || cfg.Enabled("visual-diff")),
		"ask_agent": s.questionCommand() != "", "workflow": cfg.Enabled("agent-workflow"), "minimal": cfg.Minimal,
		"packages": browserPackages(cfg, deliveryTarget(cfg, meta, card) != nil),
		"provider": meta.Plugin, "own": meta.Own, "source_head": meta.Head, "source_base": meta.SourceBase}
	if response["ask_agent"] == true {
		_, err := (adapter.LocalStore{Home: s.homeDir}).Read(card.ID, card.Generation, card.Round)
		if card.State != "open" || !errors.Is(err, os.ErrNotExist) {
			response["ask_agent"] = false
			response["ask_closed_round"] = card.Round
		}
	}
	if _, err := cfg.UI("inbox"); err == nil {
		store := adapter.LocalStore{Home: s.homeDir}
		port := store.FramePort(r.URL.Query().Get("frame"))
		if port == 0 {
			port = store.InboxPort(cfg.Port)
		}
		response["inbox"] = fmt.Sprintf("http://127.0.0.1:%d/", port)
	}
	if labels, _, err := cfg.ReactionPlugin(); err == nil {
		response["reactions"] = labels
		defaults, _, _ := (adapter.Config{}).ReactionPlugin()
		response["custom_reactions"] = cfg.Reactions != nil || !reflect.DeepEqual(labels, defaults)
	}
	writeJSON(w, response)
}

func (s *Server) handleTeamReactionScript(w http.ResponseWriter, r *http.Request) {
	cfg, err := adapter.Load(s.homeDir)
	if err != nil {
		http.Error(w, "Check team.json", http.StatusInternalServerError)
		return
	}
	_, script, err := cfg.ReactionPlugin()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Write(script)
}

func (s *Server) finishTeamReview(card team.Card, snapshot session.CritJSON, result map[string]any) (team.Card, bool, error) {
	// Switching focus must not give a restored round a second receipt
	// under the new daemon's generation.
	if open := s.teamResumedOpen; open != nil && open.Round == card.Round &&
		(open.ID != card.ID || open.Base != card.Base || open.Head != card.Head) {
		return card, false, adapter.ErrFinishRange
	}
	if prior := s.teamResumedFinish; prior != nil && prior.Round == card.Round &&
		(prior.Base != card.Base || prior.Head != card.Head) {
		return card, false, adapter.ErrFinishRange
	}
	store := adapter.LocalStore{Home: s.homeDir}
	review, err := json.Marshal(snapshot)
	if err != nil {
		return card, false, err
	}
	previous, err := store.Read(card.ID, card.Generation, card.Round)
	if err == nil {
		if previous.Base != card.Base || previous.Head != card.Head {
			return card, false, adapter.ErrFinishRange
		}
		var saved map[string]any
		if err := json.Unmarshal(previous.Result, &saved); err != nil {
			return card, false, err
		}
		if !bytes.Equal(previous.Review, review) || saved["feedback_source"] != result["feedback_source"] {
			return card, false, errFinishChanged
		}
		clear(result)
		for key, value := range saved {
			result[key] = value
		}
		return card, false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return card, false, err
	}
	payload, err := json.Marshal(result)
	if err != nil {
		return card, false, err
	}
	meta := adapter.ReadSnapshot(s.homeDir, s.projectDir)
	receipt := team.Completion{
		Session: card.ID, Generation: card.Generation, Round: card.Round, AgentTurns: card.AgentTurns, Base: card.Base, Head: card.Head,
		Track: meta.Track, SourceBase: meta.SourceBase, Stack: meta.Stack,
		Project: card.Project, Plugin: card.Plugin, SourceID: card.SourceID,
		Title: card.Title, Kind: card.Kind, Result: payload, Review: review, CompletedAt: time.Now().UTC(),
	}
	if err := s.session.Load().WriteTeamFinishGeneration(card.Generation, card.Round); err != nil {
		return card, false, err
	}
	created, err := store.Save(receipt)
	if err != nil {
		if s.isPinnedTeamRange(card) {
			err = errors.Join(err, s.session.Load().WriteTeamOpenGeneration(card.Generation, card.Round))
		}
		return card, false, err
	}
	card.State = "finished"
	return card, created, nil
}

// Read the saved format before applying startup focus, which may rewrite it.
func readTeamFinishCheckpoint(reviewPath string) (*session.CritJSON, error) {
	file, err := os.Open(session.ReviewPathsFor(reviewPath).Review)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var review session.CritJSON
	if err := json.NewDecoder(file).Decode(&review); err != nil {
		return nil, err
	}
	return &review, nil
}

func (s *Server) isPinnedTeamRange(card team.Card) bool {
	// Only protected snapshots bind an immutable range to the session key.
	// Working trees and documents can change while Crit is stopped.
	return s.teamAccess != "" && adapter.MatchesSnapshotRange(s.homeDir, s.projectDir, card)
}

// RestoreTeamFinish binds a restarted daemon to the last sealed round without
// advancing a review that already reached its next round before shutdown.
func (s *Server) RestoreTeamFinish(sess *Session) error {
	review := s.teamCheckpoint
	s.teamCheckpoint = nil
	info := sess.GetSessionInfo()
	card := s.teamCardFor(info)
	pinned := s.isPinnedTeamRange(card)
	if pinned {
		sess.SetTeamProcessGeneration(card.Generation)
	}
	saveOpen := func() error {
		if !pinned {
			return nil
		}
		return sess.WriteTeamOpenGeneration(card.Generation, card.Round)
	}
	if review == nil || review.ReviewRound != card.Round {
		return saveOpen()
	}
	store := adapter.LocalStore{Home: s.homeDir}
	var receipt team.Completion
	var checkpointErr error
	if review.TeamFinishGeneration != "" {
		var err error
		receipt, err = store.Read(card.ID, review.TeamFinishGeneration, card.Round)
		if errors.Is(err, os.ErrNotExist) {
			if pinned && review.TeamRoundOpen {
				card.Generation = review.TeamFinishGeneration
				s.teamResumedOpen = &card
				return nil
			}
			return saveOpen()
		}
		if err != nil {
			return err
		}
	} else {
		if review.TeamManifest {
			return saveOpen()
		}
		var found bool
		receipt, found = store.LegacyFinish(card, *review, info.Focus.HeadRef != "")
		if !found {
			return saveOpen()
		}
		// Future starts can follow the exact generation once it is recorded.
		checkpointErr = sess.WriteTeamFinishGeneration(receipt.Generation, card.Round)
	}
	var focusErr error
	if info.Focus.HeadRef != "" && receipt.Base == card.Base && receipt.Head != card.Head && team.ValidCommit(receipt.Head) {
		// Reopen the reviewed head first so the normal next-round path can
		// remap its discussions when it follows the branch to the new head.
		focus := info.Focus
		focus.HeadSHA = receipt.Head
		focusErr = sess.SetFocus(focus)
	}
	s.teamResumedFinish = &receipt
	sess.SetAwaitingFirstReview(false)
	return errors.Join(checkpointErr, focusErr)
}

func (s *Server) NotifyTeamReady() {
	card := s.teamCard()
	if card.AgentGuide != "preparing" {
		s.notifyTeam(team.Event{Kind: "review.ready", Card: card})
	}
}

func (s *Server) notifyTeam(event team.Event) {
	// The column hint belongs to Inbox, not the notification protocol.
	event.Card.Own = false
	cfg, err := adapter.Load(s.homeDir)
	if err != nil {
		return
	}
	if cfg.Sound != "" && cfg.Sound != "off" {
		s.bgWG.Go(func() { cfg.PlaySound(event.Kind) })
	}
	if cfg.Notifier == "" {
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
	labels, _, err := cfg.ReactionPlugin()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if _, ok := labels[*req.Reaction]; !ok && *req.Reaction != "" {
		http.Error(w, "Unsupported reaction", http.StatusBadRequest)
		return
	}
	sess := s.session.Load()
	if !sess.SetReaction(req.Path, req.ID, req.ReplyID, *req.Reaction, labels[*req.Reaction]) {
		http.Error(w, "Comment or reply not found", http.StatusNotFound)
		return
	}
	sess.Notify(SSEEvent{Type: "comments-changed"})
	writeJSON(w, map[string]string{"reaction": *req.Reaction})
}

type guideDraft struct {
	ReplyUpdates []replyUpdate      `json:"reply_updates,omitempty"`
	Revision     string             `json:"revision"`
	Context      *team.GuideRequest `json:"context,omitempty"`
	Story        *session.Story     `json:"story"`
}

// The ordinary Story fingerprint covers hunk positions. Agent edits also
// need to detect changed text at the same positions and a newer author edit.
func guideRevision(card team.Card, scope session.StoryScope, prior *session.Story) string {
	hash := sha256.New()
	_ = json.NewEncoder(hash).Encode([]any{card.ID, card.Generation, card.Round, scope, prior})
	return fmt.Sprintf("%x", hash.Sum(nil))
}

func (s *Server) handleTeamGuide(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.teamGuideMu.Lock()
	defer s.teamGuideMu.Unlock()
	sess := s.session.Load()
	scope := sess.StoryScope(sess.IgnorePatterns)
	input, indexed, _ := story.FromScope(scope)
	fingerprint := story.Fingerprint(indexed)
	previous := sess.GetStory()
	mode := r.URL.Query().Get("mode")
	if mode != "" && mode != "export" && mode != "apply" {
		http.Error(w, "Unknown guide action", http.StatusBadRequest)
		return
	}
	if mode == "" && scope.HeadSHA != "" && previous != nil && previous.BaseSHA == scope.BaseSHA && previous.HeadSHA == scope.HeadSHA &&
		previous.ScopeFingerprint == fingerprint {
		writeJSON(w, previous)
		return
	}
	meta := adapter.ReadSnapshot(s.homeDir, s.projectDir)
	prior, threads := s.teamPreviousThreads()
	if len(indexed) == 0 {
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
	cfg = cfg.ForReview(s.teamReviewID)
	if scope.ExternalReview || scope.PRNumber != 0 || scope.MRNumber != 0 {
		cfg = cfg.WithGuidePolicy("", adapter.Snapshot{}, false)
	} else {
		cfg = cfg.WithGuidePolicy(s.projectDir, meta, false)
	}
	var guide session.Story
	var updates []replyUpdate
	if mode == "export" || mode == "apply" {
		revision := guideRevision(card, scope, previous)
		if mode == "export" {
			draft := previous
			if draft == nil || draft.BaseSHA != scope.BaseSHA || draft.HeadSHA != scope.HeadSHA || draft.ScopeFingerprint != fingerprint {
				guide, err = cfg.BuildGuide(r.Context(), s.projectDir, scope, request, meta, threads)
				if err != nil {
					http.Error(w, "Could not create a draft", http.StatusInternalServerError)
					return
				}
				draft = &guide
			} else {
				draft = story.ForGuideExport(previous, scope)
			}
			request.Diff = story.BuildPrep(input).Text
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, guideDraft{Revision: revision, Context: &request, Story: draft})
			return
		}
		var submitted guideDraft
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 10<<20))
		if dec.Decode(&submitted) != nil || dec.Decode(new(any)) != io.EOF || submitted.Story == nil {
			http.Error(w, "Expected one JSON object with revision and story, up to 10 MiB", http.StatusBadRequest)
			return
		}
		if submitted.Revision != revision {
			http.Error(w, "The review or guide changed. Export a fresh draft", http.StatusConflict)
			return
		}
		guide = *submitted.Story
		updates = submitted.ReplyUpdates
	} else if cfg.Story == "" {
		if !cfg.Enabled("guided-review") && !cfg.Enabled("ai-review") && !cfg.AutoReviewFor(meta, request) && !cfg.Enabled("visual-diff") &&
			(meta.Previous == "" || (!cfg.Enabled("incremental-review") && !cfg.Enabled("review-history"))) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		guide, err = cfg.BuildGuide(r.Context(), s.projectDir, scope, request, meta, threads)
		if err != nil {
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
	// Serialize the final state check and write with Finish, without holding
	// the lock while waiting for an external guide provider or a request body.
	s.teamFinishMu.Lock()
	defer s.teamFinishMu.Unlock()
	current := s.teamCard()
	if current.ID != card.ID || current.Generation != card.Generation || current.Round != card.Round {
		http.Error(w, "Round changed. Check the current review", http.StatusConflict)
		return
	}
	_, finishErr := (adapter.LocalStore{Home: s.homeDir}).Read(card.ID, card.Generation, card.Round)
	if finishErr == nil || current.State == "finished" {
		http.Error(w, "Round already finished. This guide was not reviewed", http.StatusConflict)
		return
	}
	if !errors.Is(finishErr, os.ErrNotExist) {
		http.Error(w, "Could not verify review state", http.StatusInternalServerError)
		return
	}
	// Recompute the scope after the plugin returns. This also covers a user
	// switching ranges or an agent changing the working tree while it runs.
	live := sess.StoryScope(sess.IgnorePatterns)
	liveInput, liveIndexed, liveIgnored := story.FromScope(live)
	liveFingerprint := story.Fingerprint(liveIndexed)
	if !reflect.DeepEqual(liveInput, input) || liveFingerprint != request.ScopeFingerprint ||
		!reflect.DeepEqual(meta, adapter.ReadSnapshot(s.homeDir, s.projectDir)) ||
		(mode == "apply" && (s.session.Load() != sess || guideRevision(s.teamCard(), live, sess.GetStory()) != guideRevision(card, scope, previous))) {
		http.Error(w, "The review changed while generating the guide", http.StatusConflict)
		return
	}
	// Ingest rebuilds ignored support from the current scope. An exported
	// Story may already contain that generated section.
	guide.Support = slices.DeleteFunc(guide.Support, func(entry session.StorySupportEntry) bool {
		return entry.Reason == story.ReasonIgnored
	})
	guide.BaseSHA = scope.BaseSHA
	guide.HeadSHA = scope.HeadSHA
	guide.ScopeFingerprint = request.ScopeFingerprint
	_, err = story.Run(story.Ingest{
		Scope: live,
		Story: &guide, Indexed: liveIndexed, Ignored: liveIgnored, LiveFingerprint: liveFingerprint,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if len(updates) > 0 {
		_, snapshot := sess.TeamFinishSnapshot()
		before, answers, valid := verifiedReplies(meta.Previous, live, prior, snapshot.ReviewComments, updates)
		if !cfg.Enabled("review-history") || !valid || meta.Head != live.HeadSHA ||
			current.Base != live.BaseSHA || !adapter.MatchesSnapshotRange(s.homeDir, s.projectDir, current) {
			http.Error(w, "Reply update needs an accepted answer and evidence from this delta", http.StatusUnprocessableEntity)
			return
		}
		var saved bool
		saved, err = sess.SaveTeamAnswers("", card.Round, before, answers, &guide)
		if !saved {
			http.Error(w, "Discussion changed. Check the current answer", http.StatusConflict)
			return
		}
		if err == nil {
			sess.Notify(SSEEvent{Type: "comments-changed"})
		}
	} else {
		sess.SetStory(&guide)
		err = sess.SyncWriteFiles()
		if err != nil {
			sess.SetStory(previous)
		}
	}
	if err != nil {
		http.Error(w, "Could not save the guide", http.StatusInternalServerError)
		return
	}
	notifyStoryUpdated(sess, &guide)
	if current.AgentGuide == "preparing" {
		s.NotifyTeamReady()
	}
	writeJSON(w, &guide)
}

// RestoreTeamThreads runs before the daemon becomes ready, independently of
// the optional Story generator.
func (s *Server) RestoreTeamThreads(sess *Session) error {
	prior, _ := s.teamPreviousThreads()
	if len(prior) == 0 {
		return nil
	}
	marker := filepath.Join(s.reviewPath, "team-carried")
	if _, err := os.Stat(marker); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	sess.CarryTeamThreads(prior)
	if err := sess.SyncWriteFiles(); err != nil {
		return err
	}
	return session.AtomicWriteFile(marker, []byte("1\n"), 0o600)
}

func (s *Server) teamPreviousThreads() ([]session.Comment, []team.GuideThread) {
	meta := adapter.ReadSnapshot(s.homeDir, s.projectDir)
	previous, found := (adapter.LocalStore{Home: s.homeDir}).Previous(meta.Track, meta.PreviousBase, meta.Previous)
	if !found {
		return nil, nil
	}
	cfg, err := adapter.Load(s.homeDir)
	if err != nil || !cfg.Enabled("review-history") {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	prior, threads, err := cfg.GuideHistory(ctx, previous.Review)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Crit Team could not restore discussions. The previous review is unchanged.")
		return nil, nil
	}
	return prior, threads
}
