//go:build !unix

package store

import (
	"errors"
	"os"
)

const noFollow = 0

// checkSingleRegular fstats f and requires a regular file.
func checkSingleRegular(f *os.File) error {
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	return nil
}
