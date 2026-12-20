//go:build !windows

package atomicwrite

import "os"

// syncDir flushes a directory entry change to disk, best effort.
func syncDir(dir string) {
	f, err := os.Open(dir)
	if err != nil {
		return
	}
	defer f.Close()
	// Best effort: a failed directory sync is ignored.
	if err := f.Sync(); err != nil {
		return
	}
}
