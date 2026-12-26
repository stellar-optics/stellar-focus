#!/usr/bin/env bash
# Library smoke test: proves the documented workflow works from an outside
# module, without contacting any network endpoint. Run by `make smoke` and by
# the CI library job.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

work="$(mktemp -d)"
bin="$(mktemp -d)/focus"
trap 'rm -rf "$work" "$(dirname "$bin")"' EXIT

# Build the focus command.
go build -o "$bin" ./cmd/focus

# Help and version must work.
"$bin" --help > /dev/null
"$bin" version > /dev/null
"$bin" capture --help > /dev/null
"$bin" verify --help > /dev/null

# An unknown network is rejected without a request.
code=0
"$bin" capture tx deadbeef --network wonderland --out /tmp/out > /dev/null 2>&1 || code=$?
if [ "$code" -eq 0 ]; then
  echo "::error::an unknown network was accepted"
  exit 1
fi

# The library carries no CLI framework.
if go list -deps ./pkg/focus | grep -q 'spf13'; then
  echo "::error::pkg/focus pulls in a CLI framework"
  go list -deps ./pkg/focus | grep 'spf13'
  exit 1
fi

# The AST check states the whole boundary, not just the CLI half: only the
# standard library, the Stellar SDK, lens and this module itself may be
# imported by pkg/focus.
go test ./pkg/focus -run TestPackageDependencies -count=1 -v

# A throwaway module proves the documented -focus.update workflow works from
# the outside, not merely from inside this repository's own tests.
mkdir -p "$work/testdata"
cat > "$work/go.mod" <<'GOMOD'
module goldencheck

go 1.25
GOMOD
cat > "$work/golden_test.go" <<'GOTEST'
package goldencheck

import (
	"os"
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

func TestGolden(t *testing.T) {
	b, err := os.ReadFile("envelope.txt")
	if err != nil {
		t.Fatal(err)
	}
	g := golden.New(t, golden.WithDir("testdata"), golden.WithType("TransactionEnvelope"))
	g.Assert("envelope", strings.TrimSpace(string(b)))
}
GOTEST
cp pkg/fuzz/testdata/tx_failed.env.txt "$work/envelope.txt"
cd "$work"
go mod edit -require github.com/stellar-optics/stellar-focus@v0.0.0
go mod edit -replace github.com/stellar-optics/stellar-focus="$ROOT"
go mod tidy > /dev/null 2>&1

# First run must fail, naming the command that fixes it.
code=0
go test ./... > out.txt 2>&1 || code=$?
if [ "$code" -eq 0 ]; then
  echo "::error::a missing golden file did not fail the test"
  exit 1
fi
grep -q -- '-focus.update' out.txt \
  || { echo "::error::the failure did not say how to record the fixture"; cat out.txt; exit 1; }

# Recording, then re-running, must pass.
go test ./... -focus.update > /dev/null 2>&1 \
  || { echo "::error::-focus.update failed"; exit 1; }
go test ./... > /dev/null 2>&1 \
  || { echo "::error::the recorded fixture does not match"; exit 1; }

# The recorded file must be reviewable, not a blob.
lines="$(wc -l < testdata/envelope.golden.json)"
if [ "$lines" -lt 20 ]; then
  echo "::error::the golden file is only $lines lines; it is not reviewable"
  exit 1
fi
grep -q '"decoded"' testdata/envelope.golden.json \
  || { echo "::error::the golden file has no decoded section"; exit 1; }
