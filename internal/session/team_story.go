package session

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

type StoryScenario struct {
	Condition string `json:"condition"`
	Result    string `json:"result"`
}

type StoryComparison struct {
	Before string `json:"before"`
	After  string `json:"after"`
}

type StoryScreenshots struct {
	Before string    `json:"before"`
	After  string    `json:"after"`
	Focus  []float64 `json:"focus,omitempty"`
}

// MarshalJSON binds feedback to the displayed pair, including stories loaded
// from older sessions. Never trust a revision supplied by a guide author.
func (s StoryScreenshots) MarshalJSON() ([]byte, error) {
	type pair StoryScreenshots
	hash := sha256.New()
	fmt.Fprintf(hash, "%d:%s%s", len(s.Before), s.Before, s.After)
	return json.Marshal(struct {
		pair
		Revision string `json:"revision"`
	}{pair(s), hex.EncodeToString(hash.Sum(nil))})
}
