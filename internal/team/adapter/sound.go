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
func (c Config) AssignmentUpdates() func(team.Listing) {
	if c.Sound == "" || c.Sound == "off" {
		return nil
	}
	return assignmentUpdates(func() { go c.PlaySound("reviews.updated") })
}

func assignmentUpdates(notify func()) func(team.Listing) {
	var mu sync.Mutex
	var seen map[[3]string]bool
	return func(list team.Listing) {
		mu.Lock()
		defer mu.Unlock()
		next := map[[3]string]bool{}
		changed := false
		for _, card := range list.Reviews {
			if card.State != "assigned" {
				// A source card can disappear while its local review is open.
				// Keep its revision so finishing does not sound like a new assignment.
				if card.SourceID != "" && card.Plugin != "" {
					next[[3]string{card.Plugin, card.SourceID, card.Head}] = true
				}
				continue
			}
			key := [3]string{card.Plugin, card.ID, card.Head}
			next[key] = true
			if seen != nil && !seen[key] {
				changed = true
			}
		}
		if len(list.Errors) > 0 {
			// A partial response must not make all assignments look new on recovery.
			for key := range seen {
				next[key] = true
			}
		}
		if seen == nil && len(list.Errors) > 0 {
			return
		}
		seen = next
		if changed {
			notify()
		}
	}
}
