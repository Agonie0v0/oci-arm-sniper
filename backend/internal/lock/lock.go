// Package lock provides a cross-platform exclusive, non-blocking OS file lock
// used to prevent multiple oci-arm-sniper instances from sharing the same data directory.
package lock

import (
	"fmt"
	"os"
	"strconv"
)

// FileLock holds an open OS-level exclusive lock on a file path.
// Always call Release when the process finishes or no longer needs the lock.
type FileLock struct {
	file *os.File
	path string
}

// Path returns the filesystem path of the lock file.
func (l *FileLock) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

func writePID(f *os.File) error {
	if err := f.Truncate(0); err != nil {
		return fmt.Errorf("truncate lock file: %w", err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		return fmt.Errorf("seek lock file: %w", err)
	}
	if _, err := f.WriteString(strconv.Itoa(os.Getpid()) + "\n"); err != nil {
		return fmt.Errorf("write pid to lock file: %w", err)
	}
	return f.Sync()
}
