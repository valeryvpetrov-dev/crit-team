package session

type StoryScenario struct {
	Condition string `json:"condition"`
	Result    string `json:"result"`
}

type StoryComparison struct {
	Before string `json:"before"`
	After  string `json:"after"`
}

type StoryScreenshots struct {
	Revision string    `json:"revision,omitempty"` // computed at ingest, never supplied by the editor
	Before   string    `json:"before"`
	After    string    `json:"after"`
	Focus    []float64 `json:"focus,omitempty"`
}
