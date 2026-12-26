# Capturing from a SEP-54 Data Lake

Galexie exports Stellar ledger metadata to a **data lake**: Zstandard-compressed `LedgerCloseMetaBatch` objects stored in GCS, S3 or a filesystem. `capture.DatastoreSource` reads that format directly, so large historical captures do not go through rate-limited RPC or Horizon endpoints.

## Layout

A data lake root (`<ledgers-path>`) contains `.config.json` and, optionally, partition directories:

```text
<ledgers-path>/<partition>/<batch>.xdr.zst
```

When `batchesPerPartition` is `1`, the partition directory is omitted:

```text
<ledgers-path>/<batch>.xdr.zst
```

Partition and batch names encode their inclusive ledger range and a descending sort token, `0xFFFFFFFF - firstLedger`:

```text
FD054DFF--49984000-50047999/FD050F7F--50000000.xdr.zst
```

`DatastoreKey` builds this key from a `DatastoreConfig` and a ledger sequence. A single-ledger batch is named `FFFFFF9B--100.xdr.zst`; a multi-ledger batch is named `FFFFFF9B--100-101.xdr.zst`.

Each object is a Zstandard-compressed XDR `LedgerCloseMetaBatch`:

```text
struct LedgerCloseMetaBatch {
    uint32 startSequence;
    uint32 endSequence;
    LedgerCloseMeta ledgerCloseMetas<>;
};
```

`.config.json` records `networkPassphrase`, `version`, `compression`, `ledgersPerBatch` and `batchesPerPartition`:

```json
{
  "networkPassphrase": "Public Global Stellar Network ; September 2015",
  "version": "1.0",
  "compression": "zstd",
  "ledgersPerBatch": 1,
  "batchesPerPartition": 64000
}
```

Stores written before Galexie v23.0.0 have no `.config.json` and use the `.xdr.zstd` suffix. `DatastoreSource` falls back to one ledger per batch, 64,000 batches per partition, and tries both suffixes. A local store whose batch sizes differ from the defaults is found by scanning the ledger ranges in its object names.

## Go usage

```go
package mytest

import (
	"context"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
)

func TestCaptureFromDataLake(t *testing.T) {
	ctx := context.Background()
	src := capture.NewDatastoreSource("s3://aws-public-blockchain/v1.1/stellar/ledgers/pubnet")

	// Range queries read each batch object once and cache decoded ledgers.
	metas, err := src.ReadLedgerRange(ctx, 50_000_000, 50_000_010)
	if err != nil {
		t.Fatal(err)
	}
	if len(metas) != 11 {
		t.Fatalf("got %d ledgers", len(metas))
	}

	// A transaction is looked up through the ledger it closed in.
	records, err := capture.FetchTransaction(ctx, src, hash, 50_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_ = records // TransactionEnvelope, TransactionResult and TransactionMeta
}
```

`Transaction(hash)` alone returns `capture.ErrLedgerRequired`, because a data lake is laid out by ledger rather than indexed by transaction hash. `TransactionInLedger(ctx, hash, ledger)` reads the envelope, result and transaction meta. `LedgerEntry` returns `errors.ErrUnsupported`: the format holds ledger close metadata, not a ledger-entry index.

`DatastoreSource` implements `capture.Source`, `capture.NetworkPassphraseSource`, `capture.LedgerTransactionSource` and `capture.LedgerHeaderSource`, so it works with `Capture`, `Verify`, `FetchTransaction`, `CaptureLedgerRange` and the fallback sources.

### API summary

| Method | Purpose |
|---|---|
| `NewDatastoreSource(root)` | Open a filesystem path, `file://` URL, `s3://` or `gs://` data lake |
| `Config(ctx)` | Read and cache `.config.json` |
| `NetworkPassphrase(ctx)` | Report the configured network passphrase |
| `ForNetwork(name)` | Override the network name reported in provenance |
| `WithRemoteProvider(p)` | Use a custom `RemoteStorageProvider` (tests, proxies) |
| `WithCacheDir(dir)` | Change the disk cache for downloaded objects (default `.focus/cache`) |
| `LedgerHeaderAt(ctx, seq)` | Serve a ledger header as a `LedgerHeaderHistoryEntry` record |
| `ReadLedger(ctx, seq)` | Return the decoded `xdr.LedgerCloseMeta` of one ledger |
| `ReadLedgerRange(ctx, start, end)` | Return decoded close metadata for an inclusive ledger range |
| `TransactionInLedger(ctx, hash, ledger)` | Return envelope, result and meta records for a transaction |
| `DatastoreKey(cfg, seq)` | Build the SEP-54 object key for a ledger |
| `DatastorePartitionKey(cfg, seq)` | Build the partition directory name, or `""` when omitted |

## CLI usage

Pass `--datastore` a directory, `file://` URL, `s3://` URI or `gs://` URI:

```sh
# Record a transaction from a local data lake fixture.
focus capture tx 5769bf37e8a34532ed6aa0a400f21584acd67bbff3b1b158f233a592103a5d5b \
  --datastore pkg/capture/testdata/datastore --ledger 100 --out testdata/

# Verify stored fixtures against the same data lake.
focus verify testdata/ --datastore pkg/capture/testdata/datastore

# Use a public cloud data lake directly.
focus capture tx <hash> --datastore s3://aws-public-blockchain/v1.1/stellar/ledgers/pubnet --ledger 50000000
```

The network passphrase and network name come from `.config.json`; `--passphrase` can override the passphrase explicitly.

## Sample fixture

`pkg/capture/testdata/datastore` is a small valid data lake checked into the repository for tests and examples:

```text
.config.json
FFFFFF9B--100-101/FFFFFF9B--100.xdr.zst
FFFFFF9B--100-101/FFFFFF9A--101.xdr.zst
```

It holds ledgers 100 and 101 from testnet, with one failed fee-bump transaction at ledger 100. `TestDatastoreSourceReadsTheSampleFixture` reads it end to end; no network is used.

## Cloud credentials

Credentials are resolved through the standard provider chains:

* **S3** — `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and optional `AWS_SESSION_TOKEN` from the environment, then the shared credentials file (`AWS_SHARED_CREDENTIALS_FILE` or `~/.aws/credentials`) for `AWS_PROFILE`. Region comes from `AWS_REGION` or `AWS_DEFAULT_REGION` (default `us-east-1`). Requests are signed with AWS Signature Version 4.
* **GCS** — `GOOGLE_APPLICATION_CREDENTIALS`, then the gcloud application-default credentials file (`~/.config/gcloud/application_default_credentials.json`). Both service-account keys and `authorized_user` credentials are supported; access tokens are cached until shortly before expiry.
* **Public buckets** — `DatastoreSource` allows anonymous reads when no credentials are configured, so public data lakes such as `s3://aws-public-blockchain/v1.1/stellar/ledgers/pubnet` work without an account.

## Caching

* Decoded `LedgerCloseMeta` values are cached in memory, so repeated reads and range queries touching the same batch do not fetch or decompress it again.
* Remote objects are cached on disk under `.focus/cache/remote` (or `WithCacheDir`), keyed by URI and shared with the file source's remote cache.
* `.config.json` is read once and cached for the life of the source.

## Errors

* Missing ledgers and objects wrap `capture.ErrNotFound`.
* A batch whose declared range does not contain the requested ledger is rejected rather than silently trusted.
* Compression other than `zstd` is rejected with a clear configuration error; the decoder bounds decompressed memory to 256 MiB.
* `Transaction` wraps `capture.ErrLedgerRequired`; `LedgerEntry` wraps `errors.ErrUnsupported`.
