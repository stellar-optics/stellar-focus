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
	_ = f.Sync()
}
