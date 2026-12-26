package focus_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// expectationTypes are the SDK types an assertion may take for what a test
// expects, rather than for the XDR under test: enums, flag sets, amounts and
// the expected shape of a structure. Inputs — the operation, meta, result or
// envelope being checked — must be focus.Value, so a caller holding base64
// from a fixture passes it as it is.
var expectationTypes = map[string]string{
	"Int64":                  "an amount",
	"AccountFlags":           "a flag set",
	"ConfigUpgradeSetKey":    "the expected upgrade key",
	"ContractDataDurability": "an enum",
	"ScErrorType":            "an enum",
	"OperationType":          "an enum",
	"RevokeSponsorshipType":  "an enum",
	"ScSpecEntry":            "a contract specification",
	"ClaimPredicate":         "the expected predicate tree",
	"SignerKey":              "the expected signer",
	"Asset":                  "the expected asset",
}

// anyParams are the parameters allowed to be typed any rather than Value,
// because what they hold is not XDR.
var anyParams = map[string]string{
	"AssertLiquidityPoolDeposit.args":      "a mixed list of amounts and options",
	"AssertContractPanicReason.wantReason": "a reason string or an error code",
}

// TestAssertionSignaturesAreConsistent holds every exported Assert* in this
// package to one shape: TB first, never the deprecated TestingT, and
// focus.Value for every XDR input. Exceptions are listed above, by name.
func TestAssertionSignaturesAreConsistent(t *testing.T) {
	t.Parallel()

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var problems []string
	checked := 0
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !fn.Name.IsExported() {
				continue
			}
			name := fn.Name.Name
			for i, field := range fn.Type.Params.List {
				typ := typeString(field.Type)
				if strings.Contains(typ, "TestingT") {
					problems = append(problems, name+": takes the deprecated TestingT; use TB")
				}
				if !strings.HasPrefix(name, "Assert") {
					continue
				}
				if i == 0 && typ != "TB" {
					problems = append(problems, name+": first parameter is "+typ+", want TB")
				}
				for _, ident := range paramNames(field) {
					where := name + "." + ident
					switch {
					case typ == "any" || typ == "...any":
						if _, ok := anyParams[where]; !ok {
							problems = append(problems, where+": typed any; use focus.Value for an XDR input")
						}
					case strings.Contains(typ, "xdr."):
						sdkType := typ[strings.LastIndex(typ, "xdr.")+len("xdr."):]
						if _, ok := expectationTypes[sdkType]; !ok {
							problems = append(problems, where+": takes "+typ+"; use focus.Value so every Value form is accepted")
						}
					}
				}
			}
			if strings.HasPrefix(name, "Assert") {
				checked++
			}
		}
	}
	if checked < 50 {
		t.Fatalf("only %d assertions found; the check is not reading the package", checked)
	}
	sort.Strings(problems)
	if len(problems) > 0 {
		t.Errorf("inconsistent assertion signatures:\n  %s", strings.Join(problems, "\n  "))
	}
}

func paramNames(field *ast.Field) []string {
	if len(field.Names) == 0 {
		return []string{"_"}
	}
	out := make([]string, 0, len(field.Names))
	for _, n := range field.Names {
		out = append(out, n.Name)
	}
	return out
}

func typeString(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return typeString(t.X) + "." + t.Sel.Name
	case *ast.StarExpr:
		return "*" + typeString(t.X)
	case *ast.ArrayType:
		return "[]" + typeString(t.Elt)
	case *ast.Ellipsis:
		return "..." + typeString(t.Elt)
	case *ast.InterfaceType:
		return "any"
	case *ast.MapType:
		return "map[" + typeString(t.Key) + "]" + typeString(t.Value)
	case *ast.FuncType:
		return "func"
	default:
		return "?"
	}
}
