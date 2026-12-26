package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// writeEnvelopeFixture writes a captured envelope fixture,
// envelope.golden.json, into dir and returns its path.
func writeEnvelopeFixture(t *testing.T, dir string) string {
	t.Helper()
	provenance := golden.NewProvenance("testnet", "https://fake.example", 1234, testHash,
		time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC))
	fixture, err := golden.Build(fixtureXDR(t, "tx_failed.env.txt"), "TransactionEnvelope", "a failed tx", provenance)
	if err != nil {
		t.Fatalf("golden.Build: %v", err)
	}
	path := filepath.Join(dir, "envelope.golden.json")
	if err := golden.Save(path, fixture); err != nil {
		t.Fatalf("golden.Save: %v", err)
	}
	return path
}

// readDir returns every file under dir, by path relative to it.
func readDir(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMutateIsDeterministic(t *testing.T) {
	src := writeEnvelopeFixture(t, t.TempDir())

	runInto := func(strategy string) (map[string][]byte, map[string][]byte) {
		out, corpus := t.TempDir(), t.TempDir()
		if _, _, err := run(t, "mutate", src, "--seed", "7", "--steps", "3", "--count", "4",
			"--strategy", strategy, "--out", out, "--fuzz-corpus", corpus); err != nil {
			t.Fatalf("mutate --strategy %s: %v", strategy, err)
		}
		return readDir(t, out), readDir(t, corpus)
	}

	for _, strategy := range []string{"mixed", "bitflip", "zero", "ones", "truncate", "length", "discriminant"} {
		first, firstCorpus := runInto(strategy)
		second, secondCorpus := runInto(strategy)
		if len(first) != 4 {
			t.Fatalf("%s: wrote %d mutants, want 4", strategy, len(first))
		}
		for name, data := range first {
			if !bytes.Equal(data, second[name]) {
				t.Errorf("%s: %s differs between two runs with the same seed", strategy, name)
			}
		}
		if len(firstCorpus) == 0 || len(firstCorpus) != len(secondCorpus) {
			t.Errorf("%s: fuzz corpus has %d and %d seeds", strategy, len(firstCorpus), len(secondCorpus))
		}
		for name, data := range firstCorpus {
			if !bytes.HasPrefix(data, []byte("go test fuzz v1\n")) || !bytes.Equal(data, secondCorpus[name]) {
				t.Errorf("%s: fuzz seed %s is not a stable corpus file", strategy, name)
			}
		}

		for seed := 7; seed <= 10; seed++ {
			want := fmt.Sprintf("envelope.mut-%s-seed%d-steps3.golden.json", strategy, seed)
			if _, ok := first[want]; !ok {
				t.Errorf("%s: no mutant named %s", strategy, want)
			}
		}
	}
}

func TestMutateRecordsTheReportAndProvenance(t *testing.T) {
	dir := t.TempDir()
	src := writeEnvelopeFixture(t, dir)
	out := filepath.Join(dir, "negative")

	stdout, _, err := run(t, "mutate", src, "--seed", "1", "--steps", "2", "--out", out)
	if err != nil {
		t.Fatalf("mutate: %v", err)
	}
	path := filepath.Join(out, "envelope.mut-mixed-seed1-steps2.golden.json")
	if !strings.Contains(stdout, "wrote "+path) {
		t.Errorf("output does not name %s:\n%s", path, stdout)
	}

	mutant, err := golden.Load(path)
	if err != nil {
		t.Fatalf("golden.Load: %v", err)
	}
	original, err := golden.Load(src)
	if err != nil {
		t.Fatal(err)
	}
	if mutant.XDR == original.XDR {
		t.Error("the mutant is the original")
	}
	if mutant.Captured == nil || !mutant.Captured.Mutated || mutant.Captured.TxHash != testHash {
		t.Errorf("provenance = %+v, want the original's, marked mutated", mutant.Captured)
	}
	for _, want := range []string{"strategy mixed", "seed 1", "steps 2", "at byte", "Original: a failed tx"} {
		if !strings.Contains(mutant.Description, want) {
			t.Errorf("description %q does not mention %q", mutant.Description, want)
		}
	}

	// Re-running is harmless; a different mutant over it needs --force.
	stdout, _, err = run(t, "mutate", src, "--seed", "1", "--steps", "2", "--out", out)
	if err != nil || !strings.Contains(stdout, "unchanged") {
		t.Errorf("re-run: err = %v, output:\n%s", err, stdout)
	}
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, "mutate", src, "--seed", "1", "--steps", "2", "--out", out); err == nil {
		t.Error("a changed mutant was overwritten without --force")
	}
	if _, _, err := run(t, "mutate", src, "--seed", "1", "--steps", "2", "--out", out, "--force"); err != nil {
		t.Errorf("--force: %v", err)
	}
}

func TestMutateRejectsBadFlags(t *testing.T) {
	src := writeEnvelopeFixture(t, t.TempDir())
	for _, args := range [][]string{
		{"--strategy", "nope", "--out", t.TempDir()},
		{"--steps", "0", "--out", t.TempDir()},
		{"--count", "0", "--out", t.TempDir()},
		{},
	} {
		_, _, err := run(t, append([]string{"mutate", src}, args...)...)
		if !IsUsage(err) {
			t.Errorf("%v: err = %v, want a usage error", args, err)
		}
	}
}

func TestVerifyReportsMutatedFixturesAsSkipped(t *testing.T) {
	withFake(t, sourceWithTx(t))
	dir := t.TempDir()
	src := writeEnvelopeFixture(t, dir)
	if _, _, err := run(t, "mutate", src, "--seed", "3", "--steps", "1", "--out", filepath.Join(dir, "negative")); err != nil {
		t.Fatalf("mutate: %v", err)
	}

	stdout, _, err := run(t, "verify", filepath.Join(dir, "negative"), "--format", "json")
	if err != nil {
		t.Fatalf("verify: %v\n%s", err, stdout)
	}
	if !strings.Contains(stdout, `"skipped": 1`) || !strings.Contains(stdout, `"drifted": 0`) ||
		!strings.Contains(stdout, "focus mutate") {
		t.Errorf("a mutated fixture was not reported as skipped:\n%s", stdout)
	}

	stdout, _, err = run(t, "lint", filepath.Join(dir, "negative"))
	if err != nil {
		t.Errorf("lint rejected a mutated fixture: %v\n%s", err, stdout)
	}
}
