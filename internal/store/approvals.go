package store

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// RoleScript is the output of a script that ran before a model call (US-6).
const RoleScript Role = "script"

type approvalsFile struct {
	V       int               `json:"v"`
	Scripts map[string]string `json:"scripts"` // script name -> approved sha256
}

// LoadApprovals reads a moon's approved script hashes; a missing file is none.
func (s *Store) LoadApprovals(moon string) (map[string]string, error) {
	b, err := os.ReadFile(filepath.Join(s.moonDir(moon), "scripts.lock.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var f approvalsFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	if f.Scripts == nil {
		f.Scripts = map[string]string{}
	}
	return f.Scripts, nil
}

// SaveApprovals writes a moon's approved script hashes atomically.
func (s *Store) SaveApprovals(moon string, approved map[string]string) error {
	b, err := json.MarshalIndent(approvalsFile{V: Version, Scripts: approved}, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := s.moonDir(moon)
	if err := s.ensure(dir); err != nil {
		return err
	}
	tmp := filepath.Join(dir, "scripts.lock.json.tmp")
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "scripts.lock.json"))
}
