// Package atomicwrite writes files without ever leaving a truncated
// replacement behind: data goes to a temporary file in the same directory,
// is flushed to disk, and is then renamed over the destination.
//
// Permissions are passed to the kernel when the temporary file is created,
// so the process umask is honoured the same way os.WriteFile honours it.
package atomicwrite

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// replaceFile is a variable so tests can simulate a failing rename and check
// that the previous file survives.
var replaceFile = replace

// WriteFile writes data to path atomically. Parent directories are created
// when needed. On failure the previous contents of path, if any, are left
// untouched.
func WriteFile(path string, data []byte, perm fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}

	tmp, tmpPath, err := createTemp(dir, perm)
	if err != nil {
		return fmt.Errorf("creating temporary file in %s: %w", dir, err)
	}

	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("syncing %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("closing %s: %w", path, err)
	}

	if err := replaceFile(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replacing %s: %w", path, err)
	}

	// Best effort: syncing the directory makes the rename durable. Some
	// filesystems and Windows do not support directory sync, so a failure
	// here is ignored.
	syncDir(dir)
	return nil
}

// createTemp creates a uniquely named temporary file in dir with perm applied
// through the process umask.
func createTemp(dir string, perm fs.FileMode) (*os.File, string, error) {
	for attempt := 0; attempt < 10000; attempt++ {
		var b [12]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, "", err
		}
		name := filepath.Join(dir, ".focus-tmp-"+hex.EncodeToString(b[:]))
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err == nil {
			return f, name, nil
		}
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return nil, "", err
	}
	return nil, "", fmt.Errorf("could not allocate a temporary file name in %s", dir)
}

// replace renames src over dst. On Windows an existing destination blocks
// os.Rename, so the old file is removed first and the rename retried.
func replace(src, dst string) error {
	err := os.Rename(src, dst)
	if err == nil {
		return nil
	}
	if runtime.GOOS != "windows" {
		return err
	}
	if removeErr := os.Remove(dst); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
		return err
	}
	return os.Rename(src, dst)
}
