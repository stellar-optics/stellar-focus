package focus_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

// exportedAssertions parses the non-test Go files in this package and returns
// every exported function whose name starts with Assert.
func exportedAssertions(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var names []string
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parsing %s: %v", path, err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name == nil || !fn.Name.IsExported() {
				continue
			}
			if strings.HasPrefix(fn.Name.Name, "Assert") {
				names = append(names, fn.Name.Name)
			}
		}
	}
	sort.Strings(names)
	return names
}

// TestEveryExportedAssertionCanFail requires every exported Assert* assertion
// to have a known-failing case. The assertion must return false and report at
// least one Errorf/Fatalf message.
func TestEveryExportedAssertionCanFail(t *testing.T) {
	names := exportedAssertions(t)
	if len(names) == 0 {
		t.Fatal("found no exported Assert* assertions")
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			fn, ok := canFailCases[name]
			if !ok {
				t.Fatalf("%s has no failing-input case in canFailCases; add one in can_fail_cases_test.go", name)
			}
			tb := focustest.New()
			var result bool
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("%s panicked on its failing case: %v", name, r)
					}
				}()
				result = fn(tb)
			}()
			if result {
				t.Fatalf("%s returned true on its known-failing case", name)
			}
			if !tb.Failed() {
				t.Fatalf("%s returned false without reporting an Errorf/Fatalf", name)
			}
		})
	}
}
