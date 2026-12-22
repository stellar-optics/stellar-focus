package cli

// --changed-since support for `focus verify`.
//
// A repository that has been capturing fixtures for a while does not need
// every one of them re-verified on every commit or pre-commit hook: only
// the ones git reports as changed since some point need to be looked at.
// This file resolves "since <ref>" into the set of fixture paths git says
// changed, so verifyFixtures can filter on it the same way it already
// filters on --since and --filter (see excludedBy in verify_filter.go).

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// errGitUnavailable means git itself could not be run, or the current
// directory is not inside a git work tree. --changed-since falls back to a
// full verify in this case, per its own documentation: a repository that
// is not under git at all should not fail a verify run just because it
// cannot be narrowed.
var errGitUnavailable = errors.New("git is not available, or this is not a git work tree")

// changedSinceSet is the set of fixture paths git reports as changed since a
// ref, keyed by the absolute, cleaned path so it can be compared against a
// fixture path however that path was spelled on the command line.
type changedSinceSet map[string]bool

// contains reports whether a fixture path is in the changed set.
func (s changedSinceSet) contains(fixturePath string) bool {
	abs, err := filepath.Abs(fixturePath)
	if err != nil {
		return false
	}
	abs = filepath.Clean(abs)
	if canon, err := filepath.EvalSymlinks(abs); err == nil {
		abs = canon
	}
	return s[abs]
}

// resolveChangedSince resolves --changed-since <ref> into the set of
// fixture paths that changed, by asking git.
//
// It returns errGitUnavailable when git cannot be run at all, or the
// current directory is not a git work tree — the caller treats that as
// "fall back to a full verify", never as a failure. Any other error, most
// commonly an unknown ref, is the caller's to report as a usage error,
// because the user asked for a comparison git could not make.
func resolveChangedSince(ref string) (changedSinceSet, error) {
	root, err := gitRepoRoot()
	if err != nil {
		return nil, errGitUnavailable
	}

	out, err := runGit("diff", "--name-status", ref, "--")
	if err != nil {
		return nil, fmt.Errorf("--changed-since %q: %w", ref, err)
	}

	set := make(changedSinceSet)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			continue
		}
		status := fields[0]
		if strings.HasPrefix(status, "D") {
			// Deleted: nothing is left on disk to verify.
			continue
		}
		// A plain add/modify line is "STATUS\tpath"; a rename or copy line
		// is "STATUS\told\tnew" — either way the path to check is the last
		// field.
		rel := fields[len(fields)-1]
		abs := filepath.Join(root, filepath.FromSlash(rel))
		set[filepath.Clean(abs)] = true
	}
	return set, nil
}

// gitRepoRoot returns the absolute path to the root of the current git work
// tree, or an error when git cannot be run or the current directory is not
// inside one.
func gitRepoRoot() (string, error) {
	out, err := runGit("rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	root := strings.TrimSpace(out)
	// On Windows, git may return a path that resolves 8.3 short names
	// differently than Go's os functions. EvalSymlinks canonicalises both.
	if canon, err := filepath.EvalSymlinks(root); err == nil {
		root = canon
	}
	return root, nil
}

// runGit runs git with the given arguments and returns its standard output.
func runGit(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}
