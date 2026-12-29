package adapter

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/config"
	"github.com/tomasz-tomczyk/crit/internal/daemon"
	"github.com/tomasz-tomczyk/crit/internal/session"

	"github.com/tomasz-tomczyk/crit/internal/team"
)

// Queue extensions see only review metadata. Never pass review URLs (which
// carry access keys), titles, project labels or paths to a queue extension.
type queueItem struct {
	team.Card
	Manual  bool `json:"manual,omitempty"`
	IsStack bool `json:"stack,omitempty"`
}

type queueUpdate struct {
	Items []struct {
		Index    int    `json:"index"`
		Followup string `json:"followup"`
		Priority int    `json:"priority"`
		Reason   string `json:"reason"`
		Minutes  int    `json:"minutes"`
		Seconds  int    `json:"seconds"`
		Prepare  bool   `json:"prepare"`
	} `json:"items"`
	Analytics map[string]int `json:"analytics"`
}

// RecordRecentVerdicts updates local counters even when Inbox isn't running.
func RecordRecentVerdicts(ctx context.Context, home string, cmd Command) error {
	cards, err := (LocalStore{Home: home}).Recent(20)
	if err != nil {
		return err
	}
	return cmd.Call(ctx, "queue.update", queueInput(team.Queue{}, cards), &queueUpdate{})
}

func queueInput(queue team.Queue, cards []team.Card) map[string][]queueItem {
	entries := make([]queueItem, len(cards))
	for i, card := range cards {
		key := card.ID
		if card.Plugin != "" {
			if card.SourceID != "" {
				key = card.SourceID
			}
			key = card.Plugin + ":" + key
		}
		_, manual := queue.Priorities[key]
		card.Title, card.Project, card.URL = "", "", ""
		entries[i] = queueItem{card, manual, card.Stack}
	}
	return map[string][]queueItem{"reviews": entries}
}

// QueueExtensions is per Inbox, shared between its tabs. A failed extension
// cannot discard source results or prevent the next extension from running.
func QueueExtensions(home string, queue team.Queue) func(context.Context, *team.Listing) {
	pool := &preloadPool{home: home, queue: queue, jobs: make(map[preloadKey]preparation)}
	return func(ctx context.Context, data *team.Listing) {
		cfg, err := Load(home)
		if err != nil {
			data.Errors = append(data.Errors, "Could not load queue settings.")
			return
		}
		var profile string
		if cfg.Enabled("review-preloader") {
			// Polling only needs cheap file metadata. Before reusing a
			// guide, the worker verifies actual provider contents.
			profile = cfg.preparationProfile(false, "")
			pool.read(data, profile)
		}
		for _, name := range []string{"review-followup", "review-estimator", "review-priority", "review-analytics", "review-preloader"} {
			if !cfg.Enabled(name) {
				continue
			}
			plugin, ok := cfg.Extension(name)
			if !ok {
				data.Errors = append(data.Errors, name+": unavailable")
				continue
			}
			input := queueInput(queue, data.Reviews)
			var result queueUpdate
			bounded, cancel := context.WithTimeout(ctx, 2*time.Second)
			err := plugin.Call(bounded, "queue.update", input, &result)
			cancel()
			if err != nil {
				data.Errors = append(data.Errors, name+": "+err.Error())
				continue
			}
			if name == "review-analytics" {
				data.Analytics = result.Analytics
			}
			for _, item := range result.Items {
				if item.Index < 0 || item.Index >= len(data.Reviews) {
					continue
				}
				card := &data.Reviews[item.Index]
				switch name {
				case "review-followup":
					if card.State == "assigned" && slices.Contains([]string{"revision", "reply", "quiet", "unknown"}, item.Followup) {
						card.Followup = item.Followup
					}
				case "review-priority":
					if !input["reviews"][item.Index].Manual && card.Priority == 0 && item.Priority >= 1 && item.Priority <= 3 {
						card.Priority, card.PriorityReason = item.Priority, item.Reason
					}
				case "review-estimator":
					if item.Minutes > 0 && item.Minutes <= 1440 {
						card.EstimateMinutes = item.Minutes
					}
				case "review-analytics":
					if item.Seconds > 0 {
						card.ActiveSeconds = item.Seconds
					}
				case "review-preloader":
					if item.Prepare && card.State == "assigned" && !card.Own && card.Preparation == "" {
						pool.submit(card, profile)
					}
				}
			}
			if name == "review-followup" {
				data.Reviews = slices.DeleteFunc(data.Reviews, func(c team.Card) bool {
					return c.State == "assigned" && c.Followup == "quiet"
				})
			}
		}
	}
}

type preloadKey struct {
	plugin, id, base, head, project, title, profile string
	modified, activity                              time.Time
}

func revisionKey(card team.Card, profile string) preloadKey {
	return preloadKey{plugin: card.Plugin, id: card.ID, base: card.Base, head: card.Head,
		project: card.Project, title: card.Title, profile: profile, modified: card.Started, activity: card.ActivityAt}
}

type preparation struct {
	status       string
	files, lines int
	expires      time.Time
}
type preloadPool struct {
	home    string
	queue   team.Queue
	mu      sync.Mutex
	jobs    map[preloadKey]preparation
	running int
}

func (pool *preloadPool) read(data *team.Listing, profile string) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	now := time.Now()
	cards := data.Reviews
	active := make(map[preloadKey]bool)
	for i, card := range cards {
		if card.State != "assigned" || card.Own {
			continue
		}
		key := revisionKey(card, profile)
		active[key] = true
		if job, ok := pool.jobs[key]; ok && now.Before(job.expires) {
			cards[i].Preparation = job.status
			if job.status == "ready" || job.status == "restored" {
				cards[i].Files, cards[i].Lines = job.files, job.lines
			}
		}
	}
	for key, job := range pool.jobs {
		if !now.Before(job.expires) || (!active[key] && slices.Contains(data.Polled, key.plugin)) {
			delete(pool.jobs, key)
		}
	}
}

func (pool *preloadPool) submit(card *team.Card, profile string) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	key := revisionKey(*card, profile)
	if _, ok := pool.jobs[key]; ok || pool.running >= 2 {
		return
	}
	pool.running++
	card.Preparation = "preparing"
	// A withdrawn assignment can return with the same revision. An old
	// worker must never complete the new assignment's queue entry.
	pending := preparation{status: card.Preparation, expires: time.Now().Add(3 * time.Minute)}
	pool.jobs[key] = pending
	selection := team.Selection{Plugin: key.plugin, ID: key.id, Head: key.head, Scope: "layer", Project: card.Project}
	go func() {
		// A refresh request ends before this job. Do not bind the job to its
		// request context. No browser or review daemon.
		ctx, cancel := context.WithTimeout(context.Background(), 130*time.Second)
		defer cancel()
		snapshot := &warmSnapshot{home: pool.home, expectedBase: key.base}
		queue := pool.queue
		queue.Reopen = snapshot
		_, err := queue.Open(ctx, selection)
		result := preparation{status: "ready", files: snapshot.files, lines: snapshot.lines, expires: time.Now().Add(30 * time.Minute)}
		if snapshot.guide.restored {
			result.status = "restored"
		}
		if err != nil {
			result = preparation{status: "failed", expires: time.Now().Add(2 * time.Minute)}
		}
		pool.complete(key, pending, result)
	}()
}

func (pool *preloadPool) complete(key preloadKey, pending, result preparation) {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if pool.jobs[key] == pending {
		pool.jobs[key] = result
	}
	pool.running--
}

type warmSnapshot struct {
	home, expectedBase string
	guide              guidePreparation
	files, lines       int
}

// Use the same verified snapshot as an interactive open. Opening still checks
// assignment, revision and current discussions with the source.
func (snapshot *warmSnapshot) Open(ctx context.Context, target team.Target) (string, error) {
	if target.Own || (snapshot.expectedBase != "" && snapshot.expectedBase != target.Base) {
		return "", errors.New("assignment changed")
	}
	if target.Document != "" || !filepath.IsAbs(target.Repository) {
		return "", errors.New("expected a Git source")
	}
	unlock, err := (LocalStore{Home: snapshot.home}).lockReviewStorage()
	if err != nil {
		return "", err
	}
	unlock = sync.OnceFunc(unlock)
	defer unlock()
	for _, live := range daemon.LiveSessions(snapshot.home) {
		meta := ReadSnapshot(snapshot.home, live.Entry.CWD)
		if meta.Plugin == target.Plugin && meta.SourceID == target.SourceID && !meta.Stack && meta.Previous == "" && (meta.Head == "" || meta.Head == target.Head) {
			return "", errors.New("review already running")
		}
	}
	dir, base, err := (GitReview{Home: snapshot.home}).snapshot(ctx, target)
	if err != nil {
		return "", err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	meta := ReadSnapshot(snapshot.home, dir)
	unlock()
	if base != target.Base || !preparableRange(meta, team.GuideRequest{Head: target.Head, Base: base}) {
		return "", errors.New("could not verify review range or discussions")
	}
	stats, err := git(ctx, dir, "diff", "--no-ext-diff", "--no-textconv", "--numstat", base, target.Head, "--")
	if err != nil {
		return "", err
	}
	for row := range strings.SplitSeq(stats, "\n") {
		fields := strings.SplitN(row, "\t", 3)
		if len(fields) != 3 {
			continue
		}
		snapshot.files++
		for _, count := range fields[:2] {
			n, _ := strconv.Atoi(count)
			snapshot.lines += n
		}
	}
	cfg, err := Load(snapshot.home)
	if err != nil {
		return "", err
	}
	if !cfg.canPrepareGuide() {
		return "", nil
	}
	// A private, memory-only session uses the normal binary and ignore
	// filters. No SetFocus, no archived comments and no daemon registration.
	scope, err := session.PreparedRangeScope(dir, base, target.Head, config.LoadConfig(dir).IgnorePatterns)
	if err != nil {
		return "", err
	}
	// Reload after diff preparation to observe opt-outs before invoking the
	// configured provider. Opening the card always revalidates the cache.
	cfg, err = Load(snapshot.home)
	if err != nil {
		return "", err
	}
	if !cfg.canPrepareGuide() {
		return "", nil
	}
	return "", cfg.ForReview(meta.RepositoryID).prepareGuide(ctx, dir, scope, meta, &snapshot.guide)
}
