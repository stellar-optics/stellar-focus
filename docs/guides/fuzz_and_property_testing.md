# Fuzz and property-based testing with focus assertions

`stellar-focus` ships two building blocks for testing decoders and builders
with malformed or randomized input:

- **`pkg/fuzz`** — an embedded corpus of real captured XDR (envelopes,
  results and a built Soroban meta) plus seed corpora for the golden
  deserializers and template engine. The corpus is embedded with
  `//go:embed`, so it is available wherever the module is imported.
- **`pkg/focus/safe_exec.go`** — `focus.SafeExec` and `focus.SafeCall`
  recover panics and turn them into ordinary test failures. Every focus
  assertion runs behind the same guard, so malformed XDR produces a reported
  failure instead of crashing the test binary.

This guide shows how to combine them with Go's native fuzzing (`testing.F`),
property-based tests, and optional property libraries such as `rapid` or
`gopter`.

## Native Go fuzzing with `testing.F`

A fuzz target seeds `testing.F` from `fuzz.CorpusFor(typeName)`, decodes the
mutated bytes, and asserts through `focus` inside `Focus.SafeExec`. The
example below is copy-pasteable and runs with Go's standard toolchain:

```go
package mydextest

import (
    "testing"

    "github.com/stellar/go-stellar-sdk/xdr"

    "github.com/stellar-optics/stellar-focus/pkg/focus"
    "github.com/stellar-optics/stellar-focus/pkg/fuzz"
)

// FuzzDecodeAndAssert checks the invariant that any input which decodes as a
// TransactionEnvelope can be inspected by focus assertions without panicking.
func FuzzDecodeAndAssert(f *testing.F) {
    for _, seed := range fuzz.CorpusFor("TransactionEnvelope") {
        f.Add(seed)
    }

    f.Fuzz(func(t *testing.T, data []byte) {
        var env xdr.TransactionEnvelope
        if err := xdr.SafeUnmarshal(data, &env); err != nil {
            // Arbitrary bytes are not required to decode. Returning here keeps
            // the target focused on inputs that reached a valid envelope.
            return
        }

        // SafeExec converts any panic from a generated XDR accessor into a
        // normal test failure and returns false. The assertion also guards
        // itself; the explicit wrapper makes the panic boundary obvious.
        focus.SafeExec(t, "FuzzDecodeAndAssert", func() bool {
            if !focus.AssertEnvelopeEqual(t, &env, &env) {
                return false
            }
            _ = focus.AssertOperationCount(t, &env, len(env.Operations()))
            return true
        })
    })
}
```

Run it with:

```sh
go test ./pkg/... -run '^$' -fuzz FuzzDecodeAndAssert -fuzztime 30s
```

Seeds are committed automatically to `testdata/fuzz/FuzzDecodeAndAssert` when
a failure is found; commit a minimized crash input as a regression seed.

### Available corpora

| Function | Returns | Use for |
| --- | --- | --- |
| `fuzz.CorpusFor("TransactionEnvelope")` | `[][]byte` raw XDR | Envelope decoder / assertion fuzzing |
| `fuzz.CorpusFor("TransactionResult")` | `[][]byte` raw XDR | Result decoder / result-code assertions |
| `fuzz.CorpusFor("TransactionMeta")` | `[][]byte` raw XDR | Meta decoder / ledger-change assertions |
| `fuzz.Corpus()` | `[][]byte` raw XDR | Every XDR seed |
| `fuzz.Seeds()` | `[]fuzz.Seed` | Seeds with `Name`, `Type`, `Bytes`, `Note` |
| `fuzz.Types()` | `[]string` | Types the corpus covers |
| `fuzz.GoldenSeeds()` | `[]fuzz.GoldenSeed` | Golden fixture deserializer (JSON/YAML/text/TOML/compact) |
| `fuzz.TemplateSeeds()` | `[]fuzz.TemplateSeed` | Template interpolation engine |

Type names are matched loosely: `"TransactionEnvelope"`,
`"transaction_envelope"` and `"Transaction Envelope"` find the same seeds. An
unknown type returns an empty slice, not an error.

### Fuzzing golden deserialization

A useful downstream property is that malformed fixture files produce an
error, never a panic or an unbounded allocation:

```go
import (
    "testing"

    "github.com/stellar-optics/stellar-focus/pkg/focus"
    "github.com/stellar-optics/stellar-focus/pkg/fuzz"
    "github.com/stellar-optics/stellar-focus/pkg/golden"
)

func FuzzGoldenDeserializer(f *testing.F) {
    for _, seed := range fuzz.GoldenSeeds() {
        f.Add(string(seed.Format), seed.Data)
    }
    f.Fuzz(func(t *testing.T, format string, data []byte) {
        focus.SafeExec(t, "FuzzGoldenDeserializer", func() bool {
            serializer, err := golden.SerializerFor(golden.Format(format))
            if err != nil {
                return true
            }
            // Any format may reject arbitrary bytes. What must not happen is a
            // panic or a hang.
            _, _ = serializer.Unmarshal(data)
            return true
        })
    })
}
```

The corpus already contains valid documents in each format and corrupted
variants (truncated JSON, tab-indented YAML, duplicate keys, huge text
indices, empty input). Use `golden.SerializerFor(format).Unmarshal` for
in-memory bytes; `golden.Load`, `golden.LoadAs` and `golden.LoadAll` are the
file-path entry points.

## Property-based testing

A property test generates many inputs and checks an invariant that must hold
for all of them. With focus, the invariant is usually one of:

- **Round-trip:** encoding then decoding a value preserves it
  (`focus.AssertXDRRoundTrip`).
- **Equality is reflexive and symmetric:** an assertion against the same
  value passes, and swapping `want`/`got` changes only the diff.
- **No panic:** every malformed input produces a test failure, never a
  panic.
- **Determinism:** the same input produces the same result every time.

### With the standard library (no extra dependencies)

The repository's own `pkg/focus/property_test.go` uses `math/rand` with a
fixed seed so failures replay identically. This pattern requires no new
dependency:

```go
import (
    "math/rand"
    "testing"

    "github.com/stellar/go-stellar-sdk/xdr"

    "github.com/stellar-optics/stellar-focus/pkg/focus"
)

func TestEnvelopeRoundTripProperty(t *testing.T) {
    env := buildValidEnvelope(t)
    raw, err := env.MarshalBinary()
    if err != nil {
        t.Fatal(err)
    }

    r := rand.New(rand.NewSource(1))
    for i := 0; i < 1000; i++ {
        // Corrupt a random byte, then check that inspection never panics.
        mutated := append([]byte(nil), raw...)
        mutated[r.Intn(len(mutated))] ^= byte(r.Intn(256))

        var decoded xdr.TransactionEnvelope
        if xdr.SafeUnmarshal(mutated, &decoded) != nil {
            continue
        }
        focus.SafeExec(t, "TestEnvelopeRoundTripProperty", func() bool {
            return focus.AssertEnvelopeEqual(t, &decoded, &decoded)
        })
    }
}
```

### With `rapid`

[`pgregory.net/rapid`](https://github.com/flyingmutant/rapid) integrates with
`testing.T` and shrinks failing inputs. Add it to your own module with
`go get pgregory.net/rapid`; it is not a dependency of `stellar-focus`:

```go
import (
    "testing"

    "github.com/stellar/go-stellar-sdk/xdr"
    "pgregory.net/rapid"

    "github.com/stellar-optics/stellar-focus/pkg/focus"
)

func TestEnvelopeEqualityProperty(t *testing.T) {
    rapid.Check(t, func(t *rapid.T) {
        raw := rapid.SliceOfN(rapid.Byte(), 0, 256).Draw(t, "raw XDR")

        var env xdr.TransactionEnvelope
        if xdr.SafeUnmarshal(raw, &env) != nil {
            t.Skip() // generated bytes must not be a valid envelope
            return
        }

        focus.SafeExec(t, "TestEnvelopeEqualityProperty", func() bool {
            return focus.AssertEnvelopeEqual(t, &env, &env) &&
                focus.AssertXDRRoundTrip(t, &env, "TransactionEnvelope")
        })
    })
}
```

`rapid.Check` shrinks the generated byte slice to a minimal failing input.
Keep generated inputs small: the property is about safety and determinism,
not about transaction size.

### With `gopter`

[`github.com/leanovate/gopter`](https://github.com/leanovate/gopter) runs the
same idea as a generator plus a property predicate. Add it with
`go get github.com/leanovate/gopter`:

```go
import (
    "testing"

    "github.com/leanovate/gopter"
    "github.com/leanovate/gopter/gen"
    "github.com/leanovate/gopter/prop"

    "github.com/stellar/go-stellar-sdk/xdr"
    "github.com/stellar-optics/stellar-focus/pkg/focus"
)

func TestEnvelopeDecodeProperty(t *testing.T) {
    params := gopter.DefaultTestParameters()
    params.MinSuccessfulTests = 500
    properties := gopter.NewProperties(params)

    properties.Property("decoding never panics", prop.ForAll(
        func(raw []byte) bool {
            var env xdr.TransactionEnvelope
            if xdr.SafeUnmarshal(raw, &env) != nil {
                return true
            }
            return focus.SafeExec(t, "TestEnvelopeDecodeProperty", func() bool {
                return focus.AssertEnvelopeEqual(t, &env, &env)
            })
        },
        gen.SliceOf(gen.UInt8()),
    ))

    properties.TestingRun(t)
}
```

## Panic safety with `SafeExec`

`focus.SafeExec` and `focus.SafeCall` live in `pkg/focus/safe_exec.go`:

```go
// SafeExec runs fn and returns true only when it completes without a panic
// and returns true.
func SafeExec(t TB, assertion string, fn func() bool) (ok bool)

// SafeCall is for helpers that report failures themselves and return nothing.
func SafeCall(t TB, assertion string, fn func()) (ok bool)
```

Why this matters to a fuzzer:

- **A panic aborts the test binary.** An unexpected panic in a generated XDR
  accessor would destroy the fuzz worker instead of reporting a reproducible
  failure. `SafeExec` recovers it, reports through `TB.Errorf` and returns
  `false`.
- **Assertion failures and panics look different.** An assertion that finds a
  mismatch reports through `TB` without panicking and returns `false`. A panic
  produces a message containing `internal error while inspecting the value`
  and `This is a bug in stellar-focus`. Downstream projects can therefore
  tell a normal negative result from a catastrophic library bug:
  - `SafeExec(...) == false` with an assertion diff means the input failed
    the assertion as expected.
  - `SafeExec(...) == false` with an `internal error` message means a panic
    escaped into the guard; preserve the input and report it per
    [`SECURITY.md`](../../SECURITY.md).
- **`PanicError` preserves the cause.** The recovered panic is captured as a
  `*focus.PanicError` with the assertion name, the recovered value and a
  stack; `Unwrap()` returns the original error when the panic value was an
  error, so `errors.Is` and `errors.As` still work.
- **Output is deterministic.** The stack is captured for debugging but is not
  printed in the failure message, so fuzz output stays stable.

Do not use `recover()` manually around focus assertions in fuzz targets;
`safe_exec.go` is the supported boundary and produces the standard message.

## CI recommendations

- Run a fixed fuzz time in pull requests (`-fuzztime 15s`) and a longer
  scheduled fuzz job on `main` (minutes or hours).
- Keep `-run '^$'` so the fuzz target runs instead of the regular tests.
- Commit any generated `testdata/fuzz/Fuzz...` regression seed and ensure the
  normal test run (`go test ./...`) includes it as a seed.
- Run property tests with `-count=1` and a fixed seed for reproducibility;
  the existing `Makefile` target `test-props` runs `TestProperty*` tests with
  `-count=1`.
- Do not run fuzz targets under `-race` in the same job as benchmarks.

## Related documentation

- [`pkg/fuzz` README](../../pkg/fuzz/README.md) — corpus package quick
  reference.
- [Security and sanitization](../security/sanitization.md) — what to do with
  a crash input that may contain sensitive data.
- [Performance tuning](performance_tuning.md) — benchmark and allocation
  guidance for the same assertion path.
- [Architecture](../architecture.md) — `SafeExec`, `guard` and the
  never-panic contract.
- [Authoring assertions](../authoring_assertions.md) — how assertions use
  `SafeExec`/`guard`.
