package store

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// ChannelKind is what a channel record carries.
type ChannelKind string

const (
	KindGoal          ChannelKind = "goal"
	KindSummary       ChannelKind = "summary"
	KindMessage       ChannelKind = "message"
	KindGroupDecision ChannelKind = "group_decision" // US-9
	KindGroupProposal ChannelKind = "group_proposal" // US-14
)

// ChannelRecord is one line of channels/<name>.jsonl.
type ChannelRecord struct {
	V       int         `json:"v"`
	TS      time.Time   `json:"ts"`
	From    string      `json:"from"`
	Kind    ChannelKind `json:"kind"`
	Text    string      `json:"text"`
	GroupID string      `json:"group_id,omitempty"`
	// Proposal is set on KindGroupProposal records. A proposal's later
	// status (approved, rejected) is a new record with the same ID.
	Proposal *Proposal `json:"proposal,omitempty"`
}

// ProposalStatus is where a group proposal stands.
type ProposalStatus string

const (
	ProposalPending  ProposalStatus = "pending"
	ProposalApproved ProposalStatus = "approved"
	ProposalRejected ProposalStatus = "rejected"
	ProposalDropped  ProposalStatus = "dropped"
)

// Proposal is a moon asking for a group (US-14). Its text is untrusted
// content: nothing opens until the user approves it.
type Proposal struct {
	ID      string         `json:"id"`
	From    string         `json:"from"`
	Topic   string         `json:"topic"`
	Members []string       `json:"members"`
	Status  ProposalStatus `json:"status"`
	Note    string         `json:"note,omitempty"` // dropped members, why it was dropped
}

// ChannelSummary is channels/<name>.summary.json: the rolling summary of
// every message up to and including UptoTS.
type ChannelSummary struct {
	V      int       `json:"v"`
	UptoTS time.Time `json:"upto_ts"`
	Text   string    `json:"text"`
	Tokens int       `json:"tokens"`
}

// channelFile maps "#frontend" to channels/frontend<ext>. Callers validate
// the name (moonspec's pattern keeps it to [a-z0-9-]).
func (s *Store) channelFile(name, ext string) string {
	if len(name) > 0 && name[0] == '#' {
		name = name[1:]
	}
	return filepath.Join(s.Dir, "channels", name+ext)
}

// AppendChannel writes one channel record as one line, with a single write call.
func (s *Store) AppendChannel(channel string, r ChannelRecord) error {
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
	if err := s.ensure(filepath.Join(s.Dir, "channels")); err != nil {
		return err
	}
	f, err := os.OpenFile(s.channelFile(channel, ".jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// ChannelLog reads a channel's records; broken lines are skipped.
func (s *Store) ChannelLog(channel string) ([]ChannelRecord, error) {
	b, err := os.ReadFile(s.channelFile(channel, ".jsonl"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []ChannelRecord
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64*1024), 64*1024*1024)
	for sc.Scan() {
		var r ChannelRecord
		if json.Unmarshal(sc.Bytes(), &r) == nil && r.Kind != "" {
			out = append(out, r)
		}
	}
	return out, sc.Err()
}

// LoadChannelSummary reads a channel's rolling summary; missing is zero.
func (s *Store) LoadChannelSummary(channel string) (ChannelSummary, error) {
	var cs ChannelSummary
	b, err := os.ReadFile(s.channelFile(channel, ".summary.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return cs, nil
	}
	if err != nil {
		return cs, err
	}
	return cs, json.Unmarshal(b, &cs)
}

// SaveChannelSummary writes a channel's rolling summary atomically.
func (s *Store) SaveChannelSummary(channel string, cs ChannelSummary) error {
	cs.V = Version
	b, err := json.MarshalIndent(cs, "", "  ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensure(filepath.Join(s.Dir, "channels")); err != nil {
		return err
	}
	path := s.channelFile(channel, ".summary.json")
	if err := os.WriteFile(path+".tmp", append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// ChannelUsage is one channel summary refresh's token use, charged to the
// moon that read the channel (channels/<name>.usage.jsonl, US-13).
type ChannelUsage struct {
	V     int       `json:"v"`
	TS    time.Time `json:"ts"`
	Moon  string    `json:"moon"`
	Usage Usage     `json:"usage"`
}

// AppendChannelUsage records a summary refresh's usage as one line.
func (s *Store) AppendChannelUsage(channel string, r ChannelUsage) error {
	r.V = Version
	if r.TS.IsZero() {
		r.TS = time.Now().UTC()
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensure(filepath.Join(s.Dir, "channels")); err != nil {
		return err
	}
	f, err := os.OpenFile(s.channelFile(channel, ".usage.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
