// Package focuslint is a go/analysis analyzer catching common misuse of
// package focus in test code.
//
// `focus lint` (see internal/cli) checks fixture files. This package checks
// the Go source that calls into focus, where mistakes are review-only
// findings today:
//
//   - an AssertXxx call whose bool result is silently dropped, so a failing
//     assertion never fails the test;
//   - a raw Stellar secret seed ("S" + 55 base32 characters) hard-coded in
//     source, rather than derived with focus.TestAccount;
//   - a helper function that calls t.Error/t.Fatal (directly or via its *T)
//     without first calling t.Helper, so failures point at the helper
//     instead of the caller;
//   - t.Parallel called after other statements in a test function, so the
//     setup those statements perform does not reliably run before the test
//     is parked;
//   - a require.Xxx call from pkg/focus/require (which already panics the
//     test on failure) whose return value — it has none — is nonetheless
//     wrapped in an assignment or a bool comparison, signalling the caller
//     expected AssertXxx semantics.
//
// Install:
//
//	go vet -vettool=$(which focusvet) ./...
//
// or as a golangci-lint module plugin — see docs/focuslint.md for the
// plugin.go wiring and golangci-lint's `--with` build step, since a module
// plugin requires golangci-lint to be rebuilt with it registered;
// golangci-lint cannot load a third-party analyzer from its standard
// released binary.
package focuslint

import (
	"go/ast"
	"go/token"
	"regexp"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

// Analyzer is the combined focuslint analyzer. It runs every rule in this
// package in one pass, since they all walk the same AST and none depends on
// another's result.
var Analyzer = &analysis.Analyzer{
	Name:     "focuslint",
	Doc:      "checks common misuse of package focus in test code (see package doc)",
	Requires: []*analysis.Analyzer{inspect.Analyzer},
	Run:      run,
}

// assertPackages are the import paths whose AssertXxx functions return a
// bool the caller must act on. Only focus itself ships them today; require
// is listed so rule 5 (wrapping a Fatalf-based call as if it returned bool)
// can tell the two families apart.
const (
	focusImportPath   = "github.com/stellar-optics/stellar-focus/pkg/focus"
	requireImportPath = "github.com/stellar-optics/stellar-focus/pkg/focus/require"
)

// secretSeedPattern matches the shape of a Stellar secret seed: 56
// characters, starting with S, the rest base32 (RFC 4648, upper-case,
// digits 2-7). It does not validate the checksum — a string merely shaped
// like a seed is already worth a human's attention — and a real random seed
// in a comment or a fixture is exactly what this rule exists to catch before
// it makes real funds reachable.
var secretSeedPattern = regexp.MustCompile(`^S[A-Z2-7]{55}$`)

func run(pass *analysis.Pass) (any, error) {
	insp, ok := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	if !ok {
		return nil, nil
	}

	focusAlias := importAlias(pass, focusImportPath)
	requireAlias := importAlias(pass, requireImportPath)

	checkIgnoredAssertReturn(pass, insp, focusAlias)
	checkRawSecretSeed(pass, insp)
	checkMissingTHelper(pass, insp)
	checkParallelNotFirst(pass, insp)
	checkRequireWrappedAsBool(pass, insp, requireAlias)

	return nil, nil
}

// importAlias returns the local name a file uses for path — its PkgName,
// respecting a rename — or "" if the current package does not import it.
// Every rule that names a specific package re-derives this per file via
// pass.TypesInfo. This top-level helper instead answers "does the package
// under analysis import it at all", letting a rule skip its whole walk when
// the answer is no.
func importAlias(pass *analysis.Pass, path string) string {
	for _, f := range pass.Files {
		for _, imp := range f.Imports {
			if strings.Trim(imp.Path.Value, `"`) == path {
				if imp.Name != nil {
					return imp.Name.Name
				}
				return pkgNameOf(path)
			}
		}
	}
	return ""
}

// pkgNameOf returns the conventional package name for an import path this
// analyzer knows about.
func pkgNameOf(path string) string {
	switch path {
	case focusImportPath:
		return "focus"
	case requireImportPath:
		return "require"
	default:
		return path[strings.LastIndex(path, "/")+1:]
	}
}

// calledPackageFunc reports whether call invokes pkgAlias.name, such as
// focus.AssertSucceeded.
func calledPackageFunc(call *ast.CallExpr, pkgAlias string) (name string, ok bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	ident, ok := sel.X.(*ast.Ident)
	if !ok || ident.Name != pkgAlias {
		return "", false
	}
	return sel.Sel.Name, true
}

// isAssertFunc reports whether name looks like one of focus's AssertXxx
// functions, by the one convention every one of them follows.
func isAssertFunc(name string) bool {
	return strings.HasPrefix(name, "Assert")
}

// position is a small readability wrapper: pass.Reportf wants a token.Pos.
func position(n ast.Node) token.Pos { return n.Pos() }

// isTestEntryPoint reports whether name is a function the go test runner
// calls directly (TestXxx, BenchmarkXxx, FuzzXxx, ExampleXxx). Those take a
// *testing.T/B/F but are never themselves a helper another function calls
// on its caller's behalf, so t.Helper() inside one would be meaningless —
// only functions a test calls into need it.
func isTestEntryPoint(name string) bool {
	for _, prefix := range []string{"Test", "Benchmark", "Fuzz", "Example"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}
