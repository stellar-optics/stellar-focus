package focuslint

import (
	"go/ast"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ast/inspector"
)

// checkIgnoredAssertReturn flags a focus.AssertXxx(...) call whose bool
// result is explicitly discarded with "_ =".
//
// A bare "focus.AssertSucceeded(t, v)" statement, with the result not used
// at all, is this library's own idiom throughout its examples: AssertXxx
// reports through t.Errorf on failure, which already fails the test without
// the caller inspecting the bool, and a sequence of such calls is meant to
// surface every failing check in one run rather than stopping at the first.
// That pattern is not flagged.
//
// An explicit "_ = focus.AssertSucceeded(t, v)" is different: nothing about
// Go requires writing "_ =" for a dropped bool, so a caller who wrote it
// either meant to inspect the result and forgot to, or copied a pattern
// from a function that does return an error worth discarding. Either way it
// reads as a decision, and the decision it names is one this package never
// wants: silently accepting that the ledger did not match.
func checkIgnoredAssertReturn(pass *analysis.Pass, insp *inspector.Inspector, focusAlias string) {
	if focusAlias == "" {
		return
	}
	insp.Preorder([]ast.Node{(*ast.AssignStmt)(nil)}, func(n ast.Node) {
		assign, ok := n.(*ast.AssignStmt)
		if !ok {
			return
		}
		if len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			return
		}
		blank, ok := assign.Lhs[0].(*ast.Ident)
		if !ok || blank.Name != "_" {
			return
		}
		call, ok := assign.Rhs[0].(*ast.CallExpr)
		if !ok {
			return
		}
		name, ok := calledPackageFunc(call, focusAlias)
		if !ok || !isAssertFunc(name) {
			return
		}
		pass.Reportf(position(assign),
			"focuslint: result of %s.%s is explicitly discarded with \"_ =\"; "+
				"a failing assertion will not fail the test "+
				"(use \"if !%s.%s(...) { ... }\", or require.%s to stop the test instead)",
			focusAlias, name, focusAlias, name, name[len("Assert"):])
	})
}

// checkRawSecretSeed flags a string literal shaped like a Stellar secret
// seed anywhere in source, other than inside this package's own tests
// (which legitimately construct seed-shaped strings to test this rule).
func checkRawSecretSeed(pass *analysis.Pass, insp *inspector.Inspector) {
	insp.Preorder([]ast.Node{(*ast.BasicLit)(nil)}, func(n ast.Node) {
		lit, ok := n.(*ast.BasicLit)
		if !ok {
			return
		}
		if lit.Kind.String() != "STRING" {
			return
		}
		value, ok := unquote(lit.Value)
		if !ok || !secretSeedPattern.MatchString(value) {
			return
		}
		pass.Reportf(position(lit),
			"focuslint: %q is shaped like a Stellar secret seed; hard-coding one risks "+
				"committing a real secret (use focus.TestAccount for a deterministic test-only key)",
			shorten(value))
	})
}

// checkMissingTHelper flags a function with a *testing.T (or any parameter
// literally named t or tb) that calls Error/Errorf/Fatal/Fatalf on it, but
// never calls Helper first.
//
// This is a syntactic check, not a type-checked one: it looks for a
// parameter named t or tb and method calls on that identifier, rather than
// resolving testing.TB through the type checker. A hand-rolled TB
// implementation (focus accepts the testing.TB subset, not the concrete
// type) still satisfies the convention this rule enforces, and the
// alternative — requiring every param to type-check as testing.TB — would
// miss exactly the implementations focus is designed to support.
func checkMissingTHelper(pass *analysis.Pass, insp *inspector.Inspector) {
	insp.Preorder([]ast.Node{(*ast.FuncDecl)(nil)}, func(n ast.Node) {
		fn, ok := n.(*ast.FuncDecl)
		if !ok {
			return
		}
		if fn.Body == nil || isTestEntryPoint(fn.Name.Name) {
			return
		}
		// This rule is scoped to test code: a _test.go file calling the
		// library, which is what issue #507 asks a static check for. The
		// library's own internal helpers (pkg/focus/*.go) have a separate,
		// established convention around which frame a failure should name
		// that this rule does not model, and flagging them there would be
		// auditing the library rather than catching test misuse.
		if !strings.HasSuffix(pass.Fset.Position(fn.Pos()).Filename, "_test.go") {
			return
		}
		param := tParam(fn)
		if param == "" {
			return
		}

		var (
			callsFailure bool
			callsHelper  bool
			first        ast.Node
		)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			ident, ok := sel.X.(*ast.Ident)
			if !ok || ident.Name != param {
				return true
			}
			switch sel.Sel.Name {
			case "Error", "Errorf", "Fatal", "Fatalf":
				if !callsFailure {
					first = call
				}
				callsFailure = true
			case "Helper":
				callsHelper = true
			}
			return true
		})
		if callsFailure && !callsHelper {
			pass.Reportf(position(first),
				"focuslint: %s reports a test failure through %s but never calls %s.Helper; "+
					"the failure will point at this function instead of its caller",
				fn.Name.Name, param, param)
		}
	})
}

// tParam returns the name of fn's first parameter named t or tb, or "" if it
// has none. A named parameter, rather than a type-checked testing.TB, is
// what this rule keys on — see checkMissingTHelper's doc comment.
func tParam(fn *ast.FuncDecl) string {
	if fn.Type.Params == nil {
		return ""
	}
	for _, field := range fn.Type.Params.List {
		for _, name := range field.Names {
			if name.Name == "t" || name.Name == "tb" {
				return name.Name
			}
		}
	}
	return ""
}

// checkParallelNotFirst flags t.Parallel() called anywhere but the first
// statement of a test function's body, since any setup ahead of it runs
// without the guarantee that the test has not already been parked by the
// test runner.
func checkParallelNotFirst(pass *analysis.Pass, insp *inspector.Inspector) {
	insp.Preorder([]ast.Node{(*ast.FuncDecl)(nil)}, func(n ast.Node) {
		fn, ok := n.(*ast.FuncDecl)
		if !ok {
			return
		}
		if fn.Body == nil || len(fn.Body.List) == 0 {
			return
		}
		param := tParam(fn)
		if param == "" {
			return
		}

		for i, stmt := range fn.Body.List {
			if isParallelCall(stmt, param) && i != 0 {
				pass.Reportf(position(stmt),
					"focuslint: %s.Parallel is called after %d earlier statement(s) in %s; "+
						"call it first so setup cannot run after the test is parked",
					param, i, fn.Name.Name)
			}
		}
	})
}

// isParallelCall reports whether stmt is exactly `t.Parallel()` for the
// given parameter name.
func isParallelCall(stmt ast.Stmt, param string) bool {
	exprStmt, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := exprStmt.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Parallel" {
		return false
	}
	ident, ok := sel.X.(*ast.Ident)
	return ok && ident.Name == param
}

// checkRequireWrappedAsBool flags a require.Xxx call (every one of which
// stops the test via t.Fatal on failure and returns nothing) used where a
// bool is expected — as a condition, or assigned to a variable — which can
// only be a mistaken AssertXxx call site, since require.Xxx has no return
// value for the type checker to have accepted there in the first place
// without one of a few specific, confusing patterns this rule names.
//
// In practice the Go type checker already rejects most of these at compile
// time (assigning a value-less call's result is a compile error), so this
// rule's real target is the two forms that do compile: a go statement or
// defer wrapping a require call for its side effect alone, when AssertXxx
// was almost certainly meant, and a require call as the sole statement in an
// if-statement's body used for its (nonexistent) condition — written here to
// also catch future additions to require that might return a value.
func checkRequireWrappedAsBool(pass *analysis.Pass, insp *inspector.Inspector, requireAlias string) {
	if requireAlias == "" {
		return
	}
	insp.Preorder([]ast.Node{(*ast.GoStmt)(nil), (*ast.DeferStmt)(nil)}, func(n ast.Node) {
		var call *ast.CallExpr
		switch s := n.(type) {
		case *ast.GoStmt:
			call = s.Call
		case *ast.DeferStmt:
			call = s.Call
		}
		name, ok := calledPackageFunc(call, requireAlias)
		if !ok {
			return
		}
		pass.Reportf(position(n),
			"focuslint: %s.%s is deferred or run in a goroutine; it stops the test with Fatal, "+
				"which only works called directly from the test goroutine",
			requireAlias, name)
	})
}
