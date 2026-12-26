# Multi-transaction capture bundles

A capture bundle groups the fixtures returned for several transactions in
their requested order. The CLI captures and verifies bundles with
`focus bundle capture` and `focus bundle verify`; the library API underneath
is in [`pkg/capture/bundle.go`](../../pkg/capture/bundle.go).

## Capture and verify from the command line

```sh
# Capture a setup transaction and the payment that depends on it.
focus bundle capture account-flow <setup-hash> <payment-hash> \
    --out testdata/account-flow --description "setup followed by payment"

# Read the hashes from a file: one per line, "#" comments, "-" for stdin.
focus bundle capture swaps --from-file swaps.txt --out testdata/swaps --network mainnet

# Capture offline from XDR dumps (<hash>.envelope.xdr, <hash>.result.xdr, ...).
focus bundle capture offline <hash> --file-source captures/ --out testdata/offline
```

The capture is all-or-nothing. Every transaction is fetched before any file
is written, so a hash that is not on the network, or an endpoint that fails
halfway, leaves `--out` exactly as it was. The manifest
(`<name>.bundle.json`) is written last. A name that is already there is
refused unless you pass `--force`.

A long bundle is checkpointed as it is fetched, under `.focus/`. If a capture
is interrupted, run the same command again with `--resume`. Transactions
already fetched are read back from the checkpoint rather than fetched again,
and the capture stays all-or-nothing:

```sh
focus bundle capture swaps --from-file swaps.txt --out testdata/swaps --resume
# resuming: 37 of 50 transaction(s) already fetched
```

Without `--resume`, an old checkpoint is discarded. The checkpoint is removed
once the bundle is written.

`focus bundle verify` re-checks every member of one or more manifests. A
directory stands for every `*.bundle.json` beneath it:

```sh
focus bundle verify testdata/account-flow/account-flow.bundle.json
focus bundle verify testdata/ --format junit --output bundles.xml
focus bundle verify testdata/offline/offline.bundle.json --file-source captures/
```

It shares `focus verify`'s output formats (`text`, `json`, `junit`, `tap`,
with `--output`) and exit codes. It exits 0 when every member matches,
2 when one has drifted, and 1 when one could not be checked. A member the
manifest lists but whose fixture is missing, or whose fixture records a
different transaction from the manifest, is reported as an error.

`focus verify <dir>` also recognises bundles. Every member present is checked
as a fixture like any other, and every manifest beneath the directory is read,
so a member it lists that is missing fails the run. To check a bundle on its
own, with its member order, use `focus bundle verify`.

## Manifest format

`focus/bundle/v1` is the `Bundle.Format` value. A bundle manifest records a
description, source network and endpoint, and an ordered `members` array.
Each transaction produces one member per captured record (normally envelope,
result, and meta). Member fields are `name`, `type`, `txHash`, optional
`ledger`, and RFC3339 `capturedAt`.

```json
{
  "format": "focus/bundle/v1",
  "description": "account setup followed by the first payment",
  "network": "testnet",
  "endpoint": "https://soroban-testnet.stellar.org",
  "members": [
    {
      "name": "setup_tx01_envelope.golden.json",
      "type": "TransactionEnvelope",
      "txHash": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "ledger": 12345678,
      "capturedAt": "2026-11-25T09:00:00Z"
    },
    {
      "name": "setup_tx01_result.golden.json",
      "type": "TransactionResult",
      "txHash": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "ledger": 12345678,
      "capturedAt": "2026-11-25T09:00:00Z"
    },
    {
      "name": "setup_tx02_envelope.golden.json",
      "type": "TransactionEnvelope",
      "txHash": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
      "ledger": 12345679,
      "capturedAt": "2026-11-25T09:00:00Z"
    }
  ]
}
```

The manifest does not currently store a network passphrase or a dependency
graph. Its member order preserves the order of requested transaction hashes
and the record order returned by the source; it does not claim or validate
causal dependencies. Passphrase provenance, when available, belongs to the
individual golden fixtures, not this `Bundle` schema.

## Capture with the library

`GatherBundle` accepts transaction hashes in the order to record them. It
fetches every requested transaction before writing fixture files, and writes
the manifest last:

```go
bundle, paths, err := capture.GatherBundle(
    ctx,
    src, // a configured capture.Source
    capture.BundleRequest{
        Hashes:      []string{setupHash, paymentHash},
        Description: "setup followed by payment",
        Prefix:      "account-flow",
    },
    "testdata/account-flow",
    time.Now(),
)
if err != nil {
    return err
}
_ = bundle
_ = paths
```

A fetch failure happens before any files are written. A later filesystem or
fixture-write error can still leave files already written, so this is not a
transactional filesystem operation. Reusing an existing prefix is rejected
unless `BundleRequest.Force` is true; a distinct prefix keeps captures
alongside one another.

Set `BundleRequest.Checkpoint` to a file path to make the fetch phase
resumable: each fetched transaction is recorded there, a later call with the
same path reads it back, and the file is removed once the bundle is written.
`capture.BundleCheckpointPath(prefix, hashes)` is the path the CLI uses.

`focus capture tx --batch hashes.txt` also captures many transactions, but a
failed transaction is reported while the batch carries on and there is no
manifest. Use `focus bundle capture` when the set belongs together.

## Verify members in CI

`LoadBundle` checks that the manifest is readable and has the supported
`format`; it does not validate a dependency graph (there is none in this
schema). `VerifyBundle` loads each member fixture, re-fetches its recorded
transaction record, and returns one `VerifyResult` per member in manifest
order:

```go
bundle, err := capture.LoadBundle("testdata/account-flow/account-flow.bundle.json")
if err != nil {
    return err
}
results := capture.VerifyBundle(ctx, src, "testdata/account-flow", bundle)
for _, result := range results {
    if result.Err != nil {
        return fmt.Errorf("%s: could not verify: %w", result.Path, result.Err)
    }
    if !result.Match {
        return fmt.Errorf("%s: fixture drifted: %v", result.Path, result.Diff)
    }
}
```

Use the same source network and passphrase as the captured fixtures. From the
command line, `focus bundle verify` does all of this and also checks that each
member's fixture records the transaction the manifest lists.
