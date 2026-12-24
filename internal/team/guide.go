package team

type GuideHunk struct {
	Path     string `json:"file_path"`
	OldStart int    `json:"old_start"`
}

// GuideDetail holds visible evidence only. Story generators still receive the
// unchanged GuideRequest protocol without these extra details.
type GuideDetail struct {
	Ref        GuideHunk   `json:"ref"`
	Added      int         `json:"added"`
	Removed    int         `json:"removed"`
	Comparison *Comparison `json:"comparison,omitempty"`
}

type GuideRequest struct {
	Title            string      `json:"title"`
	Base             string      `json:"base"`
	Head             string      `json:"head"`
	ScopeFingerprint string      `json:"scope_fingerprint"`
	Hunks            []GuideHunk `json:"hunks"`
	Diff             string      `json:"diff"`
}

type Guide struct {
	Base     string         `json:"base_sha,omitempty"`
	Head     string         `json:"head_sha,omitempty"`
	Scope    string         `json:"scope_fingerprint"`
	Prologue GuidePrologue  `json:"prologue"`
	Chapters []GuideChapter `json:"chapters"`
}

type GuidePrologue struct {
	Title    string   `json:"title"`
	Overview string   `json:"overview"`
	Changes  []string `json:"key_changes"`
	Risks    []string `json:"risks"`
}

type Comparison struct {
	Before string `json:"before"`
	After  string `json:"after"`
}

type GuideChapter struct {
	Summary    string      `json:"summary"`
	Comparison *Comparison `json:"comparison,omitempty"`
	ID         string      `json:"id"`
	Title      string      `json:"title"`
	Hunks      []GuideHunk `json:"hunk_refs"`
}

// GuideThread omits private discussion text. File and line details are used
// locally only to verify an exact old-side anchor in the follow-up diff.
type GuideThread struct {
	ID         string     `json:"id"`
	Resolved   bool       `json:"resolved"`
	Anchor     *GuideHunk `json:"anchor,omitempty"`
	Path       string     `json:"-"`
	Start, End int        `json:"-"`
}
