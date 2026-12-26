package cli

// The mutate command: derive malformed negative fixtures from a real one.
//
// A negative fixture is most useful to someone writing their own XDR
// consumer — an indexer, a wallet — who needs to know their decoder rejects
// a corrupt payload instead of misreading it. Deriving the corruption from a
// real capture, with a seed, gives them a reviewable, reproducible set of
// malformed inputs instead of random bytes.

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

func newMutateCmd(stdout io.Writer) *cobra.Command {
	var (
		seed       uint64
		steps      int
		count      int
		strategy   string
		out        string
		fuzzCorpus string
		force      bool
	)

	strategies := capture.MutationStrategies()
	names := make([]string, len(strategies))
	for i, s := range strategies {
		names[i] = string(s)
	}

	cmd := &cobra.Command{
		Use:   "mutate <fixture>",
		Short: "Write deterministic corrupted variants of a fixture",
		Long: `Write negative fixtures: copies of a captured fixture whose XDR has been
deliberately corrupted, for testing that a decoder or a contract client
rejects malformed input instead of misreading it.

Determinism: the mutant is a pure function of the fixture's XDR, the seed,
the step count and the strategy. The same inputs always produce
byte-identical files, on every platform and in every focus version that
keeps the strategy, so a negative fixture can be regenerated rather than
trusted, and reviewed as a diff.

--steps corruptions are applied to each mutant, one after another. --count
writes that many mutants, with seeds --seed, --seed+1, and so on. Each is
written to --out as <name>.mut-<strategy>-seed<N>-steps<K>.golden.json.

--strategy chooses the corruption:

  mixed          the seed picks one of the shapes below each step (default)
  bitflip        invert every bit of one byte
  zero           set one byte to 0x00
  ones           set one byte to 0xFF
  truncate       cut the payload short after one byte
  length         overwrite a 4-byte XDR word with an oversized length
  discriminant   overwrite a 4-byte XDR word with a different small value,
                 as a swapped union discriminant or enum would be

The fixture's description records the strategy, seed, steps and every byte
offset that was corrupted. Its provenance is marked mutated, so focus verify
reports it as skipped rather than drifted, focus lint does not expect its XDR
to decode, and focus gen test leaves it out.

--fuzz-corpus also writes each mutant's raw bytes as a Go fuzz seed, in the
corpus format golden.ExportToFuzzCorpus uses, so a fuzz target starts from
real, malformed chain data.`,
		Example: `  focus mutate testdata/envelope.golden.json --seed 1 --steps 3 --out testdata/negative/
  focus mutate testdata/envelope.golden.json --seed 1 --steps 1 --count 20 \
    --strategy discriminant --out testdata/negative/
  focus mutate testdata/envelope.golden.json --seed 7 --steps 2 --count 50 \
    --out testdata/negative/ --fuzz-corpus testdata/fuzz/FuzzDecode`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			parsed, err := capture.ParseMutationStrategy(strategy)
			if err != nil {
				return usageErrorf("%v", err)
			}
			if steps < 1 {
				return usageErrorf("--steps must be at least 1, got %d", steps)
			}
			if count < 1 {
				return usageErrorf("--count must be at least 1, got %d", count)
			}
			if out == "" {
				return usageErrorf("give the directory to write the mutants to with --out")
			}

			source := args[0]
			original, err := golden.Load(source)
			if err != nil {
				return failureErrorf("%v", err)
			}

			for i := 0; i < count; i++ {
				mutantSeed := seed + uint64(i)
				fixture, raw, err := mutateFixture(source, original, mutantSeed, steps, parsed)
				if err != nil {
					return failureErrorf("%v", err)
				}

				name := fmt.Sprintf("%s.mut-%s-seed%d-steps%d.golden.json",
					trimFixtureSuffix(filepath.Base(source)), parsed, mutantSeed, steps)
				path := filepath.Join(out, name)
				written, err := saveMutant(path, fixture, force)
				if err != nil {
					return err
				}
				word := "wrote"
				if !written {
					word = "unchanged"
				}
				fmt.Fprintf(stdout, "%s %s\n", word, path)

				if fuzzCorpus != "" {
					seedPath, err := golden.WriteFuzzSeed(fuzzCorpus, raw)
					if err != nil {
						return failureErrorf("%v", err)
					}
					fmt.Fprintf(stdout, "wrote %s\n", seedPath)
				}
			}
			return nil
		},
	}

	flags := cmd.Flags()
	flags.Uint64Var(&seed, "seed", 1, "seed of the first mutant")
	flags.IntVar(&steps, "steps", 1, "corruptions applied to each mutant")
	flags.IntVar(&count, "count", 1, "how many mutants to write, with consecutive seeds")
	flags.StringVar(&strategy, "strategy", string(capture.StrategyMixed),
		"corruption to apply: "+strings.Join(names, ", "))
	flags.StringVarP(&out, "out", "o", "", "directory to write the mutated fixtures to (required)")
	flags.StringVar(&fuzzCorpus, "fuzz-corpus", "", "also write each mutant as a Go fuzz seed in this directory")
	flags.BoolVar(&force, "force", false, "overwrite a mutant file whose content differs")
	return cmd
}

// mutateFixture builds one negative fixture from a captured one, returning
// it with the mutant's raw bytes.
//
// Nothing in it depends on the clock or the machine: the provenance is the
// original's, marked mutated, so the same inputs always give the same file.
func mutateFixture(
	source string,
	original *golden.Fixture,
	seed uint64,
	steps int,
	strategy capture.MutationStrategy,
) (*golden.Fixture, []byte, error) {
	mutant, mutations, err := capture.MutateWithStrategy(original.XDR, seed, steps, strategy)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", source, err)
	}
	raw, err := base64.StdEncoding.DecodeString(mutant)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", source, err)
	}

	touched := make([]string, len(mutations))
	for i, m := range mutations {
		touched[i] = fmt.Sprintf("%s at byte %d", m.Op, m.Offset)
	}
	description := fmt.Sprintf(
		"negative fixture written by focus mutate from %s: strategy %s, seed %d, steps %d; corrupted %s",
		filepath.Base(source), strategy, seed, steps, strings.Join(touched, ", "))
	if original.Description != "" {
		description += ". Original: " + original.Description
	}

	provenance := &golden.Provenance{Network: capture.NetworkCustom}
	if original.Captured != nil {
		copied := *original.Captured
		provenance = &copied
	}
	provenance.Mutated = true

	fixture := &golden.Fixture{
		Format:      golden.FormatVersion,
		Type:        original.Type,
		Description: description,
		XDR:         mutant,
		Captured:    provenance,
	}
	// Some mutants still decode — a flipped bit in an amount, say — and for
	// those the decoded tree shows the reviewer what changed. Most do not,
	// and are written without one.
	if decoded, err := golden.RefreshedDecoded(fixture); err == nil {
		fixture.Decoded = decoded
	}
	return fixture, raw, nil
}

// saveMutant writes a mutant fixture, reporting whether it changed anything.
//
// A file that already holds the same bytes is left alone, so re-running the
// command is harmless; a different file is only replaced with --force.
func saveMutant(path string, fixture *golden.Fixture, force bool) (bool, error) {
	serializer, err := golden.SerializerFor(golden.JSON)
	if err != nil {
		return false, err
	}
	data, err := serializer.Marshal(fixture)
	if err != nil {
		return false, failureErrorf("%s: %v", path, err)
	}

	existing, err := os.ReadFile(path)
	switch {
	case err == nil && bytes.Equal(existing, data):
		return false, nil
	case err == nil && !force:
		return false, failureErrorf("%s already exists with different content; pass --force to overwrite it", path)
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return false, failureErrorf("reading %s: %v", path, err)
	}

	if err := golden.Save(path, fixture); err != nil {
		return false, failureErrorf("%v", err)
	}
	return true, nil
}
