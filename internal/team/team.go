// Package team contains the review queue, completion and plugin contracts.
package team

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tomasz-tomczyk/crit/plugins"
)

const ProtocolVersion = 1

const (
	ListReviews = "reviews.list"
	OpenReview  = "reviews.open"
	BuildStory  = "story.build"
	Notify      = "events.notify"
)

var (
	identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	commit     = regexp.MustCompile(`^([a-f0-9]{40}|[a-f0-9]{64})$`)
)

func ValidID(value string) bool     { return identifier.MatchString(value) }
func ValidCommit(value string) bool { return commit.MatchString(value) }

func ValidOperation(operation string) bool {
	return plugins.ValidOperation(operation) || slices.Contains([]string{ListReviews, OpenReview, BuildStory, Notify}, operation)
}

type Request struct {
	Version   int             `json:"version"`
	ID        string          `json:"id"`
	Operation string          `json:"operation"`
	Data      json.RawMessage `json:"data"`
}

type Response struct {
	Version int             `json:"version"`
	ID      string          `json:"id"`
	Data    json.RawMessage `json:"data,omitempty"`
	Error   *PluginError    `json:"error,omitempty"`
}

type PluginError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Plugin interface {
	Call(context.Context, string, any, any) error
}

type Card struct {
	AgentJob        string    `json:"agent_job,omitempty"`
	AgentTurns      int       `json:"agent_turns,omitempty"`
	Scope           string    `json:"scope,omitempty"`
	ParentID        string    `json:"parent_id,omitempty"`
	ParentHead      string    `json:"parent_head,omitempty"`
	Blocks          int       `json:"blocks,omitempty"`
	ActivityAt      time.Time `json:"activity_at,omitzero"`
	Files           int       `json:"files,omitempty"`
	Lines           int       `json:"lines,omitempty"`
	EstimateMinutes int       `json:"estimate_minutes,omitempty"`
	PriorityReason  string    `json:"priority_reason,omitempty"`
	Followup        string    `json:"followup,omitempty"`
	Preparation     string    `json:"preparation,omitempty"`
	ActiveSeconds   int       `json:"active_seconds,omitempty"`
	Own             bool      `json:"own,omitempty"`
	Verdict         string    `json:"verdict,omitempty"`
	// Receipt metadata stays local, including when a card is sent to a notifier.
	Track      string    `json:"-"`
	SourceBase string    `json:"-"`
	Stack      bool      `json:"-"`
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Kind       string    `json:"kind"`
	Project    string    `json:"project,omitempty"`
	URL        string    `json:"url,omitempty"`
	Plugin     string    `json:"plugin,omitempty"`
	Base       string    `json:"base,omitempty"`
	Head       string    `json:"head,omitempty"`
	Generation string    `json:"generation,omitempty"`
	State      string    `json:"state"`
	AgentGuide string    `json:"agent_guide,omitempty"`
	Priority   int       `json:"priority,omitempty"`
	Started    time.Time `json:"started_at"`
	Round      int       `json:"round,omitempty"`
	HasStack   bool      `json:"has_stack,omitempty"`
	HasDelta   bool      `json:"has_delta,omitempty"`
	SourceID   string    `json:"source_id,omitempty"`
}

type Target struct {
	GroupLabel    string       `json:"-"`
	Own           bool         `json:"own,omitempty"`
	PreviousTrack string       `json:"-"`
	Stack         bool         `json:"-"`
	Repository    string       `json:"repository"`
	Base          string       `json:"base"`
	Head          string       `json:"head"`
	Previous      string       `json:"previous,omitempty"`
	PreviousBase  string       `json:"previous_base,omitempty"`
	FullBase      string       `json:"full_base,omitempty"`
	Document      string       `json:"document,omitempty"`
	Track         string       `json:"-"`
	Plugin        string       `json:"-"`
	SourceID      string       `json:"-"`
	AgentGuide    bool         `json:"-"`
	Protected     bool         `json:"-"`
	Label         string       `json:"title,omitempty"`
	Project       string       `json:"project,omitempty"`
	Discussions   []Discussion `json:"discussions,omitempty"`
}

type Discussion struct {
	Side       string    `json:"side,omitempty"`
	ThreadID   string    `json:"thread_id,omitempty"`
	Resolvable bool      `json:"resolvable,omitempty"`
	Notice     string    `json:"notice,omitempty"`
	Path       string    `json:"path,omitempty"`
	Line       int       `json:"line,omitempty"`
	Resolved   bool      `json:"resolved,omitempty"`
	URL        string    `json:"url,omitempty"`
	Messages   []Message `json:"messages"`
}

type Message struct {
	Author string `json:"author,omitempty"`
	Body   string `json:"body"`
}

type Completion struct {
	AgentTurns  int             `json:"agent_turns,omitempty"`
	Plugin      string          `json:"plugin,omitempty"`
	SourceID    string          `json:"source_id,omitempty"`
	Project     string          `json:"project,omitempty"`
	Stack       bool            `json:"stack,omitempty"`
	Session     string          `json:"session"`
	Generation  string          `json:"generation"`
	Round       int             `json:"round"`
	Base        string          `json:"base,omitempty"`
	Head        string          `json:"head,omitempty"`
	Title       string          `json:"title"`
	Kind        string          `json:"kind"`
	Result      json.RawMessage `json:"result"`
	Review      json.RawMessage `json:"review"`
	CompletedAt time.Time       `json:"completed_at"`
	Track       string          `json:"track,omitempty"`
	SourceBase  string          `json:"source_base,omitempty"`
}

type Event struct {
	Kind    string `json:"kind"`
	Verdict string `json:"verdict,omitempty"`
	Card    Card   `json:"card"`
}

type Store interface {
	Live(context.Context) ([]Card, error)
	Recent(int) ([]Card, error)
	Save(Completion) (bool, error)
}

type Reopening interface {
	Open(context.Context, Target) (string, error)
}

type Source struct {
	IncludeScope bool
	QueueHints   bool
	Name         string
	Plugin       Plugin
}

type Queue struct {
	FrameKey     string
	DisableDelta bool
	SizeHints    bool
	Followup     bool
	Store        Store
	Sources      []Source
	Reopen       Reopening
	Priorities   map[string]int
}

type UpdateNotice struct {
	Local   bool   `json:"local,omitempty"`
	Current string `json:"current"`
	Version string `json:"version"`
	Notes   string `json:"notes"`
}

type Listing struct {
	Update    *UpdateNotice  `json:"-"`
	Analytics map[string]int `json:"analytics,omitempty"`
	// Successful polls include empty sources. Never treat a failed poll as an empty one.
	Polled  []string `json:"-"`
	Reviews []Card   `json:"reviews"`
	Errors  []string `json:"errors,omitempty"`
}

// Only compare a single assignment with its own last single-layer Finish.
// A full stack may include unrelated feedback from its parents.
func priorRound(cards []Card, plugin, id, head string) (Card, bool) {
	var latest Card
	for _, c := range cards {
		if c.Plugin == plugin && c.SourceID == id && !c.Stack && c.Track != "" &&
			ValidCommit(c.SourceBase) && ValidCommit(c.Head) && (latest.Track == "" || c.Started.After(latest.Started)) {
			latest = c
		}
	}
	return latest, latest.Track != "" && latest.Head != head
}

func (q Queue) Listing(ctx context.Context) Listing {
	out := Listing{Reviews: []Card{}}
	live, err := q.Store.Live(ctx)
	if err != nil {
		out.Errors = append(out.Errors, "Could not read live reviews.")
	}
	out.Reviews = append(out.Reviews, live...)
	recent, err := q.Store.Recent(20)
	if err != nil {
		out.Errors = append(out.Errors, "Could not read completed reviews.")
	}
	for _, card := range recent {
		alreadyListed := slices.ContainsFunc(live, func(active Card) bool {
			return active.ID == card.ID && active.Generation == card.Generation && active.Round == card.Round
		})
		if !alreadyListed {
			out.Reviews = append(out.Reviews, card)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	type sourceResult struct {
		cards []Card
		err   error
	}
	results := make([]sourceResult, len(q.Sources))
	slots := make(chan struct{}, 4)
	var group sync.WaitGroup
	for i, source := range q.Sources {
		group.Add(1)
		go func() {
			defer group.Done()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				results[i].err = ctx.Err()
				return
			}
			request := map[string]any{}
			if q.SizeHints && source.QueueHints {
				request["size_hints"] = true
			}
			if q.Followup && source.QueueHints {
				finished := map[string]time.Time{}
				for _, card := range recent {
					if !card.Stack && card.Plugin == source.Name && card.SourceID != "" && card.Started.After(finished[card.SourceID]) {
						finished[card.SourceID] = card.Started
					}
				}
				if len(finished) != 0 {
					request["followup"] = finished
				}
			}
			results[i].err = source.Plugin.Call(ctx, ListReviews, request, &results[i].cards)
		}()
	}
	group.Wait()
	for i, source := range q.Sources {
		cards, err := results[i].cards, results[i].err
		if err != nil {
			out.Errors = append(out.Errors, source.Name+": "+err.Error())
			continue
		}
		out.Polled = append(out.Polled, source.Name)
		seen := map[string]bool{}
		for _, card := range cards {
			_, hasPrior := priorRound(recent, source.Name, card.ID, card.Head)
			card.HasDelta = !q.DisableDelta && (card.HasDelta || hasPrior)
			if seen[card.ID] || !ValidID(card.ID) || !ValidCommit(card.Head) || strings.TrimSpace(card.Title) == "" ||
				(!card.HasDelta && !card.HasStack && slices.ContainsFunc(live, func(active Card) bool {
					return active.Plugin == source.Name && active.SourceID == card.ID && active.Head == card.Head && active.State == "open"
				})) {
				continue
			}
			seen[card.ID] = true
			if !card.HasStack || !ValidID(card.ParentID) || card.ParentID == card.ID || !ValidCommit(card.ParentHead) {
				card.ParentID, card.ParentHead = "", ""
			}
			card.URL, card.Generation, card.SourceID, card.Verdict, card.Scope, card.Round = "", "", "", "", "", 0
			if card.Priority < 0 || card.Priority > 3 {
				card.Priority = 0
			}
			// Source plugins supply facts, never derived queue decisions.
			card.EstimateMinutes, card.ActiveSeconds, card.PriorityReason, card.Preparation = 0, 0, "", ""
			if q.Followup && !source.QueueHints && slices.ContainsFunc(recent, func(last Card) bool {
				return !last.Stack && last.Plugin == source.Name && last.SourceID == card.ID && last.Head == card.Head
			}) {
				// A missing activity timestamp is not evidence of silence.
				card.Followup = "unknown"
			} else if !q.Followup || card.Followup != "unknown" {
				card.Followup = ""
			}
			card.Plugin = source.Name
			card.State = "assigned"
			out.Reviews = append(out.Reviews, card)
		}
	}
	for i := range out.Reviews {
		card := &out.Reviews[i]
		key := card.ID
		if card.Plugin != "" {
			if card.SourceID != "" {
				key = card.SourceID
			}
			key = card.Plugin + ":" + key
		}
		if priority, ok := q.Priorities[key]; ok {
			card.Priority = priority
		}
	}
	slices.SortStableFunc(out.Reviews, func(a, b Card) int {
		if (a.State == "finished") != (b.State == "finished") {
			if a.State == "finished" {
				return 1
			}
			return -1
		}
		if a.Priority != b.Priority {
			return b.Priority - a.Priority
		}
		return b.Started.Compare(a.Started)
	})
	return out
}

// Selection carries a revision and its display label. Only the source can
// choose the repository and commits for a snapshot.
type Selection struct {
	Plugin  string `json:"plugin"`
	ID      string `json:"id"`
	Head    string `json:"head"`
	Scope   string `json:"scope"`
	Project string `json:"project,omitempty"`
}

func (q Queue) Open(ctx context.Context, selected Selection) (string, error) {
	plugin, id, head, scope := selected.Plugin, selected.ID, selected.Head, selected.Scope
	if scope == "delta" && q.DisableDelta {
		return "", errors.New("enable incremental-review first")
	}
	if !ValidID(id) || !ValidCommit(head) || !slices.Contains([]string{"layer", "stack", "delta"}, scope) {
		return "", errors.New("invalid review or revision")
	}
	for _, source := range q.Sources {
		if source.Name != plugin {
			continue
		}
		var target Target
		request := map[string]string{"id": id, "head": head}
		if source.IncludeScope {
			request["scope"] = scope
			if q.Followup && source.QueueHints {
				request["followup"] = "true"
			}
		}
		if err := source.Plugin.Call(ctx, OpenReview, request, &target); err != nil {
			return "", err
		}
		if target.Head != head || (target.Document == "" && !ValidCommit(target.Base)) ||
			(target.Previous != "" && (!ValidCommit(target.Previous) || !ValidCommit(target.PreviousBase))) ||
			(target.FullBase != "" && !ValidCommit(target.FullBase)) {
			return "", errors.New("review revision changed; refresh Inbox")
		}
		target.Track, target.Plugin, target.SourceID = plugin+":"+id, plugin, id
		// A browser can suggest a group label, never a delivery target or title.
		if target.Project == "" {
			target.GroupLabel = selected.Project
			if target.GroupLabel == "" {
				target.GroupLabel = plugin
			}
		}
		target.Protected = true
		switch scope {
		case "stack":
			if target.FullBase == "" {
				return "", errors.New("full stack unavailable for this revision; refresh Inbox or open the single review")
			}
			// Equal ranges represent one review, regardless of which button opened it.
			target.Stack = target.FullBase != target.Base
			target.Base = target.FullBase
			target.Previous = ""
		case "layer":
			target.Previous = ""
		case "delta":
			if target.Previous == "" && q.Store != nil {
				recent, err := q.Store.Recent(20)
				if err != nil {
					return "", errors.New("could not load the last review")
				}
				if prior, ok := priorRound(recent, plugin, id, head); ok {
					target.Previous, target.PreviousBase, target.PreviousTrack = prior.Head, prior.SourceBase, prior.Track
				}
			}
			if target.Document != "" || target.Previous == "" || target.Previous == head {
				return "", errors.New("no earlier revision available. Refresh Inbox or open the full review")
			}
		}
		if target.Previous == "" {
			target.PreviousBase = ""
		}
		return q.Reopen.Open(ctx, target)
	}
	return "", fmt.Errorf("unknown source %q", plugin)
}
