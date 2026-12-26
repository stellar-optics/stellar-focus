package golden_test

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// ExampleSave and ExampleLoad show the round trip every fixture goes
// through: Save writes a fixture as readable JSON, Load reads it back.
func ExampleSave() {
	dir, err := os.MkdirTemp("", "golden-example")
	if err != nil {
		fmt.Println("mkdir error:", err)
		return
	}
	defer os.RemoveAll(dir)

	fixture := &golden.Fixture{
		Format:      golden.FormatVersion,
		Type:        "TransactionEnvelope",
		Description: "a minimal example fixture",
		XDR:         "AAAAAA==",
	}
	path := filepath.Join(dir, "example.golden.json")
	if err := golden.Save(path, fixture); err != nil {
		fmt.Println("save error:", err)
		return
	}

	loaded, err := golden.Load(path)
	if err != nil {
		fmt.Println("load error:", err)
		return
	}
	fmt.Println(loaded.Type, loaded.XDR)
	// Output: TransactionEnvelope AAAAAA==
}

// ExampleLint shows the static corruption checks a fixture file is run
// through before it is ever handed to a decoder: a syntactically invalid XDR
// payload is reported by field rather than failing a later assertion with no
// useful message.
func ExampleLint() {
	dir, err := os.MkdirTemp("", "golden-example")
	if err != nil {
		fmt.Println("mkdir error:", err)
		return
	}
	defer os.RemoveAll(dir)

	path := filepath.Join(dir, "corrupt.golden.json")
	corrupt := []byte(`{"format":"focus/v1","type":"TransactionEnvelope","xdr":"not base64!!"}`)
	if err := os.WriteFile(path, corrupt, 0o644); err != nil {
		fmt.Println("write error:", err)
		return
	}

	errs := golden.Lint(path)
	fmt.Println(len(errs) > 0)
	// Output: true
}
