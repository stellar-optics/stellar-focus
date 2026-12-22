package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// initTestGitRepo creates a git repository in a temp directory with a basic
// identity configured, so commits can be made without relying on the host's
// global git config.
func initTestGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runTestGit(t, dir, "init", "-q")
	runTestGit(t, dir, "config", "user.email", "test@example.com")
	runTestGit(t, dir, "config", "user.name", "Test")
	return dir
}

func runTestGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeTestFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestResolveChangedSinceTracksModifyRenameAndDelete is the acceptance
// criterion "Correct for renames/deletes", exercised against a real git
// repository: a rename is checked at its new path, a deletion needs no
// check, and a plain modification is checked at its unchanged path.
func TestResolveChangedSinceTracksModifyRenameAndDelete(t *testing.T) {
	dir := initTestGitRepo(t)

	writeTestFile(t, dir, "kept.golden.json", `{"v":1}`)
	writeTestFile(t, dir, "old-name.golden.json", `{"v":1}`)
	writeTestFile(t, dir, "removed.golden.json", `{"v":1}`)
	writeTestFile(t, dir, "untouched.golden.json", `{"v":1}`)
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-q", "-m", "base")

	writeTestFile(t, dir, "kept.golden.json", `{"v":2}`)
	runTestGit(t, dir, "mv", "old-name.golden.json", "new-name.golden.json")
	runTestGit(t, dir, "rm", "-q", "removed.golden.json")

	restore := chdir(t, dir)
	defer restore()

	set, err := resolveChangedSince("HEAD")
	if err != nil {
		t.Fatalf("resolveChangedSince: %v", err)
	}

	cases := []struct {
		path string
		want bool
	}{
		{"kept.golden.json", true},       // modified in place
		{"new-name.golden.json", true},   // renamed: checked at its new path
		{"old-name.golden.json", false},  // the old path of a rename is gone
		{"removed.golden.json", false},   // deleted: nothing left to check
		{"untouched.golden.json", false}, // never changed
	}
	for _, c := range cases {
		if got := set.contains(filepath.Join(dir, c.path)); got != c.want {
			t.Errorf("contains(%s) = %v, want %v", c.path, got, c.want)
		}
	}
}

// TestResolveChangedSinceRejectsAnUnknownRef is the divergence from the
// "fall back on any problem" reading: inside a real git work tree, a ref git
// itself cannot resolve is a usage error, not a signal to fall back, because
// nothing else could have been meant by it.
func TestResolveChangedSinceRejectsAnUnknownRef(t *testing.T) {
	dir := initTestGitRepo(t)
	writeTestFile(t, dir, "a.golden.json", `{}`)
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-q", "-m", "base")

	restore := chdir(t, dir)
	defer restore()

	_, err := resolveChangedSince("not-a-real-ref")
	if err == nil {
		t.Fatal("resolveChangedSince succeeded for an unresolvable ref")
	}
	if errors.Is(err, errGitUnavailable) {
		t.Errorf("an unresolvable ref inside a git work tree must not report errGitUnavailable: %v", err)
	}
}

// TestResolveChangedSinceOutsideAGitWorkTree is the fallback acceptance
// criterion: a directory that is not under git at all reports
// errGitUnavailable rather than failing, so the caller can run a full verify
// instead.
func TestResolveChangedSinceOutsideAGitWorkTree(t *testing.T) {
	dir := t.TempDir()
	restore := chdir(t, dir)
	defer restore()

	_, err := resolveChangedSince("HEAD")
	if !errors.Is(err, errGitUnavailable) {
		t.Errorf("resolveChangedSince outside a work tree = %v, want errGitUnavailable", err)
	}
}

// TestVerifyChangedSinceNarrowsToTheChangedFixture is the end-to-end CLI
// path: `focus verify --changed-since <ref>` only checks the fixture git
// reports as changed, leaving the rest filtered rather than contacting the
// network for them.
func TestVerifyChangedSinceNarrowsToTheChangedFixture(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)

	dir := initTestGitRepo(t)
	captureIntoDir(t, dir)
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-q", "-m", "base")
	restore := chdir(t, dir)
	defer restore()

	// Touch only one of the two captured fixtures after the base commit.
	envelope := filepath.Join(dir, "envelope.golden.json")
	data, err := os.ReadFile(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envelope, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "add", "envelope.golden.json")
	runTestGit(t, dir, "commit", "-q", "-m", "touch envelope")

	src.Calls = 0
	stdout, _, err := run(t, "verify", dir, "--changed-since", "HEAD~1")
	if err != nil {
		t.Fatalf("verify --changed-since: %v", err)
	}
	if !strings.Contains(stdout, "1 checked: 1 ok, 0 drifted, 0 skipped, 1 filtered") {
		t.Errorf("the summary does not describe a changed-since narrowed run:\n%s", stdout)
	}
	if src.Calls != 1 {
		t.Errorf("the network was contacted %d time(s), want 1", src.Calls)
	}
}

// TestVerifyChangedSinceFallsBackOutsideGit confirms that --changed-since on
// a directory that is not a git work tree falls back to a full verify with a
// warning, rather than failing the run.
func TestVerifyChangedSinceFallsBackOutsideGit(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)

	dir := t.TempDir()
	captureIntoDir(t, dir)
	restore := chdir(t, dir)
	defer restore()

	stdout, stderr, err := run(t, "verify", dir, "--changed-since", "HEAD")
	if err != nil {
		t.Fatalf("verify --changed-since outside git: %v\nstderr: %s", err, stderr)
	}
	if !strings.Contains(stdout, "2 checked: 2 ok") {
		t.Errorf("the run did not fall back to checking every fixture:\n%s", stdout)
	}
	if !strings.Contains(stderr, "running a full verify instead") {
		t.Errorf("no warning about the fallback:\n%s", stderr)
	}
}

// TestVerifyChangedSinceRejectsAnUnknownRef confirms an unresolvable ref
// inside a git work tree is reported as a usage error, not silently ignored.
func TestVerifyChangedSinceRejectsAnUnknownRef(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)

	dir := initTestGitRepo(t)
	captureIntoDir(t, dir)
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-q", "-m", "base")
	restore := chdir(t, dir)
	defer restore()

	_, stderr, err := run(t, "verify", dir, "--changed-since", "not-a-real-ref")
	if err == nil {
		t.Fatal("verify --changed-since with an unknown ref succeeded")
	}
	if !strings.Contains(err.Error(), "not-a-real-ref") && !strings.Contains(stderr, "not-a-real-ref") {
		t.Errorf("error does not name the bad ref: err=%v stderr=%s", err, stderr)
	}
}

// chdir changes the process's working directory to dir and returns a func
// that restores it. t.Chdir is not used here because some of these tests
// need the restore to happen before TempDir cleanup runs on Windows.
func chdir(t *testing.T, dir string) func() {
	t.Helper()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	return func() { _ = os.Chdir(old) }
}
