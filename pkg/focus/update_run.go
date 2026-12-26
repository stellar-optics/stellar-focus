package focus

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// updateRunFlag narrows -focus.update to fixtures or snapshots whose name or
// path matches the regular expression.
var updateRunFlag = flag.String("focus.update.run", "",
	"regexp selecting which fixtures -focus.update rewrites")

// UpdateRunEnv is the environment equivalent of -focus.update.run, useful for
// snapshot updates and subprocess invocations.
const UpdateRunEnv = "FOCUS_UPDATE_RUN"

// UpdateRunPattern returns the active update filter, from the flag or env.
func UpdateRunPattern() string {
	if p := strings.TrimSpace(*updateRunFlag); p != "" {
		return p
	}
	return strings.TrimSpace(os.Getenv(UpdateRunEnv))
}

// UpdateRunMatches reports whether name or path matches the active update
// filter. With no filter every target matches. An invalid pattern matches
// nothing so callers fall back to normal comparison failures.
func UpdateRunMatches(name, path string) bool {
	pattern := UpdateRunPattern()
	if pattern == "" {
		return true
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return false
	}
	candidates := []string{name, filepath.Base(path), strings.TrimSuffix(name, filepath.Ext(name))}
	for _, c := range candidates {
		if c != "" && re.MatchString(c) {
			return true
		}
	}
	return false
}

// SnapshotUpdateRunHint returns the escaped name for a single-snapshot update.
func SnapshotUpdateRunHint(name string) string {
	return regexp.QuoteMeta(name)
}
