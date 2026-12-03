package cliproc

import (
	"fmt"
	"os"
)

// RunDir makes a fresh, empty 0700 folder for one CLI run inside parent,
// which is created 0700 if missing and must be a real folder (not a link)
// that only the user can enter. parent "" uses os.TempDir() (tests and
// callers without a state dir).
func RunDir(parent, pattern string) (string, error) {
	if parent != "" {
		if err := os.MkdirAll(parent, 0o700); err != nil {
			return "", err
		}
		fi, err := os.Lstat(parent)
		if err != nil {
			return "", err
		}
		if !fi.IsDir() {
			return "", fmt.Errorf("%s is not a real folder", parent)
		}
		if fi.Mode().Perm() != 0o700 {
			if err := os.Chmod(parent, 0o700); err != nil {
				return "", err
			}
		}
		if err := checkOwner(fi); err != nil {
			return "", fmt.Errorf("%s: %w", parent, err)
		}
	}
	return os.MkdirTemp(parent, pattern) // MkdirTemp makes it 0700
}
