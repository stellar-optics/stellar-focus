package focus

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// windowsReservedNames are device names Windows refuses as file names,
// regardless of extension.
var windowsReservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// ValidatePathName checks that name is a safe relative slash-separated path.
//
// It rejects empty names, NUL bytes, backslashes, absolute paths (including
// Windows drive letters), empty, "." and ".." segments, and Windows reserved
// device names. Both golden fixtures and snapshots use this one validator so
// a name that escapes one directory cannot escape the other.
func ValidatePathName(name string) error {
	if name == "" {
		return fmt.Errorf("path name is empty")
	}
	if strings.ContainsRune(name, 0) {
		return fmt.Errorf("path name %q contains a NUL byte", name)
	}
	if strings.Contains(name, `\`) {
		return fmt.Errorf("path name %q must use '/' separators", name)
	}
	if strings.HasPrefix(name, "/") || filepath.IsAbs(name) {
		return fmt.Errorf("path name %q must be relative", name)
	}
	if hasWindowsVolume(name) {
		return fmt.Errorf("path name %q must be relative", name)
	}
	for _, segment := range strings.Split(name, "/") {
		switch segment {
		case "", ".", "..":
			return fmt.Errorf("path name %q contains an invalid path segment", name)
		}
		if strings.Contains(segment, ":") {
			return fmt.Errorf("path name %q contains an invalid path segment", name)
		}
		if isWindowsReserved(segment) {
			return fmt.Errorf("path name %q uses reserved name %q", name, segment)
		}
	}
	return nil
}

// SafeJoin validates name and joins it onto dir, returning the resulting
// path within dir. Nothing is read or written before validation passes.
func SafeJoin(dir, name string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("directory is empty")
	}
	if err := ValidatePathName(name); err != nil {
		return "", err
	}
	cleaned := path.Clean(name)
	joined := filepath.Join(dir, filepath.FromSlash(cleaned))
	rel, err := filepath.Rel(dir, joined)
	if err != nil {
		return "", fmt.Errorf("path name %q escapes %s: %w", name, dir, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path name %q escapes %s", name, dir)
	}
	return joined, nil
}

// hasWindowsVolume reports whether name starts with a Windows drive letter or
// UNC volume, even when running on another operating system.
func hasWindowsVolume(name string) bool {
	if len(name) >= 2 &&
		((name[0] >= 'a' && name[0] <= 'z') || (name[0] >= 'A' && name[0] <= 'Z')) &&
		name[1] == ':' {
		return true
	}
	return strings.HasPrefix(name, `//`)
}

// isWindowsReserved reports whether a segment is a Windows device name, with
// or without an extension.
func isWindowsReserved(segment string) bool {
	base := segment
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	base = strings.TrimRight(base, " .")
	if base == "" {
		return false
	}
	return windowsReservedNames[strings.ToUpper(base)]
}
