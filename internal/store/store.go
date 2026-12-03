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
	"os"
	"path/filepath"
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
}

// Store writes under Dir.
type Store struct {
	Dir string
	mu  sync.Mutex
}

// New returns a store rooted at dir.
func New(dir string) *Store { return &Store{Dir: dir} }

func (s *Store) moonDir(name string) string { return filepath.Join(s.Dir, "moons", name) }

func (s *Store) ensure(dir string) error { return os.MkdirAll(dir, 0o700) }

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
	dir := s.moonDir(moon)
	if err := s.ensure(dir); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "log.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Log reads a moon's records. A line that doesn't parse (for example a last
// line cut by a crash) is skipped; unknown fields are ignored.
func (s *Store) Log(moon string) ([]Record, error) {
	b, err := os.ReadFile(filepath.Join(s.moonDir(moon), "log.jsonl"))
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
	b, err := os.ReadFile(filepath.Join(s.moonDir(moon), "state.json"))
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
	dir := s.moonDir(moon)
	if err := s.ensure(dir); err != nil {
		return err
	}
	tmp := filepath.Join(dir, "state.json.tmp")
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "state.json"))
}
