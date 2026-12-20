package cli

import "fmt"

// fixturesKeepContent is the content of the placeholder file that lets git
// track an otherwise-empty testdata/fixtures directory.
const fixturesKeepContent = `This file exists only so git tracks an otherwise-empty directory.
Delete it once testdata/fixtures holds real fixtures.
`

// focusignoreContent is a starting .focusignore: the patterns a fresh
// project almost always wants skipped, each explained, so a user edits it
// rather than looking up the syntax first.
const focusignoreContent = `# Patterns focus lint and focus verify skip, one per line.
# "**" stands for any number of directories; everything else matches like a
# shell glob. A line starting with # is a comment.

# Scratch output, never fixtures.
testdata/tmp/**

# Fixtures still being recorded, not yet reviewed.
testdata/**/*.wip.golden.json
`

// exampleTestContent is a runnable sample test demonstrating
// focus.TestAccount and focus.AssertSucceeded together, which is the
// pattern every other fixture-based test in a new project builds on.
func exampleTestContent(modulePath string) string {
	return fmt.Sprintf(`package focus_example

// This file was created by "focus init" as a starting point. It is a real,
// runnable test — run it, then replace testdata/fixtures/example.golden.json
// with a fixture of your own (see "focus capture --help") and adapt the
// assertions below.
//
// Delete this file once your project has its own tests covering the same
// ground.

import (
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focus/require"
)

func TestExample(t *testing.T) {
	// focus.TestAccount derives a deterministic, test-only keypair from a
	// name: the same name always produces the same keypair, so this test
	// is reproducible without checking in a real secret. See
	// docs/test_accounts.md in the stellar-focus repository — never use a
	// TestAccount keypair for real funds. This example belongs to module
	// %s.
	alice := focus.TestAccount("alice")
	t.Logf("alice's test address: %%s", alice.Address())

	// Replace this with a captured envelope, result or meta — see
	// "focus capture --help" to record one from a real network, or
	// "focus encode --help" to build one from XDR you already have.
	var envelope focus.Value = nil
	_ = envelope

	// require.Succeeded stops the test immediately on failure, which is
	// usually what later steps in a test need (they can assume the
	// transaction went through). focus.AssertSucceeded returns a bool
	// instead, for a test that wants to report several problems at once —
	// see docs/focuslint.md for the static check that flags accidentally
	// discarding that bool.
	_ = require.Succeeded
}
`, modulePath)
}

// ciWorkflowContent is a GitHub Actions workflow that runs focus verify on
// every push and pull request, for a project adopting it as a status check.
const ciWorkflowContent = `name: focus verify

on:
  push:
  pull_request:

jobs:
  verify:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      - uses: actions/setup-go@v5
        with:
          go-version-file: go.mod

      - name: Install focus
        run: go install github.com/stellar-optics/stellar-focus/cmd/focus@latest

      - name: Check fixtures for corruption
        run: focus lint testdata/

      - name: Verify fixtures still match the chain
        run: focus verify testdata/
`
