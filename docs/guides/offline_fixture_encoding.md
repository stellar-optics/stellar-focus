# Offline Fixture Encoding and Decoding with `focus encode`

Developers often need to turn a raw XDR payload — plucked from a debug log,
an RPC response, or a hex dump — into a reviewable golden fixture without
touching the network. `focus encode` does exactly that: it reads base64 or hex
XDR and writes a canonical `.golden.json` (or `.golden.yaml`) file, offline,
in one command.

The same encoding logic is available programmatically through
`pkg/focus.Encode`, so Go tests can generate golden fixtures dynamically and
compare them without spawning a subprocess.

## Prerequisites

Install the `focus` CLI once:

```sh
go install github.com/stellar-optics/stellar-focus/cmd/focus@latest
```

For the Go API, add the module:

```sh
go get github.com/stellar-optics/stellar-focus
```

---

## CLI Usage

### Encoding with an explicit type

```sh
focus encode "AAAAAgAAAACS05bpJAmO8a9V..." \
    --type TransactionEnvelope \
    --out testdata/payment.golden.json
```

The encoded result is a human-readable JSON fixture:

```json
{
  "format": "focus/v1",
  "type": "TransactionEnvelope",
  "xdr": "AAAAAgAAAACS05bpJAmO8a9V...",
  "decoded": {
    "type": "TransactionEnvelope",
    "value": { "V1": { "Tx": { "SourceAccount": "GCJNH…ZST6", "Fee": 100 } } }
  }
}
```

### Automatic type detection

Omitting `--type` tells the encoder to detect the XDR type automatically.
Detection is reliable for well-known types, but short payloads can be
ambiguous, so naming the type is preferred wherever the caller knows it:

```sh
focus encode "AAAAAgAAAACS05bpJAmO8a9V..." \
    --out testdata/envelope.golden.json
```

The detected type is recorded in the fixture's `"type"` field exactly as it
would be if `--type` had been given.

### Printing to standard output

Omitting `--out` prints the fixture to standard output, which is useful for
piping into another tool or for a quick sanity check:

```sh
focus encode "AAAAAgAAAACS05bpJAmO8a9V..." --type TransactionEnvelope
```

### Reading from standard input

Paste a payload from a log without constructing a shell argument:

```sh
cat envelope.xdr | focus encode --type TransactionEnvelope \
    --out testdata/payment.golden.json
```

### Adding a human-readable description

```sh
focus encode "AAAAAgAAAACS05bpJAmO8a9V..." \
    --type TransactionEnvelope \
    --out testdata/payment.golden.json \
    --description "a successful USDC payment on testnet"
```

The description is stored in the `"description"` field of the fixture and
appears in `focus verify` output when the fixture drifts.

---

## Hex and Base64 Support

Both hex strings (as found in core logs and many debugging tools) and standard
base64 strings are accepted. The encoder detects the encoding automatically:

```sh
# Base64 — the standard form from Horizon and Soroban RPC
focus encode "AAAAAgAAAACS05bpJAmO8a9V..." --type TransactionEnvelope

# Hex — the form `stellar-core` logs produce
focus encode "00000002000000009..." --type TransactionEnvelope
```

The fixture always stores the payload as base64, regardless of which form was
supplied, so fixtures are uniform across your test suite.

---

## Programmatic Encoding in Go Tests

`focus.Encode` turns any accepted `Value` — an `xdr.*` type, a base64 string,
raw `[]byte`, or an already-decoded `*lens.Value` — into a canonical base64
string and a decoded `*lens.Value` in one call. Use it when a test builds an
XDR value and needs to persist a canonical golden fixture without calling any
network endpoint.

```go
package payment_test

import (
    "encoding/json"
    "os"
    "testing"

    "github.com/stellar/go-stellar-sdk/xdr"
    "github.com/stellar-optics/stellar-focus/pkg/focus"
    "github.com/stellar-optics/stellar-focus/pkg/golden"
)

func TestBuildPaymentFixture(t *testing.T) {
    // Build the XDR value your code produces.
    env := BuildPaymentEnvelope(t, dest, 100_0000000)

    // Encode it to canonical base64 XDR and a decoded lens tree.
    b64, decoded, err := focus.Encode(env, "TransactionEnvelope")
    if err != nil {
        t.Fatalf("encoding envelope: %v", err)
    }

    // Write the fixture — readable in a PR diff and stable across runs.
    fixture := golden.Fixture{
        Format:      "focus/v1",
        Type:        decoded.Type,
        Description: "a successful USDC payment",
        XDR:         b64,
        Decoded:     decoded,
    }
    out, _ := json.MarshalIndent(fixture, "", "  ")
    if err := os.WriteFile("testdata/payment.golden.json", out, 0o644); err != nil {
        t.Fatalf("writing fixture: %v", err)
    }
}
```

### Round-trip check

After generating a fixture, verify that the encoding is lossless:

```go
focus.AssertXDRRoundTrip(t, env, "TransactionEnvelope")
```

A lossy encoder — one that drops a union arm or reorders an array — is caught
here rather than in a production failure.

### Asserting directly against the fixture

Once the file exists, every subsequent run loads and compares it:

```go
func TestPaymentMatchesFixture(t *testing.T) {
    env := BuildPaymentEnvelope(t, dest, 100_0000000)

    g := golden.New(t, golden.WithType("TransactionEnvelope"))
    g.Assert("payment", env)
}
```

Run with `-focus.update` to create or refresh the file on disk:

```sh
go test ./... -focus.update
```

---

## Common Flags

| Flag | Short | Default | Description |
|---|---|---|---|
| `--type` | | (auto-detect) | XDR type name, e.g. `TransactionEnvelope` |
| `--out` | | stdout | Output path (`.json` → JSON, `.yaml` → YAML) |
| `--description` | | | Human-readable note stored in the fixture |
| `--format` | | json | `json` or `yaml` (overridden by `--out` extension) |

---

## Error Cases

| Situation | Error message |
|---|---|
| Empty or whitespace-only payload | `no XDR payload` |
| Payload that is neither base64 nor hex | `neither base64 nor hex` |
| `--type` names a type the protocol does not define | decode error naming the unknown type |

---

## See Also

- [Golden Fixtures & CI Integration Guide](../golden_fixtures_guide.md) — how
  golden fixtures work, how to update them, and how to wire `focus verify` into
  CI.
- [`focus.Encode`](https://pkg.go.dev/github.com/stellar-optics/stellar-focus/pkg/focus#Encode)
  — Go API reference.
- [`focus encode` CLI](https://pkg.go.dev/github.com/stellar-optics/stellar-focus/cmd/focus)
  — full flag reference.
