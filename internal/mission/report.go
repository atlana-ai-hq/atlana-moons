package mission

import "time"

// ReportRequest asks for a page of a task's last report
// (docs/adr/0012-engineering-views.md, items 16 and 17).
type ReportRequest struct {
	Task   string `json:"task"`
	Offset int    `json:"offset,omitempty"`
	// Version is the one the reader has. If the task reported something else
	// since, the answer is the first page of the new report.
	Version string `json:"version,omitempty"`
}

// ReportPage is a page of a task's last report. Text comes from an agent, with
// known secrets cut out.
type ReportPage struct {
	Task    string `json:"task"`
	Moon    string `json:"moon"`
	Host    string `json:"host,omitempty"` // the worker it ran on; "" for this machine
	Status  string `json:"status"`
	Version string `json:"version,omitempty"` // "" when it hasn't reported
	// At is when it was written; zero when that isn't known.
	At     time.Time `json:"at,omitzero"`
	Offset int       `json:"offset,omitempty"`
	Text   string    `json:"text,omitempty"`
	Next   int       `json:"next,omitempty"`  // Offset of the next page; 0 for none
	Bytes  int       `json:"bytes,omitempty"` // of the whole report
	// Partial is set when only the shortened report moons keeps is left.
	Partial  bool `json:"partial,omitempty"`
	Redacted bool `json:"redacted,omitempty"` // a secret was hidden
}
