// Package doccheck checks that Go code samples in the project documentation
// compile. Mark a fenced go block with a marker line directly above the
// opening fence:
//
//	<!-- doccheck: test -->
//	```go
//	// snippet checked by TestDocSnippets
//	```
//
// Blocks marked <!-- doccheck: skip --> are intentionally ignored, for
// partial snippets that cannot compile on their own. Unmarked blocks are also
// ignored so guides can keep illustrative fragments.
package doccheck

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// MarkerInfo is one marked Go code block found in a Markdown file.
type MarkerInfo struct {
	Marker string // "test" or "skip"
	Code   string // the code inside the fence
	Line   int    // 1-based line of the opening fence
	File   string // path of the Markdown file
}

// Snippet is a marked code block that must compile.
type Snippet struct {
	File string
	Line int
	Code string
}

// Extract returns the marked Go code blocks in content. Only blocks marked
// "test" are included; "skip" blocks are ignored. The marker must appear on
// its own line before the opening fence, with blank lines allowed between.
func Extract(content string) []MarkerInfo {
	lines := strings.Split(content, "\n")
	var out []MarkerInfo
	pending := ""
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		switch {
		case trimmed == "":
			continue
		case trimmed == "<!-- doccheck: test -->":
			pending = "test"
			continue
		case trimmed == "<!-- doccheck: skip -->":
			pending = "skip"
			continue
		}

		if strings.HasPrefix(trimmed, "```go") {
			start := i + 1
			marker := pending
			pending = ""
			var code []string
			closed := false
			for j := i + 1; j < len(lines); j++ {
				if strings.HasPrefix(strings.TrimSpace(lines[j]), "```") {
					i = j
					closed = true
					break
				}
				code = append(code, lines[j])
			}
			if closed && marker == "test" {
				out = append(out, MarkerInfo{
					Marker: "test",
					Code:   strings.Join(code, "\n"),
					Line:   start,
				})
			}
			continue
		}

		// Any other non-blank line clears a marker that was not directly
		// followed by a fence, so a stray marker cannot leak to a later block.
		if pending != "" && !strings.HasPrefix(trimmed, "<!--") {
			pending = ""
		}
	}
	return out
}

// CheckFile extracts the marked snippets in a Markdown file.
func CheckFile(path string) ([]Snippet, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var snippets []Snippet
	for _, m := range Extract(string(raw)) {
		snippets = append(snippets, Snippet{File: path, Line: m.Line, Code: m.Code})
	}
	return snippets, nil
}

// CheckAll walks root and returns every marked snippet in .md files under it.
func CheckAll(root string) (map[string][]Snippet, error) {
	results := make(map[string][]Snippet)
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		if !strings.HasSuffix(path, ".md") && !strings.HasSuffix(path, ".MD") {
			return nil
		}
		snippets, err := CheckFile(path)
		if err != nil {
			return err
		}
		if len(snippets) > 0 {
			results[path] = snippets
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return results, nil
}

// SyntaxOK reports whether code parses as Go without syntax errors.
func SyntaxOK(code string) bool {
	fset := token.NewFileSet()
	_, err := parser.ParseFile(fset, "snippet.go", code, parser.ParseComments)
	return err == nil
}

// Wrap turns a test snippet into a complete Go test file in package
// snippets_test. A block with no package clause is wrapped in a test function
// with a few common imports. A complete file keeps its declarations and has
// its package clause renamed so snippets can share one directory.
func Wrap(snippet Snippet, index int) string {
	code := snippet.Code
	trimmed := strings.TrimSpace(code)
	if strings.HasPrefix(trimmed, "package ") {
		// Rename the package clause to snippets_test while preserving shape.
		lines := strings.Split(code, "\n")
		for i, line := range lines {
			if strings.HasPrefix(strings.TrimSpace(line), "package ") {
				lines[i] = "package snippets_test"
				break
			}
		}
		return strings.Join(lines, "\n") + "\n"
	}

	var imports strings.Builder
	names := []struct{ ident, path string }{
		{"testing", "testing"},
		{"focus", "github.com/stellar-optics/stellar-focus/pkg/focus"},
		{"golden", "github.com/stellar-optics/stellar-focus/pkg/golden"},
		{"xdr", "github.com/stellar/go-stellar-sdk/xdr"},
		{"os", "os"},
		{"fmt", "fmt"},
		{"strings", "strings"},
		{"time", "time"},
		{"filepath", "path/filepath"},
	}
	for _, n := range names {
		if strings.Contains(code, n.ident+".") {
			fmt.Fprintf(&imports, "\t%q\n", n.path)
		}
	}
	var b strings.Builder
	b.WriteString("package snippets_test\n\nimport (\n")
	b.WriteString(imports.String())
	b.WriteString("\t\"testing\"\n)\n\n")
	fmt.Fprintf(&b, "func TestSnippet%d(t *testing.T) {\n\t_ = t\n", index)
	b.WriteString(code)
	b.WriteString("\n}\n")
	return b.String()
}

// SortedFiles returns map keys sorted, for deterministic error reports.
func SortedFiles(m map[string][]Snippet) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
