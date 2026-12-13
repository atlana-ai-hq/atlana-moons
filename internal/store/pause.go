package store

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"time"
)

// Pause is a moon's pause.json (US-28): while the file is there, the moon
// starts no turn. It is a file of its own, not a field of state.json, because
// a running app rewrites state.json while `moons pause` runs elsewhere.
type Pause struct {
	V       int       `json:"v"`
	By      string    `json:"by"` // "user" or "watcher"
	Reason  string    `json:"reason,omitempty"`
	AlertID string    `json:"alert_id,omitempty"`
	TS      time.Time `json:"ts"`
}

// Pause pauses a moon; a pause already there is replaced.
func (s *Store) Pause(moon string, p Pause) error {
	p.V = Version
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.replaceFile(s.moonFile(moon, "pause.json"), append(b, '\n'))
}

// Paused reports whether a moon is paused. A file that can't be read still
// means paused: only Resume ends a pause.
func (s *Store) Paused(moon string) (Pause, bool) {
	b, err := ReadFile(s.Dir, s.moonFile(moon, "pause.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return Pause{}, false
	}
	var p Pause
	if err == nil {
		_ = json.Unmarshal(b, &p)
	}
	return p, true
}

// Resume ends a pause; was is false when there was none.
func (s *Store) Resume(moon string) (was bool, err error) {
	if _, ok := s.Paused(moon); !ok {
		return false, nil
	}
	r, err := s.root()
	if err != nil {
		return true, err
	}
	defer r.Close()
	return true, r.Remove(s.moonFile(moon, "pause.json"))
}

// ReadFile reads rel (slash separated) inside the state folder dir through an
// os.Root. It doesn't create the folder.
func ReadFile(dir, rel string) ([]byte, error) {
	if _, err := os.Lstat(dir); err != nil {
		return nil, err
	}
	return (&Store{Dir: dir}).readFile(rel)
}
