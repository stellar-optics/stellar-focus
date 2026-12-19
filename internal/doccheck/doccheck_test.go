package doccheck

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestExtractFindsMarkedBlocks checks the marker rules: a test marker before a
// go fence is checked, a skip marker or no marker is ignored.
func TestExtractFindsMarkedBlocks(t *testing.T) {
	doc := strings.Join([]string{
		"# Guide",
		"",
		"<!-- doccheck: test -->",
		"```go",
		"var x = 1",
		"```",
		"",
		"<!-- doccheck: skip -->",
		"```go",
		"var y = 2",
		"```",
		"",
		"```go",
		"var z = 3",
		"```",
	}, "\n")
	got := Extract(doc)
	if len(got) != 1 {
		t.Fatalf("Extract found %d blocks, want 1: %+v", len(got), got)
	}
	if !strings.Contains(got[0].Code, "var x = 1") {
		t.Errorf("Extract returned wrong code: %q", got[0].Code)
	}
	if got[0].Line != 4 {
		t.Errorf("Extract line = %d, want 4", got[0].Line)
	}
}

// TestDocSnippets compiles every fenced Go block marked with
// <!-- doccheck: test --> in README.md and docs/**/*.md.
func TestDocSnippets(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	var docs []string
	readme := filepath.Join(root, "README.md")
	if _, err := os.Stat(readme); err == nil {
		docs = append(docs, readme)
	}
	docsDir := filepath.Join(root, "docs")
	err = filepath.Walk(docsDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && strings.HasSuffix(strings.ToLower(path), ".md") {
			docs = append(docs, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking docs: %v", err)
	}

	tmpDir, err := os.MkdirTemp(root, ".doccheck-snippets-")
	if err != nil {
		t.Fatalf("creating temp package: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmpDir) })

	if err := os.WriteFile(filepath.Join(tmpDir, "doc.go"), []byte("// Package snippets holds doc snippets for vetting.\npackage snippets\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	count := 0
	for _, doc := range docs {
		snippets, err := CheckFile(doc)
		if err != nil {
			t.Fatalf("reading %s: %v", doc, err)
		}
		for _, s := range snippets {
			count++
			rel, _ := filepath.Rel(root, doc)
			name := fmt.Sprintf("snippet_%03d_test.go", count)
			content := Wrap(s, count)
			if err := os.WriteFile(filepath.Join(tmpDir, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			// Keep a small map from temp file name to source for error output.
			_ = rel
		}
	}
	if count == 0 {
		t.Skip("no marked doc snippets")
	}

	cmd := exec.Command("go", "vet", "./"+filepath.Base(tmpDir))
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%d doc snippet(s) did not vet:\n%s", count, out)
	}
}
