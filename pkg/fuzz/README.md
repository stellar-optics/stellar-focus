# `pkg/fuzz`

Seed corpora for fuzzing Stellar XDR decoders and the `stellar-focus`
parsers, embedded with `//go:embed` so they are available wherever the module
is imported.

## Quick start

```go
import (
    "testing"

    "github.com/stellar/go-stellar-sdk/xdr"
    "github.com/stellar-optics/stellar-focus/pkg/fuzz"
)

func FuzzDecodeEnvelope(f *testing.F) {
    for _, seed := range fuzz.CorpusFor("TransactionEnvelope") {
        f.Add(seed)
    }
    f.Fuzz(func(t *testing.T, data []byte) {
        var env xdr.TransactionEnvelope
        _ = xdr.SafeUnmarshal(data, &env)
    })
}
```

```sh
go test ./... -run '^$' -fuzz FuzzDecodeEnvelope -fuzztime 30s
```

## API

- `fuzz.Corpus()` — raw XDR bytes of every seed.
- `fuzz.CorpusFor(typeName)` — raw XDR bytes of one XDR type. Type names are
  matched loosely (`TransactionEnvelope`, `transaction_envelope` and
  `Transaction Envelope` are equivalent). An unknown type returns an empty
  slice.
- `fuzz.Seeds()` — every seed with `Name`, `Type`, `Bytes` and `Note`.
- `fuzz.Types()` — sorted list of XDR types in the corpus
  (`TransactionEnvelope`, `TransactionMeta`, `TransactionResult`).
- `fuzz.GoldenSeeds()` — seeds for the golden fixture deserializer, including
  valid documents in JSON, YAML, text, TOML and compact formats plus corrupted
  variants.
- `fuzz.TemplateSeeds()` — valid and malformed templates for the
  interpolation engine.

## Corpus contents

`testdata/` holds captured mainnet XDR transactions, results and a manifest
that maps each file to its XDR type. A Soroban `TransactionMeta` seed is built
deterministically because the captured transactions do not include their
meta. `fuzz_test.go` checks that the embedded corpus and the files on disk
are the same payloads, so the two cannot drift apart.

To add a seed, add the base64 payload and its entry to
`testdata/manifest.json`, then run `go test ./pkg/fuzz`.

## Combining with `focus` assertions

Wrap assertion calls in `focus.SafeExec` inside a fuzz target so malformed
input becomes a reported failure instead of a panic:

```go
focus.SafeExec(t, "FuzzDecodeAndAssert", func() bool {
    return focus.AssertEnvelopeEqual(t, &env, &env)
})
```

See the full guide:
[docs/guides/fuzz_and_property_testing.md](../../docs/guides/fuzz_and_property_testing.md)
for native fuzzing, property-based tests with `rapid` or `gopter`, panic
safety, and CI settings.
