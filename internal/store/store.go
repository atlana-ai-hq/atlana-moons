// Package store keeps what the app writes about moons: an append-only JSONL
// turn log and a small state file per moon, under a state folder such as
// ./.moons/state or ~/.local/share/atlana-moons. Folders are 0700 and files
// 0600, because logs can hold code and secrets the moons have seen.
package store

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"path"
	"sync"
	"time"
)

// Version is written in every record as `v`.
const Version = 1

// Role of a log record.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleSummary   Role = "summary" // a compaction of the turns before it
	RoleSystem    Role = "system"  // notes such as a cancelled turn
)

// Usage is the token count recorded with a turn.
type Usage struct {
	In      int     `json:"in"`
	Out     int     `json:"out"`
	Cached  int     `json:"cached,omitempty"`
	CostUSD float64 `json:"cost_usd,omitempty"`
	// Estimated marks counts guessed because the server sent none (US-15).
	Estimated bool `json:"estimated,omitempty"`
	// Model answered the turn when the moon has backup models; Tried holds
	// the models that failed first, included in the counts above (US-22).
	Model string  `json:"model,omitempty"`
	Tried []Usage `json:"tried,omitempty"`
}

// Record is one line of a moon's log.jsonl.
type Record struct {
	V         int       `json:"v"`
	TS        time.Time `json:"ts"`
	SessionID string    `json:"session_id"`
	Role      Role      `json:"role"`
	Text      string    `json:"text"`
	Usage     *Usage    `json:"usage,omitempty"`
}

// State is a moon's state.json.
type State struct {
	V                 int    `json:"v"`
	SessionID         string `json:"session_id"`
	RollingSummary    string `json:"rolling_summary,omitempty"`
	TokensIn          int    `json:"tokens_in"`
	TokensOut         int    `json:"tokens_out"`
	ProviderSessionID string `json:"provider_session_id,omitempty"`
	// TotalLimit is a person's raise of the moon's total budget, a task's
	// (deterministic-first US-4); 0 keeps the configured one, -1 is none.
	TotalLimit int `json:"total_limit,omitempty"`
}

// Store writes under Dir.
type Store struct {
	Dir string
	// Flat keeps one moon's files right in Dir instead of moons/<name>/:
	// a task's store, .moons/state/tasks/<id>/ (US-38).
	Flat bool
	mu   sync.Mutex
}

// New returns a store rooted at dir.
func New(dir string) *Store { return &Store{Dir: dir} }

// moonFile is a moon's file, relative to the state folder.
func (s *Store) moonFile(name, file string) string {
	if s.Flat {
		return file
	}
	return path.Join("moons", name, file)
}

// Append writes one record as one line, with a single write call.
func (s *Store) Append(moon string, r Record) error {
	r.V = Version
	if r.TS.IsZero() {
		r.TS = time.Now().UTC()
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appendFile(s.moonFile(moon, "log.jsonl"), b)
}

// Log reads a moon's records. A line that doesn't parse (for example a last
// line cut by a crash) is skipped; unknown fields are ignored.
func (s *Store) Log(moon string) ([]Record, error) {
	b, err := s.readFile(s.moonFile(moon, "log.jsonl"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Record
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64*1024), 64*1024*1024)
	for sc.Scan() {
		var r Record
		if json.Unmarshal(sc.Bytes(), &r) == nil && r.Role != "" {
			out = append(out, r)
		}
	}
	return out, sc.Err()
}

// LoadState reads a moon's state; a missing file is a zero state.
func (s *Store) LoadState(moon string) (State, error) {
	var st State
	b, err := s.readFile(s.moonFile(moon, "state.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	return st, json.Unmarshal(b, &st)
}

// SaveState writes a moon's state atomically.
func (s *Store) SaveState(moon string, st State) error {
	st.V = Version
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.replaceFile(s.moonFile(moon, "state.json"), append(b, '\n'))
}
