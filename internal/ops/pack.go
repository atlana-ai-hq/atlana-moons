package ops

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// A pack is a set of operations that run a project's own code through a
// toolchain (docs/adr/0002-developer-packs.md). It stays off until a person
// turns it on for the project, and is off again when its definitions or the
// toolchain's program change.

// PackStore keeps what a person approved, outside the project
// (scripts.UserApprovals).
type PackStore interface {
	LoadApprovals(owner string) (map[string]string, error)
	SaveApprovals(owner string, approved map[string]string) error
}

// packOwner is the packs' entry in the store. No moon can have this name.
const packOwner = "_packs"

// PackLockFile is the store's file for packs.
const PackLockFile = "packs.lock.json"

// Pack is a pack as it would run now.
type Pack struct {
	ID       string
	Program  string   // the toolchain's program, as found on PATH
	Commands []string // what it runs, with the default input
	Digest   string   // of the definitions, the commands and the program's file
}

// Packs lists the packs there are.
func Packs() []string { return []string{GoPack} }

// Pack describes pack id and works out its digest.
func (d Deps) Pack(id string) (Pack, error) {
	if id != GoPack {
		return Pack{}, errors.New(i18n.Sprintf("there is no pack %q", id))
	}
	prog, err := d.LookPath("go")
	if err != nil {
		return Pack{}, &Error{CodeMissingDependency, i18n.T("go isn't installed or isn't on PATH")}
	}
	sum, err := fileDigest(prog)
	if err != nil {
		return Pack{}, &Error{CodeMissingDependency, err.Error()}
	}
	list, err := d.goOps()
	if err != nil {
		return Pack{}, err
	}
	p := Pack{ID: id, Program: prog, Commands: goCommands()}
	parts := append([]string{id, sum}, p.Commands...)
	for _, op := range list {
		parts = append(parts, op.Digest())
	}
	b, _ := json.Marshal(parts)
	p.Digest = digest(b)
	return p, nil
}

// PackEnabled reports whether a person turned on p, exactly as it is now.
func (d Deps) PackEnabled(p Pack) (bool, error) {
	if d.Packs == nil {
		return false, nil
	}
	m, err := d.Packs.LoadApprovals(packOwner)
	return err == nil && p.Digest != "" && m[p.ID] == p.Digest, err
}

// EnablePack records that a person approved p. Only call it with their answer.
func (d Deps) EnablePack(p Pack) error { return d.setPack(p.ID, p.Digest) }

// DisablePack turns a pack off.
func (d Deps) DisablePack(id string) error { return d.setPack(id, "") }

func (d Deps) setPack(id, digest string) error {
	m, err := d.Packs.LoadApprovals(packOwner)
	if err != nil {
		return err
	}
	m = maps.Clone(m)
	if digest == "" {
		delete(m, id)
	} else {
		m[id] = digest
	}
	return d.Packs.SaveApprovals(packOwner, m)
}

func fileDigest(name string) (string, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
