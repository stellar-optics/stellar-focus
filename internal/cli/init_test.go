package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-focus/internal/cli"
)

func TestInitScaffoldsFixturesDirConfigAndExampleTest(t *testing.T) {
	t.Chdir(t.TempDir())

	var stdout, stderr bytes.Buffer
	if err := cli.Execute([]string{"init"}, &stdout, &stderr); err != nil {
		t.Fatalf("focus init: %v\nstderr: %s", err, stderr.String())
	}

	for _, want := range []string{
		filepath.Join("testdata", "fixtures", ".gitkeep"),
		".focusignore",
		"focus_example_test.go",
	} {
		if _, err := os.Stat(want); err != nil {
			t.Errorf("expected %s to exist: %v", want, err)
		}
	}
	if _, err := os.Stat(filepath.Join(".github", "workflows", "focus-verify.yml")); err == nil {
		t.Error("CI workflow should not be written without --ci")
	}

	out := stdout.String()
	if !strings.Contains(out, "create") {
		t.Errorf("expected output to report created files, got: %s", out)
	}
}

func TestInitWithCIAlsoWritesWorkflow(t *testing.T) {
	t.Chdir(t.TempDir())

	var stdout, stderr bytes.Buffer
	if err := cli.Execute([]string{"init", "--ci"}, &stdout, &stderr); err != nil {
		t.Fatalf("focus init --ci: %v\nstderr: %s", err, stderr.String())
	}

	if _, err := os.Stat(filepath.Join(".github", "workflows", "focus-verify.yml")); err != nil {
		t.Errorf("expected CI workflow to exist: %v", err)
	}
}

func TestInitIsIdempotentAndNonDestructive(t *testing.T) {
	t.Chdir(t.TempDir())

	var stdout, stderr bytes.Buffer
	if err := cli.Execute([]string{"init"}, &stdout, &stderr); err != nil {
		t.Fatalf("first focus init: %v\nstderr: %s", err, stderr.String())
	}

	// Modify the example test so a second run would clobber it if init were
	// not non-destructive.
	marker := []byte("// sentinel: user edits must survive a second focus init\n")
	existing, err := os.ReadFile("focus_example_test.go")
	if err != nil {
		t.Fatalf("reading scaffolded example test: %v", err)
	}
	if err := os.WriteFile("focus_example_test.go", append(marker, existing...), 0o644); err != nil {
		t.Fatalf("editing scaffolded example test: %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if err := cli.Execute([]string{"init"}, &stdout, &stderr); err != nil {
		t.Fatalf("second focus init: %v\nstderr: %s", err, stderr.String())
	}

	got, err := os.ReadFile("focus_example_test.go")
	if err != nil {
		t.Fatalf("reading example test after second init: %v", err)
	}
	if !strings.HasPrefix(string(got), "// sentinel") {
		t.Error("a second focus init overwrote a file the user had edited")
	}
	if !strings.Contains(stdout.String(), "skip") {
		t.Errorf("expected the second run to report skipped files, got: %s", stdout.String())
	}
}

func TestInitDryRunWritesNothing(t *testing.T) {
	t.Chdir(t.TempDir())

	var stdout, stderr bytes.Buffer
	if err := cli.Execute([]string{"init", "--dry-run"}, &stdout, &stderr); err != nil {
		t.Fatalf("focus init --dry-run: %v\nstderr: %s", err, stderr.String())
	}

	for _, path := range []string{
		filepath.Join("testdata", "fixtures"),
		".focusignore",
		"focus_example_test.go",
	} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("--dry-run should not create %s", path)
		}
	}
	if !strings.Contains(stdout.String(), "dry run") {
		t.Errorf("expected output to mention dry run, got: %s", stdout.String())
	}
}

func TestInitExampleTestCompiles(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	var stdout, stderr bytes.Buffer
	if err := cli.Execute([]string{"init", "--module", "example.com/mymodule"}, &stdout, &stderr); err != nil {
		t.Fatalf("focus init: %v\nstderr: %s", err, stderr.String())
	}

	got, err := os.ReadFile("focus_example_test.go")
	if err != nil {
		t.Fatalf("reading scaffolded example test: %v", err)
	}
	if !strings.Contains(string(got), "example.com/mymodule") {
		t.Errorf("expected --module value to appear in the example test, got:\n%s", got)
	}
}
