package adapter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/daemon"
	"github.com/tomasz-tomczyk/crit/internal/session"
	"github.com/tomasz-tomczyk/crit/internal/team"
	"github.com/tomasz-tomczyk/crit/internal/teamaccess"
	"github.com/tomasz-tomczyk/crit/internal/userdirs"
)

var ErrFinishRange = errors.New("this round already has a Finish for another range")

type LocalStore struct {
	Home string
}

// Only connect to loopback addresses from the local daemon registry.
func localReviewURL(host string, port int) string {
	if host == "" || host == "localhost" {
		host = "127.0.0.1"
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() || port < 1 || port > 65535 {
		return ""
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port))
}

func (s LocalStore) Live(ctx context.Context) ([]team.Card, error) {
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	var cards []team.Card
	for _, live := range daemon.LiveSessions(s.Home) {
		entry := live.Entry
		base := localReviewURL(entry.Host, entry.Port)
		if base == "" {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/team/card", nil)
		if err != nil {
			continue
		}
		resp, err := teamaccess.Client(client, entry.CWD, entry.Port).Do(req)
		if err != nil {
			continue
		}
		var card team.Card
		err = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&card)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK || card.ID != live.Key ||
			card.Started.Format(time.RFC3339Nano) != entry.StartedAt {
			continue
		}
		view := ""
		if card.AgentGuide == "ready" {
			view = "/#story"
		}
		card.URL = teamaccess.Find(s.Home, entry.CWD).BrowserURL(base, view)
		receipt, err := s.Read(card.ID, card.Generation, card.Round)
		if err == nil && receipt.Base == card.Base && receipt.Head == card.Head {
			card.State = "finished"
			card.Verdict = verdict(receipt)
			card.Started = receipt.CompletedAt
		}
		cards = append(cards, card)
	}
	return cards, ctx.Err()
}

func (s LocalStore) completionPath(key, generation string, round int) (string, error) {
	if !daemon.ValidSessionKey(key) || generation == "" || round <= 0 {
		return "", errors.New("invalid session, generation or round")
	}
	if _, err := time.Parse(time.RFC3339Nano, generation); err != nil {
		return "", errors.New("invalid session generation")
	}
	sum := sha256.Sum256([]byte(generation))
	return filepath.Join(userdirs.StateDir(s.Home), "team-finish", key,
		fmt.Sprintf("%s-%d.json", hex.EncodeToString(sum[:16]), round)), nil
}

func (s LocalStore) Save(receipt team.Completion) (bool, error) {
	path, err := s.completionPath(receipt.Session, receipt.Generation, receipt.Round)
	if err != nil {
		return false, err
	}
	if prior, err := readCompletion(path); err == nil {
		if prior.Base != receipt.Base || prior.Head != receipt.Head {
			return false, ErrFinishRange
		}
		return false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	payload, err := json.Marshal(receipt)
	if err != nil {
		return false, err
	}
	if err := session.AtomicWriteFile(path, payload, 0o600); err != nil {
		return false, err
	}
	return true, nil
}

func (s LocalStore) Read(key, generation string, round int) (team.Completion, error) {
	path, err := s.completionPath(key, generation, round)
	if err != nil {
		return team.Completion{}, err
	}
	return readCompletion(path)
}

// LegacyFinish locates a sealed Team .2 result using the persisted discussions.
// The old format could reuse a session ID and round after approval cleanup.
func (s LocalStore) LegacyFinish(card team.Card, review session.CritJSON, followsHead bool) (team.Completion, bool) {
	if !daemon.ValidSessionKey(card.ID) {
		return team.Completion{}, false
	}
	dir := filepath.Join(userdirs.StateDir(s.Home), "team-finish", card.ID)
	entries, _ := os.ReadDir(dir)
	threads := legacyThreadKeys(review)
	var latest team.Completion
	for _, entry := range entries {
		if entry.IsDir() || !receiptName.MatchString(entry.Name()) {
			continue
		}
		prior, err := readCompletion(filepath.Join(dir, entry.Name()))
		if err == nil && prior.Session == card.ID && prior.Round == card.Round && prior.Base == card.Base &&
			prior.CompletedAt.After(latest.CompletedAt) && legacyDiscussionsMatch(prior, card.Head, threads, followsHead) {
			latest = prior
		}
	}
	return latest, !latest.CompletedAt.IsZero()
}

type legacyThreadKey struct {
	path, id, createdAt, head string
}

func legacyThreadKeys(review session.CritJSON) map[legacyThreadKey]bool {
	threads := map[legacyThreadKey]bool{}
	for _, comment := range review.ReviewComments {
		if !comment.CarriedForward && comment.ID != "" {
			threads[legacyThreadKey{id: comment.ID, createdAt: comment.CreatedAt, head: comment.HeadSHA}] = true
		}
	}
	for path, file := range review.Files {
		for _, comment := range file.Comments {
			if !comment.CarriedForward && comment.ID != "" {
				threads[legacyThreadKey{path: path, id: comment.ID, createdAt: comment.CreatedAt, head: comment.HeadSHA}] = true
			}
		}
	}
	return threads
}

func legacyDiscussionsMatch(prior team.Completion, head string, current map[legacyThreadKey]bool, followsHead bool) bool {
	if prior.Head != head && !followsHead {
		return false
	}
	var review session.CritJSON
	if json.Unmarshal(prior.Review, &review) != nil {
		return false
	}
	saved := legacyThreadKeys(review)
	if len(saved) == 0 {
		// An empty set or a set imported from previous reviews can be
		// recreated by a new Team .2 review of the same range.
		return false
	}
	hasOldHead := false
	for thread := range saved {
		if !current[thread] {
			return false
		}
		hasOldHead = hasOldHead || thread.head == prior.Head
	}
	return prior.Head == head || hasOldHead
}

func readCompletion(path string) (team.Completion, error) {
	var receipt team.Completion
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &receipt)
	}
	return receipt, err
}

func verdict(receipt team.Completion) string {
	var result struct {
		Approved *bool  `json:"approved"`
		Feedback string `json:"feedback_source"`
	}
	if json.Unmarshal(receipt.Result, &result) != nil || result.Approved == nil {
		return ""
	}
	if *result.Approved {
		return "approved"
	}
	if result.Feedback == "chat" {
		return "discussed"
	}
	return "changes_requested"
}

func (s LocalStore) Recent(limit int) ([]team.Card, error) {
	files, err := filepath.Glob(filepath.Join(userdirs.StateDir(s.Home), "team-finish", "*", "*.json"))
	if err != nil {
		return nil, err
	}
	type candidate struct {
		path string
		when time.Time
	}
	candidates := make([]candidate, 0, len(files))
	for _, path := range files {
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() {
			candidates = append(candidates, candidate{path, info.ModTime()})
		}
	}
	slices.SortFunc(candidates, func(a, b candidate) int { return b.when.Compare(a.when) })
	var cards []team.Card
	for _, item := range candidates {
		if len(cards) >= limit {
			break
		}
		receipt, err := readCompletion(item.path)
		if err != nil {
			continue
		}
		cards = append(cards, team.Card{
			ID: receipt.Session, Round: receipt.Round, AgentTurns: receipt.AgentTurns, Generation: receipt.Generation, Base: receipt.Base, Head: receipt.Head,
			Verdict: verdict(receipt), Track: receipt.Track, SourceBase: receipt.SourceBase, Stack: receipt.Stack,
			Project: receipt.Project, Plugin: receipt.Plugin, SourceID: receipt.SourceID,
			Title: receipt.Title, Kind: receipt.Kind, Started: receipt.CompletedAt, State: "finished",
		})
	}
	return cards, nil
}

// Previous returns the last saved round for this provider and exact reviewed
// range. A matching commit in another project never supplies its discussions.
func (s LocalStore) Previous(track, base, head string) (team.Completion, bool) {
	if track == "" || !team.ValidCommit(base) || !team.ValidCommit(head) {
		return team.Completion{}, false
	}
	paths, _ := filepath.Glob(filepath.Join(userdirs.StateDir(s.Home), "team-finish", "*", "*.json"))
	var best team.Completion
	for _, path := range paths {
		entry, err := readCompletion(path)
		if err == nil && entry.Track == track && entry.Head == head &&
			(entry.SourceBase == base || (entry.SourceBase == "" && entry.Base == base)) &&
			entry.CompletedAt.After(best.CompletedAt) {
			best = entry
		}
	}
	return best, !best.CompletedAt.IsZero()
}
