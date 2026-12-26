// Package audit enforces that the require packages mirror the assertions
// they wrap.
//
// pkg/focus/require must offer a Fatalf mirror of every focus.Assert*
// boolean assertion, and pkg/golden/require.Golden must offer a mirror of
// every Assert* method of golden.Golden, each with the same parameters. The
// audit is AST-based and offline — it parses the source trees rather than
// importing them — so it runs deterministically in tests and in CI.
//
// It lives in an internal package so the require packages that downstream
// tests import stay free of go/ast, go/parser and go/token.
package audit

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FuncSig describes one exported function or method declaration.
type FuncSig struct {
	// Name is the bare function name, for example "AssertEnvelopeEqual".
	Name string
	// Recv is the receiver's type name, without a pointer, for a method;
	// it is empty for a package-level function.
	Recv string
	// Params lists parameter types in order, excluding the receiver.
	Params []string
	// Variadic reports whether the final parameter is variadic.
	Variadic bool
	// ReturnsBool reports whether the function returns a bool.
	ReturnsBool bool
}

// ExpectedRequireName maps a focus assertion name to its require mirror by
// stripping the "Assert" prefix. It returns "" when name is not an
// assertion (does not start with "Assert" or is exactly "Assert").
func ExpectedRequireName(assertName string) string {
	if !strings.HasPrefix(assertName, "Assert") || assertName == "Assert" {
		return ""
	}
	return strings.TrimPrefix(assertName, "Assert")
}

// FocusAssertionsIn parses dir and returns every exported Assert* boolean
// assertion declared there, keyed by assertion name.
//
// Only package-level functions in non-test Go files are considered. A
// function qualifies when it is exported, starts with "Assert", takes at
// least a TB-like first parameter and returns a bool. Escape hatches such as
// Summarize, Events and Encode are excluded because they do not return a
// pass/fail boolean and therefore have no Fatalf mirror.
func FocusAssertionsIn(dir string) (map[string]FuncSig, error) {
	decls, err := parseExportedFuncs(dir)
	if err != nil {
		return nil, err
	}
	out := make(map[string]FuncSig, len(decls))
	for _, d := range decls {
		if d.Recv != "" || !strings.HasPrefix(d.Name, "Assert") || !d.ReturnsBool || len(d.Params) == 0 {
			continue
		}
		out[d.Name] = d
	}
	return out, nil
}

// WrappersIn parses dir and returns every exported package-level wrapper
// declared there, keyed by wrapper name. Machinery that is not a mirror —
// the Group combinator and the Fatalf/Errorf adapter — is left out.
func WrappersIn(dir string) (map[string]FuncSig, error) {
	decls, err := parseExportedFuncs(dir)
	if err != nil {
		return nil, err
	}
	machinery := map[string]bool{
		// Group is a combinator over the mirrors, not a mirror itself, so
		// it has no focus assertion to be paired with.
		"Group": true,
		// The fatalTB adapter and its constructor are machinery, not mirrors.
		"Fatalf": true,
		"Errorf": true,
	}
	out := make(map[string]FuncSig, len(decls))
	for _, d := range decls {
		if d.Recv != "" || machinery[d.Name] {
			continue
		}
		out[d.Name] = d
	}
	return out, nil
}

// AssertMethodsIn parses dir and returns the exported Assert* methods of
// the named type, keyed by method name. With boolOnly set, only methods that
// return a bool are kept: the pass/fail assertions a mirror must cover.
func AssertMethodsIn(dir, typeName string, boolOnly bool) (map[string]FuncSig, error) {
	decls, err := parseExportedFuncs(dir)
	if err != nil {
		return nil, err
	}
	out := make(map[string]FuncSig)
	for _, d := range decls {
		if d.Recv != typeName || !strings.HasPrefix(d.Name, "Assert") {
			continue
		}
		if boolOnly && !d.ReturnsBool {
			continue
		}
		out[d.Name] = d
	}
	return out, nil
}

// MissingMirrors returns the focus assertions with no require counterpart,
// as "AssertX -> X" strings sorted for stable output.
func MissingMirrors(focus, require map[string]FuncSig) []string {
	return missing(focus, require, ExpectedRequireName)
}

// ExtraMirrors returns require wrappers with no focus assertion behind
// them, as wrapper names sorted for stable output.
func ExtraMirrors(focus, require map[string]FuncSig) []string {
	return extra(focus, require, ExpectedRequireName)
}

// Audit checks 100% API parity between the focus assertions in focusDir and
// the Fatalf mirrors in requireDir.
//
// It reports missing mirrors, extra mirrors with no assertion behind them,
// and parameter mismatches (count, type or variadicity). Parameter types are
// compared after stripping the "focus." qualifier so "Value" and
// "focus.Value" match. A nil error means full parity.
func Audit(focusDir, requireDir string) error {
	focus, err := FocusAssertionsIn(focusDir)
	if err != nil {
		return fmt.Errorf("audit: reading focus assertions in %s: %w", focusDir, err)
	}
	require, err := WrappersIn(requireDir)
	if err != nil {
		return fmt.Errorf("audit: reading require wrappers in %s: %w", requireDir, err)
	}
	return report(compare(focus, require, ExpectedRequireName))
}

// GoldenParity checks that the Golden type in requireDir mirrors every
// Assert* boolean method of the Golden type in goldenDir under the same name
// and with the same parameters, and has no Assert* method without one behind
// it. Other methods, such as Path, and package-level shortcuts are not
// assertions and are not compared. A nil error means full parity.
func GoldenParity(goldenDir, requireDir string) error {
	golden, err := AssertMethodsIn(goldenDir, "Golden", true)
	if err != nil {
		return fmt.Errorf("audit: reading golden assertions in %s: %w", goldenDir, err)
	}
	require, err := AssertMethodsIn(requireDir, "Golden", false)
	if err != nil {
		return fmt.Errorf("audit: reading require mirrors in %s: %w", requireDir, err)
	}
	same := func(name string) string { return name }
	return report(compare(golden, require, same))
}

// missing returns the assertions whose mirror, named by mirrorName, is
// absent, as "Assertion -> Mirror" strings sorted for stable output.
func missing(assertions, mirrors map[string]FuncSig, mirrorName func(string) string) []string {
	var out []string
	for name := range assertions {
		want := mirrorName(name)
		if want == "" {
			continue
		}
		if _, ok := mirrors[want]; !ok {
			out = append(out, name+" -> "+want)
		}
	}
	sort.Strings(out)
	return out
}

// extra returns the mirrors no assertion maps to, sorted.
func extra(assertions, mirrors map[string]FuncSig, mirrorName func(string) string) []string {
	expected := make(map[string]bool, len(assertions))
	for name := range assertions {
		if want := mirrorName(name); want != "" {
			expected[want] = true
		}
	}
	var out []string
	for name := range mirrors {
		if !expected[name] {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// compare lists every parity problem between assertions and their mirrors.
func compare(assertions, mirrors map[string]FuncSig, mirrorName func(string) string) []string {
	var problems []string
	for _, m := range missing(assertions, mirrors, mirrorName) {
		problems = append(problems, "missing mirror "+m)
	}
	for _, e := range extra(assertions, mirrors, mirrorName) {
		problems = append(problems, "extra mirror without an assertion: "+e)
	}
	for name, asig := range assertions {
		want := mirrorName(name)
		if want == "" {
			continue
		}
		msig, ok := mirrors[want]
		if !ok {
			continue
		}
		if len(asig.Params) != len(msig.Params) {
			problems = append(problems, fmt.Sprintf("signature mismatch %s: assertion has %d params, mirror has %d",
				want, len(asig.Params), len(msig.Params)))
			continue
		}
		for i := range asig.Params {
			if normalizeType(asig.Params[i]) != normalizeType(msig.Params[i]) {
				problems = append(problems, fmt.Sprintf("signature mismatch %s param %d: assertion %s, mirror %s",
					want, i, asig.Params[i], msig.Params[i]))
				break
			}
		}
		if asig.Variadic != msig.Variadic {
			problems = append(problems, fmt.Sprintf("signature mismatch %s: variadic assertion=%v mirror=%v",
				want, asig.Variadic, msig.Variadic))
		}
	}
	return problems
}

// report turns a problem list into the audit's error, nil when empty.
func report(problems []string) error {
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return fmt.Errorf("require parity audit failed:\n  - %s", strings.Join(problems, "\n  - "))
}

// parseExportedFuncs returns the exported declarations in the non-test Go
// files of dir: package-level functions, and methods with Recv set to the
// receiver's type name.
func parseExportedFuncs(dir string) ([]FuncSig, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("reading directory: %w", err)
	}
	var out []FuncSig
	fset := token.NewFileSet()
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		path := filepath.Join(dir, name)
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, fmt.Errorf("parsing %s: %w", path, err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name == nil || !fn.Name.IsExported() {
				continue
			}
			out = append(out, funcSigOf(fn))
		}
	}
	return out, nil
}

// funcSigOf extracts a FuncSig from an AST function declaration.
func funcSigOf(fn *ast.FuncDecl) FuncSig {
	sig := FuncSig{Name: fn.Name.Name}
	if fn.Recv != nil && len(fn.Recv.List) == 1 {
		sig.Recv = strings.TrimPrefix(exprString(fn.Recv.List[0].Type), "*")
	}
	if fn.Type == nil {
		return sig
	}
	if fn.Type.Params != nil {
		for _, field := range fn.Type.Params.List {
			typ := exprString(field.Type)
			n := len(field.Names)
			if n == 0 {
				n = 1
			}
			for range n {
				sig.Params = append(sig.Params, typ)
			}
			if _, ok := field.Type.(*ast.Ellipsis); ok {
				sig.Variadic = true
			}
		}
	}
	if fn.Type.Results != nil {
		for _, field := range fn.Type.Results.List {
			if exprString(field.Type) == "bool" {
				sig.ReturnsBool = true
				break
			}
			// Unnamed single bool result appears as one field with no names.
			if ident, ok := field.Type.(*ast.Ident); ok && ident.Name == "bool" {
				sig.ReturnsBool = true
				break
			}
		}
		// A single unnamed result "bool" has one field; the loop above covers it.
	}
	return sig
}

// exprString renders a type expression compactly for comparison.
func exprString(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		if ident, ok := t.X.(*ast.Ident); ok {
			return ident.Name + "." + t.Sel.Name
		}
		return t.Sel.Name
	case *ast.StarExpr:
		return "*" + exprString(t.X)
	case *ast.ArrayType:
		if t.Len == nil {
			return "[]" + exprString(t.Elt)
		}
		return "[" + exprString(t.Len) + "]" + exprString(t.Elt)
	case *ast.Ellipsis:
		return "[]" + exprString(t.Elt)
	case *ast.MapType:
		return "map[" + exprString(t.Key) + "]" + exprString(t.Value)
	case *ast.FuncType:
		return "func"
	case *ast.InterfaceType:
		return "any"
	default:
		return fmt.Sprintf("%T", e)
	}
}

// normalizeType strips the "focus." and "golden." qualifiers so a library
// signature and its mirror compare equal, and normalises "any" vs
// "interface{}".
func normalizeType(t string) string {
	t = strings.TrimSpace(t)
	t = strings.ReplaceAll(t, "focus.", "")
	t = strings.ReplaceAll(t, "golden.", "")
	if t == "interface{}" {
		return "any"
	}
	return t
}
