package adapter

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/team"
)

// PlaySound never forwards titles, access links or source metadata to the player.
func (c Config) PlaySound(kind string) {
	if c.Sound == "" || c.Sound == "off" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var result struct{}
	if err := c.Plugins[c.Sound].Call(ctx, team.Notify, map[string]string{"kind": kind}, &result); err != nil {
		fmt.Fprintln(os.Stderr, "Crit Team sound:", err)
	}
}

// AssignmentUpdates shares a baseline between tabs. Local rounds already emit
// review.ready from the review server, even when Inbox isn't running.
func (c Config) AssignmentUpdates() func(uint64, team.Listing) {
	if c.Sound == "" || c.Sound == "off" {
		return nil
	}
	return assignmentUpdates(func() { go c.PlaySound("reviews.updated") })
}

func assignmentUpdates(notify func()) func(uint64, team.Listing) {
	type revision struct{ id, head string }
	type baseline struct {
		poll  uint64
		cards map[revision]bool
	}
	var mu sync.Mutex
	seen := make(map[string]baseline)
	return func(poll uint64, list team.Listing) {
		mu.Lock()
		defer mu.Unlock()
		next := make(map[string]baseline)
		// Different tabs may finish out of order. Keep the latest successful
		// response for each source, even if a different source failed.
		for _, name := range list.Polled {
			if poll > seen[name].poll {
				next[name] = baseline{poll, make(map[revision]bool)}
			}
		}
		changed := false
		for _, card := range list.Reviews {
			current, ok := next[card.Plugin]
			if !ok {
				continue
			}
			if card.State != "assigned" {
				// A source card can disappear while its local review is open.
				if card.State == "open" && card.SourceID != "" {
					current.cards[revision{card.SourceID, card.Head}] = true
				}
				continue
			}
			key := revision{card.ID, card.Head}
			current.cards[key] = true
			if previous, ok := seen[card.Plugin]; ok && !previous.cards[key] {
				changed = true
			}
		}
		for name, state := range next {
			seen[name] = state
		}
		if changed {
			notify()
		}
	}
}
