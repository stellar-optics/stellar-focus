//go:build windows

package atomicwrite

// syncDir is a no-op on Windows, where directories cannot be synced this way.
func syncDir(string) {}
