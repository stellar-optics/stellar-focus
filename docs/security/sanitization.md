# Security and data sanitization for shared fixtures

Golden fixtures are real XDR captured from a Stellar network. Mainnet
transactions are public, but a fixture captured from a private or staging
network can contain data that must not be committed to a public repository:
text memos with customer notes or email addresses, account data values with
tokens or personally identifiable information (PII), and — worst of all — an
Ed25519 secret seed pasted into a `ManageData` name or a Soroban string
argument by mistake.

`stellar-focus` provides two masking layers in `pkg/capture`:

| Layer | Code | What it protects |
| --- | --- | --- |
| Sanitization | `pkg/capture/sanitize.go` | Text memos, data entry values, and secret-key-shaped strings |
| Deterministic anonymization | `pkg/capture/anonymize.go` | Public account addresses (`G...`), replaced with valid mock accounts |

Both layers rewrite the XDR itself, so the `decoded` section of the fixture
is rendered from the masked payload and contains no unmasked copy. A masked
fixture is marked in its provenance and is not verified against the chain
(`focus verify` reports it as skipped, not as drift).

## Automated sanitization: `capture.Sanitizer`

`capture.Sanitizer` has three independent switches. The CLI flag `--sanitize`
turns all three on; the individual flags select one each.

| Go field | CLI flag | Effect |
| --- | --- | --- |
| `MaskMemo` | `--mask-memo` (alias `--sanitize-memos`) | Replaces every text memo with `[REDACTED_MEMO]` |
| `ScrubData` | `--scrub-data` | Replaces every data entry value with `[REDACTED_DATA]` |
| `ScrubKeys` | `--scrub-keys` | Replaces secret-key-shaped strings with `[REDACTED_SECRET_KEY]` |

The placeholders are exported constants: `capture.RedactedMemo`,
`capture.RedactedData`, and `capture.RedactedSecretKey`.

### Masking rules

- **Text memos.** Only `MemoTypeMemoText` memos are masked. Hash and ID memos
  are not changed by `MaskMemo`.
- **Data values.** `ScrubData` rewrites `xdr.DataValue` wherever it appears: the
  value of a `ManageDataOp` in an envelope and the value of a `DataEntry`
  ledger entry. The name of the data entry is left alone unless `ScrubKeys`
  also matches it.
- **Secret keys.** `ScrubKeys` walks the whole decoded XDR value and replaces
  every match of the regex `S[A-Z0-9]{55}` — an `S` followed by 55 base32
  characters — in strings and variable-length byte slices. This includes memo
  text, data entry names and values, and Soroban `String`, `Symbol` and
  `Bytes` values. Fixed-size byte arrays (hashes and public keys) are not
  scanned, because they are binary rather than text.

The secret-key pattern is deliberately loose. A string that only looks like a
seed is masked too. A missed secret costs far more than an over-eager mask.

### What sanitization does not mask

Sanitization is targeted, not a general-purpose redactor. Review the decoded
fixture for anything identifying that the rules do not cover:

- account addresses (`G...`), contract IDs (`C...`) and muxed account IDs;
- memo hashes, memo IDs, transaction hashes and signatures;
- asset issuers, amounts, operation details and ledger keys;
- arbitrary Soroban `ScVal` values that are not strings or bytes containing a
  key-shaped pattern.

Account addresses have their own deterministic layer, described next.

### Using the sanitizer in Go

```go
import "github.com/stellar-optics/stellar-focus/pkg/capture"

sanitizer := capture.Sanitizer{
    MaskMemo:  true,
    ScrubData: true,
    ScrubKeys: true,
}

safe, err := sanitizer.Sanitize(records)
if err != nil {
    return err
}
// safe[i].Sanitized is true; pass safe to capture.Capture to write fixtures.
```

From the CLI:

```sh
focus capture tx <hash> --out testdata/ --sanitize
# or pick individual masks
focus capture tx <hash> --out testdata/ --mask-memo --scrub-data --scrub-keys
```

## Deterministic address pseudonymization: `capture.Anonymize`

Public account addresses are replaced by **valid, checksummed Stellar
addresses** derived deterministically from the original address. The original
`G...` key cannot be recovered from the pseudonym, and the pseudonym passes
normal StrKey validation.

### How a pseudonym is derived

For each address the implementation computes:

```text
pseudonym = StrKey(AccountID, SHA-256("stellar-focus-masked-account:<seed>:<address>"))
```

The result is encoded with `strkey.VersionByteAccountID`, so every pseudonym
is a syntactically valid `G...` Ed25519 public key with a valid CRC checksum.

### Referential equality is preserved

The address is a pure function of `(seed, original address)`:

- the same real account maps to the **same** pseudonym everywhere in the
  fixture set — a payment source and destination, an operation source, a
  fee-bump payer, a signer, a trade counterparty;
- the same address maps to the same pseudonym across separate calls that use
  the same seed, so no external mapping table is required;
- a different seed produces a different pseudonym for the same address, which
  lets teams use a distinct namespace per environment;
- a muxed account keeps its muxed ID while its underlying Ed25519 key is
  replaced, so the muxed relationship is preserved;
- non-address signer keys (for example pre-authorized transaction hashes) are
  left unchanged.

Address fields covered are `xdr.AccountId`, `xdr.MuxedAccount` and
`xdr.SignerKey`. Contract addresses, `ScAddress`, and hashes are not
rewritten by this layer. Check them separately before publishing a fixture.

### API

```go
// Pseudonymize every address in a slice of records (seed 0).
masked, err := capture.Anonymize(records)

// Use a team-specific seed; same seed preserves the mapping.
masked, err := capture.AnonymizeWithSeed(records, 42)

// Pseudonymize a single envelope without mutating the input.
maskedEnv := capture.AnonymizeEnvelope(env, 42)
```

From the CLI:

```sh
focus capture tx <hash> --out testdata/ --mask-addresses --sanitize
```

`--mask-addresses` records `"anonymized": true` in the fixture's `captured`
provenance. `--sanitize` records `"sanitized": true`. Either mark makes
`focus verify` skip the fixture, because a rewritten payload no longer hashes
to its transaction and its signatures no longer verify.

### Order of operations in the CLI

The CLI applies address masking first, then sanitization, then builds the
fixture. Both flags can be combined in one capture:

```sh
focus capture tx <hash> --out testdata/ --mask-addresses --sanitize
```

## Pre-commit checklist for open-source repositories

Use this checklist before committing captured `.golden.json` fixtures to a
public GitHub repository.

- [ ] **Confirm the fixture is needed.** Prefer synthetic fixtures built by
      hand when they prove the same behavior. Capture real mainnet data only
      when the scenario requires it.
- [ ] **Identify the source network.** Mainnet fixtures are public; a fixture
      from a private, pre-launch or staging network must be masked.
- [ ] **Mask account addresses.** Run with `--mask-addresses` (or
      `capture.Anonymize`). Confirm the fixture contains no real `G...`
      address and that `captured.anonymized` is `true`.
- [ ] **Sanitize sensitive data.** Run with `--sanitize` (or
      `capture.Sanitizer`) to mask text memos, data values and secret-key
      shaped strings. Confirm `captured.sanitized` is `true`.
- [ ] **Search the raw and decoded fixture for secrets.** Grep for
      `S[A-Z0-9]{55}` seeds, API keys, bearer tokens, email addresses, URLs
      with credentials, and any known private keys. The sanitizer's pattern
      only catches seed-shaped strings in strings and byte slices.
- [ ] **Review memos and data entries manually.** Non-text memos, data entry
      names, Soroban payloads and contract IDs are not masked automatically.
- [ ] **Check the decoded section.** The `decoded` tree is generated from the
      masked XDR; verify it contains no unmasked copy of a secret or PII.
- [ ] **Never paste credentials into a command line.** `--rpc-url` can carry
      an API key. Use `FOCUS_RPC_URL` or a config file, and keep keys out of
      shell history and issues.
- [ ] **Review the staged diff.** `git diff --cached` shows exactly what will
      be published; a fixture diff is reviewable because the decoded tree is
      stored beside the XDR.
- [ ] **Rotate any secret that was committed.** Masking after the fact does
      not remove it from Git history. If a real seed or token reached a
      commit, treat it as compromised, rotate it, and scrub history before
      pushing.

## If a secret is committed

1. Rotate or revoke the credential immediately. Assume it is compromised.
2. Remove the fixture or rewrite it with `--sanitize --mask-addresses`.
3. Rewrite Git history to remove the leaked blob, or open a new repository
   history if the secret was pushed publicly.
4. Report a vulnerability in `stellar-focus` itself through the process in
   [`SECURITY.md`](../../SECURITY.md); never open a public issue for it.

## Related documentation

- [Architecture](../architecture.md) — package layout and the capture
  pipeline (`pkg/capture/sanitize.go`, `pkg/capture/anonymize.go`).
- [Golden fixtures guide](../golden_fixtures_guide.md) — fixture anatomy and
  recording updates.
- [Protocol versioning guide](../guides/protocol_versioning.md) — why
  masked fixtures are skipped by `focus verify`.
- [Security policy](../../SECURITY.md) — threat model and reporting.
