package golden

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
)

// benchmarkTB is a tiny no-op implementation of focus.TB for benches that just
// need to pass a TB through the assertion helpers without failing the run.
type benchmarkTB struct{}

func (benchmarkTB) Helper()               {}
func (benchmarkTB) Errorf(string, ...any) {}
func (benchmarkTB) Fatalf(string, ...any) {}
func (benchmarkTB) Name() string          { return "golden-benchmark" }

// Cleanup implements focus.TB as a no-op: a benchmark helper has no test
// end to run teardown at, and the assertions it wraps allocate nothing that
// needs it. Code that needs real cleanup should pass the *testing.B itself.
func (benchmarkTB) Cleanup(func()) {}

// TempDir implements focus.TB by creating a real directory. Nothing removes
// it — see Cleanup — so callers that use it own its removal.
func (benchmarkTB) TempDir() string {
	dir, err := os.MkdirTemp("", "golden-benchmark-*")
	if err != nil {
		return os.TempDir()
	}
	return dir
}

// BenchmarkFixture runs a one-shot assertion comparison repeatedly so changes in
// the comparison path show up in the benchmark output.
func BenchmarkFixture(b *testing.B, want, got focus.Value, typeName string, opts ...focus.Option) {
	b.Helper()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		focus.AssertEqualAs(benchmarkTB{}, typeName, want, got, opts...)
	}
}

// BenchmarkGolden measures the structural comparison used by Golden.Assert.
func BenchmarkGolden(b *testing.B) {
	path := filepath.Join("..", "fuzz", "testdata", "tx_failed.env.txt")
	if _, err := os.Stat(path); err != nil {
		path = "../../pkg/fuzz/testdata/tx_failed.env.txt"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}
	xdr := strings.TrimSpace(string(data))
	BenchmarkFixture(b, xdr, xdr, "TransactionEnvelope")
}
