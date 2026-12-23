package adapter

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tomasz-tomczyk/crit/internal/session"
	"github.com/tomasz-tomczyk/crit/internal/team"
)

func TestTeamFinishReceiptIsRevisionBound(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	store := LocalStore{Home: home}
	receipt := team.Completion{
		Session: "0123abcdef45", Generation: "2026-01-01T10:00:00Z", Round: 1,
		Track: "project-a", Base: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Head: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", CompletedAt: time.Now(),
		Result: json.RawMessage(`{"approved":false}`), Review: json.RawMessage(`{"files":{}}`),
	}
	if created, err := store.Save(receipt); err != nil || !created {
		t.Fatalf("could not save receipt: %v", err)
	}
	if duplicate, err := store.Save(receipt); err != nil || duplicate {
		t.Fatalf("duplicate written: %v", err)
	}
	if _, found := store.Previous("project-b", receipt.Base, receipt.Head); found {
		t.Fatal("found a receipt from another project")
	}
	conflicting := receipt
	conflicting.Head = "cccccccccccccccccccccccccccccccccccccccc"
	if _, err := store.Save(conflicting); !errors.Is(err, ErrFinishRange) {
		t.Fatalf("changed range overwrote previous Finish: %v", err)
	}
	conflicting.Round++
	conflicting.CompletedAt = time.Now().Add(time.Minute)
	if _, err := store.Save(conflicting); err != nil {
		t.Fatal(err)
	}
	actual, found := store.Previous(receipt.Track, receipt.Base, receipt.Head)
	if !found || string(actual.Result) != string(receipt.Result) {
		t.Fatalf("missing finish result: %#v", actual)
	}
}

func TestLegacyFinishRequiresTheSamePersistedRevision(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	store := LocalStore{Home: home}
	receipt := team.Completion{
		Session: "0123abcdef45", Generation: "2026-01-01T10:00:00Z", Round: 2,
		Base:        "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Head:        "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		CompletedAt: time.Now().UTC(),
	}
	oldReview := session.CritJSON{ReviewComments: []session.Comment{
		{ID: "r_example", CreatedAt: "2026-01-01T10:01:00Z", HeadSHA: receipt.Head},
	}}
	var err error
	receipt.Review, err = json.Marshal(oldReview)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Save(receipt); err != nil {
		t.Fatal(err)
	}
	card := team.Card{ID: receipt.Session, Round: receipt.Round, Base: receipt.Base, Head: receipt.Head}
	if found, ok := store.LegacyFinish(card, oldReview, false); !ok || found.Generation != receipt.Generation {
		t.Fatal("could not restore the matching sealed round")
	}
	differentSession := card
	differentSession.ID = "5432abcdef10"
	if _, ok := store.LegacyFinish(differentSession, oldReview, false); ok {
		t.Fatal("reused a receipt for a different session")
	}
	differentBase := card
	differentBase.Base = "cccccccccccccccccccccccccccccccccccccccc"
	if _, ok := store.LegacyFinish(differentBase, oldReview, false); ok {
		t.Fatal("reused a receipt for a different base")
	}
	differentRound := card
	differentRound.Round++
	if _, ok := store.LegacyFinish(differentRound, oldReview, false); ok {
		t.Fatal("reused a receipt for a different round")
	}
	card.Head = "cccccccccccccccccccccccccccccccccccccccc"
	if _, ok := store.LegacyFinish(card, oldReview, false); ok {
		t.Fatal("reused a receipt for a different head")
	}
	if _, ok := store.LegacyFinish(card, oldReview, true); !ok {
		t.Fatal("lost the original receipt when a symbolic head moved")
	}
}

func TestLegacyFinishDoesNotCloseADifferentDiscussion(t *testing.T) {
	const oldHead = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	card := team.Card{Head: oldHead}
	newReview := session.CritJSON{ReviewComments: []session.Comment{
		{ID: "r_new", CreatedAt: "2026-01-01T10:02:00Z", HeadSHA: oldHead},
	}}
	approved := team.Completion{Head: card.Head, Result: json.RawMessage(`{"approved":true}`),
		Review: json.RawMessage(`{"files":{}}`)}
	if legacyDiscussionsMatch(approved, card.Head, legacyThreadKeys(newReview), false) {
		t.Fatal("an earlier approval matched a newly written review")
	}
	if legacyDiscussionsMatch(approved, card.Head, legacyThreadKeys(session.CritJSON{}), false) {
		t.Fatal("an empty legacy review was treated as the earlier approval")
	}
	approved.Result = json.RawMessage(`{"approved":false,"feedback_source":"chat"}`)
	if legacyDiscussionsMatch(approved, card.Head, legacyThreadKeys(session.CritJSON{}), false) {
		t.Fatal("an empty legacy review was treated as the earlier chat-only Finish")
	}
	imported := json.RawMessage(`{"review_comments":[{"id":"r_first","carried_forward":true}]}`)
	var importedReview session.CritJSON
	if err := json.Unmarshal(imported, &importedReview); err != nil {
		t.Fatal(err)
	}
	if legacyDiscussionsMatch(team.Completion{Head: card.Head, Review: imported}, card.Head, legacyThreadKeys(importedReview), false) {
		t.Fatal("a review that reimported old threads was treated as finished")
	}
	sealed := team.Completion{Head: card.Head, Review: json.RawMessage(`{"review_comments":[{"id":"r_first","created_at":"2026-01-01T10:01:00Z"}]}`)}
	if legacyDiscussionsMatch(sealed, card.Head, legacyThreadKeys(newReview), false) {
		t.Fatal("an unrelated discussion matched the sealed review")
	}
	newReview.ReviewComments = append(newReview.ReviewComments, session.Comment{
		ID: "r_first", CreatedAt: "2026-01-01T10:01:00Z",
		Replies: []session.Reply{{ID: "rp_new", Body: "Included the new opening time."}},
	})
	if !legacyDiscussionsMatch(sealed, card.Head, legacyThreadKeys(newReview), false) {
		t.Fatal("a reply added after Finish hid the earlier receipt")
	}
}

func TestTeamPrunesOnlyExpiredState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	store := LocalStore{Home: home}
	old := time.Now().Add(-40 * 24 * time.Hour)
	receipt := team.Completion{Session: "0123abcdef45", Generation: "2026-01-01T10:00:00Z", Round: 1, CompletedAt: old}
	if _, err := store.Save(receipt); err != nil {
		t.Fatal(err)
	}
	path, err := store.completionPath(receipt.Session, receipt.Generation, receipt.Round)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, "crit", "team-snapshots")
	expired := filepath.Join(root, "00112233445566778899001122334455")
	fresh := filepath.Join(root, "11223344556677889900112233445566")
	for _, dir := range []string{expired, fresh} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(expired, old, old); err != nil {
		t.Fatal(err)
	}
	before := time.Now().AddDate(0, 0, -30)
	preview, err := store.Prune(before, false)
	if err != nil || preview.Receipts != 1 || preview.Snapshots != 1 {
		t.Fatalf("unexpected preview: %+v %v", preview, err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Prune(before, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{path, expired} {
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expired entry still exists: %v", err)
		}
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("fresh snapshot removed: %v", err)
	}
}
