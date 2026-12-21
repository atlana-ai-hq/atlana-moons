package scripts

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// LockFile is the name of a moon's script approvals file.
const LockFile = "scripts.lock.json"

// MCPLockFile holds a moon's approved MCP server definitions, and
// EndpointLockFile its approved local API endpoints. They sit beside
// LockFile, so ClearApprovals forgets them too.
const (
	MCPLockFile      = "mcp.lock.json"
	EndpointLockFile = "endpoints.lock.json"
)

// UserApprovals keeps script approvals outside the project tree, under
// <DataDir>/approvals/<projectKey>/<moon>/scripts.lock.json, so a cloned
// repository can't ship its own approvals. Every stored hash carries an
// HMAC made with a per-user key (<DataDir>/approvals/key, 0600); a record
// whose MAC doesn't match is ignored, so a lock copied from another user or
// machine approves nothing.
type UserApprovals struct {
	DataDir string // the user's data dir (cli.Env.DataDir)
	Project string // the project root; its cleaned absolute path is the key
	// File is the lock file name; "" means LockFile (scripts). Use
	// MCPLockFile or EndpointLockFile for the other kinds of approval.
	File string

	mu sync.Mutex
}

type approvalRecord struct {
	Hash string `json:"hash"`
	MAC  string `json:"mac"`
}

type userApprovalsFile struct {
	V       int                       `json:"v"`
	Scripts map[string]approvalRecord `json:"scripts"`
}

// ProjectKey is the sha256 of the cleaned absolute project path.
func ProjectKey(project string) string {
	if abs, err := filepath.Abs(project); err == nil {
		project = abs
	}
	sum := sha256.Sum256([]byte(filepath.Clean(project)))
	return hex.EncodeToString(sum[:])
}

func (u *UserApprovals) root() string { return filepath.Join(u.DataDir, "approvals") }

func (u *UserApprovals) lockName() string {
	if u.File == "" {
		return LockFile
	}
	return u.File
}

func (u *UserApprovals) file(moon string) string {
	return filepath.Join(u.root(), ProjectKey(u.Project), moon, u.lockName())
}

// key returns the per-user MAC key, creating it once.
func (u *UserApprovals) key(create bool) ([]byte, error) {
	p := filepath.Join(u.root(), "key")
	b, err := os.ReadFile(p)
	if err == nil && len(b) >= 32 {
		return b, nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if !create {
		return nil, nil
	}
	if err := os.MkdirAll(u.root(), 0o700); err != nil {
		return nil, err
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) { // another process won the race
		return u.key(false)
	}
	if err != nil {
		return nil, err
	}
	if _, err := f.Write(k); err != nil {
		f.Close()
		return nil, err
	}
	return k, f.Close()
}

func (u *UserApprovals) mac(key []byte, moon, name, hash string) string {
	m := hmac.New(sha256.New, key)
	if u.lockName() != LockFile {
		// Bind the record to its kind, so a record can't move between files.
		fmt.Fprintf(m, "kind\x00%s\x00", u.lockName())
	}
	fmt.Fprintf(m, "v1\x00%s\x00%s\x00%s\x00%s", ProjectKey(u.Project), moon, name, hash)
	return hex.EncodeToString(m.Sum(nil))
}

// LoadApprovals returns the approved hashes whose MAC checks out.
func (u *UserApprovals) LoadApprovals(moon string) (map[string]string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := map[string]string{}
	if u.DataDir == "" {
		return out, nil
	}
	b, err := os.ReadFile(u.file(moon))
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	key, err := u.key(false)
	if err != nil || key == nil {
		return out, err // no key: nothing can be trusted
	}
	var f userApprovalsFile
	if err := json.Unmarshal(b, &f); err != nil {
		return out, nil // a broken file approves nothing
	}
	for name, r := range f.Scripts {
		want := u.mac(key, moon, name, r.Hash)
		if hmac.Equal([]byte(want), []byte(r.MAC)) {
			out[name] = r.Hash
		}
	}
	return out, nil
}

// SaveApprovals writes the approved hashes, each with its MAC.
func (u *UserApprovals) SaveApprovals(moon string, approved map[string]string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.DataDir == "" {
		return errors.New("no data dir for approvals")
	}
	key, err := u.key(true)
	if err != nil {
		return err
	}
	f := userApprovalsFile{V: 1, Scripts: map[string]approvalRecord{}}
	for name, h := range approved {
		f.Scripts[name] = approvalRecord{Hash: h, MAC: u.mac(key, moon, name, h)}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(u.file(moon))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, u.lockName()+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), u.file(moon))
}

// ClearApprovals forgets every stored approval of moon, in every project,
// so a reinstalled or removed moon asks again.
func ClearApprovals(dataDir, moon string) error {
	if dataDir == "" || moon == "" || filepath.Base(moon) != moon {
		return nil
	}
	dirs, err := filepath.Glob(filepath.Join(dataDir, "approvals", "*", moon))
	if err != nil {
		return err
	}
	var errs []error
	for _, d := range dirs {
		errs = append(errs, os.RemoveAll(d))
	}
	return errors.Join(errs...)
}

// Seal is a MAC of b made with the user's key and bound to the project and to
// kind, for a record kept inside the project: one that was edited there, or
// copied from another project, no longer matches.
func (u *UserApprovals) Seal(kind string, b []byte) (string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.DataDir == "" {
		return "", errors.New("no data dir for the key")
	}
	key, err := u.key(true)
	if err != nil {
		return "", err
	}
	if len(key) == 0 {
		return "", errors.New("the key isn't readable yet")
	}
	return u.seal(key, kind, b), nil
}

// Sealed reports whether seal is Seal's answer for b.
func (u *UserApprovals) Sealed(kind string, b []byte, seal string) (bool, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.DataDir == "" {
		return false, nil
	}
	key, err := u.key(false)
	if err != nil || len(key) == 0 {
		return false, err
	}
	return hmac.Equal([]byte(u.seal(key, kind, b)), []byte(seal)), nil
}

func (u *UserApprovals) seal(key []byte, kind string, b []byte) string {
	m := hmac.New(sha256.New, key)
	fmt.Fprintf(m, "seal\x00%s\x00%s\x00", ProjectKey(u.Project), kind)
	m.Write(b)
	return hex.EncodeToString(m.Sum(nil))
}
