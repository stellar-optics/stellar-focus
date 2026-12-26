# Soroban Smart Contract Testing Guide

This guide walks through testing Soroban smart contracts in Go using `stellar-focus`.

Testing Soroban contracts with raw XDR strings or generic equality libraries produces opaque diffs when tests fail. `stellar-focus` provides high-level, XDR-aware assertions that inspect contract storage, return values, event streams, traps, diagnostic logs, and resource budgets, rendering plain-English diffs that show exactly which fields diverged.

A complete runnable test suite demonstrating all patterns in this guide is available in [`examples/soroban_test.go`](../examples/soroban_test.go).

> **Protocol 23 / V4 metadata:** Protocol 23 changed the shape of
> `TransactionMeta` and `LedgerCloseMeta`. See the
> [Protocol 23 Migration Guide](guides/protocol_23_migration.md) for the
> version support table and migration steps before re-capturing fixtures.

---

## Architecture of a Soroban Test

```mermaid
flowchart TD
    subgraph Execution["1. Invocation / Simulation"]
        Host["Soroban Host / Testnet RPC"] -->|"getTransaction / simulate"| Meta["TransactionMeta (v3/v4)"]
        Host --> Envelope["TransactionEnvelope"]
    end

    subgraph Assertions["2. Focus Assertions"]
        Meta --> A1["focus.AssertConstructorState<br/>(verify __constructor instance/persistent storage)"]
        Meta --> A2["focus.AssertReturnValue<br/>(inspect ScVal function output)"]
        Meta --> A3["focus.AssertEventsEqual<br/>(match emitted ContractEvent sequence)"]
        Meta --> A4["focus.AssertContractPanicReason<br/>(verify trapped panic symbol or error code)"]
        Meta --> A5["focus.AssertContractLogMessage<br/>(match env.logs() substring or regex)"]
        Envelope --> A6["focus.AssertSorobanResources<br/>(verify CPU instructions & storage footprint)"]
    end

    subgraph Failures["3. Diagnostic Output"]
        A1 & A2 & A3 & A4 & A5 & A6 --> Lens["Lens Diff Engine<br/>(Field-level differences, stroops, units, ScVal types)"]
    end
```

---

## Step 1: Testing Deployment & Constructor State

Soroban contracts initialize their state during deployment via `__constructor`. The constructor writes initial parameters to contract instance storage, persistent storage, or temporary storage.

Use `focus.AssertConstructorState` to assert that deployment properly configured the contract without manually traversing ledger entry changes:

```go
func TestContractDeployment(t *testing.T) {
    // meta is the transaction metadata resulting from contract deployment
    focus.AssertConstructorState(t, meta, focus.ConstructorState{
        ContractID: "CAIRC…DB3V",
        Owner:      "GAAQC…DZ7H",
        OwnerKey:   "admin",
        Entries: map[string]any{
            "decimals": uint32(7),
            "name":     "FocusToken",
            "supply":   uint64(1_000_000),
        },
    })
}
```

### What this checks:
- Verifies that the instance storage entry for `ContractID` was created.
- Verifies that `OwnerKey` ("admin") binds the expected account or contract address.
- Compares each key in `Entries` against instance or persistent storage.
- If a value diverges, the failure message pinpoints the differing key:

```text
AssertConstructorState: contract CAIRC…DB3V was initialized with different state — 1 difference

  differences (1):
    ~ decimals
        want  7
        got   6  (instance storage)
```

---

## Step 2: Asserting Function Return Values

When calling a contract method, the result is captured in `SorobanTransactionMeta.ReturnValue` as an `xdr.ScVal`.

Use `focus.AssertReturnValue` to verify output:

```go
func TestTokenBalance(t *testing.T) {
    // Assert the return value matches an expected ScVal (or primitive)
    focus.AssertReturnValue(t, meta, xdr.ScVal{
        Type: xdr.ScValTypeScvU64,
        U64:  &expectedBalance,
    })
}
```

If your contract specification (`[]xdr.ScSpecEntry`) is available, you can also use `focus.AssertReturnValueWithSpec` to decode typed structures, maps, or enums with named fields.

---

## Step 3: Matching Emitted Contract Events

Contracts emit events to signal state transitions to external listeners (such as transfers, mints, or approvals).

Use `focus.AssertEventsEqual` to assert on exact event sequences:

```go
func TestTransferEvent(t *testing.T) {
    focus.AssertEventsEqual(t, meta, []focus.Event{
        {
            ContractID: "CAIRC…DB3V",
            Topics:     []any{"transfer", userAccountID},
            Data:       xdr.ScVal{Type: xdr.ScValTypeScvU64, U64: &transferAmount},
        },
    })
}
```

### Flexible Matching
- Omit `ContractID` to match events emitted by any contract.
- Topics can be strings, symbols, addresses, or wildcards.
- Any discrepancy reports the exact event index and the mismatched topic or data payload.

### Events in Order, with Others Interleaved

`AssertEventsEqual` pins the whole list. When the test cares that some events
happened in a given order, but not about unrelated events between them — a
token contract's own bookkeeping, or a CAP-67 classic event in a V4 meta — use
`focus.AssertEventsContainInOrder`. It matches the wanted events as a
subsequence, with the same matcher rules and `EventOption`s:

```go
focus.AssertEventsContainInOrder(t, meta, []focus.Event{
    {Topics: []any{"approve"}},
    {Topics: []any{"transfer", from, to}},
    {Topics: []any{"burn"}},
})
```

A failure says how far matching got and lists the events after the last match:

```text
AssertEventsContainInOrder: matched 2 of 3 wanted event(s) in order; next wanted (#3): topics["burn"]
  wanted #1 matched event [1]
  wanted #2 matched event [3]

  events after the last match (event [3]) (2):
    [4] CAIRC…DB3V  topics["log"]  data u32(7)
    [5] CAIRC…DB3V  topics["mint"]  data u32(1)
```

---

## Step 3b: Pinning Contract Storage Before and After

`focus.AssertContractDataChanged` checks what an invocation did to one storage
key: the value before and the value after. `nil` before means the key was
created; `nil` after means it was removed.

```go
// DataKey::Balance(alice) went from 100 to 40. Go integers take the stored
// value's width, so 100 compares equal to an i128 holding 100.
focus.AssertContractDataChanged(t, meta, token, []any{"Balance", alice}, 100, 40)

// A struct value, compared by field name through the contract's spec.
focus.AssertContractDataChanged(t, meta, vault, "pos",
    map[string]any{"amount": 10, "owner": alice},
    map[string]any{"amount": 25, "owner": alice},
    focus.WithSpec(spec))

// Temporary storage, and a key in instance storage.
focus.AssertContractDataChanged(t, meta, contract, "nonce", nil, uint64(1),
    focus.WithDurability(xdr.ContractDataDurabilityTemporary))
focus.AssertContractDataChanged(t, meta, contract, "Admin", oldAdmin, newAdmin,
    focus.InInstanceStorage())
```

A failure shows the actual before and after values, names the struct field that
differs, and lists the contract's other storage the transaction changed.

### Contract Upgrades

`update_current_contract_wasm` rewrites the contract instance's executable.
`focus.AssertContractUpgraded` checks the WASM hash moved from one value to
another (a zero `fromHash` accepts any), and `focus.AssertContractNotUpgraded`
proves a path that must not upgrade left it alone:

```go
focus.AssertContractUpgraded(t, adminMeta, contract, oldHash, newHash)
focus.AssertContractNotUpgraded(t, strangerMeta, contract)
```

Both hashes are printed in hex on failure, with each WASM's code size when the
meta carries its ContractCode entry.

---

## Step 4: Testing Trapped Calls & Panic Reasons

When a contract call fails or panics (e.g. calling `panic_with_error!`), Soroban traps execution and records the failure in the transaction result and diagnostic event stream.

Use `focus.AssertContractPanicReason` to verify that the contract aborted for the expected reason:

```go
func TestUnauthorizedWithdrawal(t *testing.T) {
    // Assert the invocation trapped with contract error code 101
    focus.AssertContractPanicReason(t, metaOrResult, uint32(101))

    // Or assert on a custom panic symbol string
    focus.AssertContractPanicReason(t, metaOrResult, "InsufficientFunds")
}
```

### Failure Diagnostics
If the contract succeeded when it should have panicked, or trapped with a different error code, `AssertContractPanicReason` dumps the host's error trace:

```text
AssertContractPanicReason: transaction trapped with Error(Contract, #102), want Error(Contract, #101)

  host diagnostic events (2):
    [0] fn_call     depth 0  contract CAIRC…DB3V  topics["withdraw"]
    [1] error       depth 0  Error(Contract, #102)
```

---

## Step 5: Matching Diagnostic Log Messages

Soroban contracts emit runtime logs via `env.logs()`. Diagnostic events carry these strings in the transaction metadata.

Use `focus.AssertContractLogMessage` to search diagnostic logs using literal substrings or regular expressions:

```go
func TestContractLogging(t *testing.T) {
    // Literal substring matching
    focus.AssertContractLogMessage(t, meta, "deposit 500 stroops")

    // Regular expression matching (enclosed in /.../)
    focus.AssertContractLogMessage(t, meta, `/deposit \d+ stroops for account G[A-Z0-9]+/`)
}
```

If no log message matches the pattern, `AssertContractLogMessage` prints every diagnostic event emitted during the invocation so you can immediately see what the contract actually logged.

---

## Step 6: Verifying Resource Budgets & Fees

Transactions on Soroban must declare resource limits for CPU instructions and disk read/write bytes. Overestimating wastes reserve fees; underestimating causes the transaction to abort with `txSOROBAN_INVALID`.

Use `focus.AssertSorobanResources` and `focus.AssertResourceFee` to verify resource configurations:

```go
func TestResourceBudget(t *testing.T) {
    // Check CPU instructions, read bytes, and write bytes
    focus.AssertSorobanResources(t, envelope, 500_000, 1024, 2048)

    // Check refundable resource fee
    focus.AssertResourceFee(t, envelope, 25_000)
}
```

---

## Step 7: Protocol 23 (CAP-67) Unified Asset Events & Fee Events

In Protocol 23 (`TransactionMetaV4`), classic operations (payments, path payments, DEX trades, clawbacks, mints, burns) emit Stellar Asset Contract-style events under `Operations[i].Events`.

Use `focus.AssertAssetTransfer` to assert a single transfer (including optional `ToMuxedID`), or `focus.AssertAssetEvents` to assert an ordered sequence of `TransferEvent`, `MintEvent`, `BurnEvent`, and `ClawbackEvent`:

```go
func TestCAP67AssetEvents(t *testing.T) {
    // Single transfer with offline SAC contract ID verification
    focus.AssertAssetTransfer(t, metaV4, focus.TransferEvent{
        From:      sender,
        To:        recipient,
        Asset:     "native",
        Amount:    int64(25_0000000),
        ToMuxedID: uint64(424242),
    }, focus.WithNetworkPassphrase("Test SDF Network ; September 2015"))

    // Ordered sequence across a path payment or DEX trade
    focus.AssertAssetEvents(t, metaV4, []focus.AssetEvent{
        focus.TransferEvent{From: sender, To: pool, Asset: "native", Amount: int64(100_0000000)},
        focus.MintEvent{To: recipient, Asset: "USDC:" + issuer, Amount: int64(50_0000000)},
    })
}
```

Transaction-level fee charges and Soroban refunds live in `TransactionMetaV4.Events` and can be asserted with `focus.AssertFeeEvents` and `focus.AssertNetFeeCharged`:

```go
func TestFeeEvents(t *testing.T) {
    focus.AssertFeeEvents(t, metaV4,
        focus.FeeEvent{Stage: focus.FeeStageBeforeAllTxs, Account: sender, Amount: 1_500_000},
        focus.FeeEvent{Stage: focus.FeeStageAfterTx, Account: sender, Amount: -450_000},
    )
    focus.AssertNetFeeCharged(t, metaV4, 1_050_000)
}
```

---

## Step 8: Verifying Authorization Signatures

`focus.AssertContractAuthValid` (used to build authorization fixtures in earlier steps) checks who authorized a call and what they authorized, but — deliberately — not the signature itself: that needs the network passphrase, which an assertion checking only structure is never handed. `focus.AssertSorobanAuthSignaturesValid` is the assertion that is handed it, and it verifies the cryptography: that the named account's own key signed exactly that nonce, expiration ledger and invocation tree, for that network.

```go
func TestAuthorizationSignatureValid(t *testing.T) {
    focus.AssertSorobanAuthSignaturesValid(t, envelope, network.TestNetworkPassphrase, latestLedger)
}
```

The `ledger` argument is the ledger a test means to evaluate the transaction at — often the ledger a captured simulation ran against — and is compared against each entry's `SignatureExpirationLedger`. A fixture captured long enough ago that this has since passed is expected, not a bug; pass `focus.WithIgnoreSorobanAuthExpiration()` to verify only the cryptography:

```go
func TestAuthorizationSignatureValidIgnoringExpiration(t *testing.T) {
    focus.AssertSorobanAuthSignaturesValid(t, envelope, network.TestNetworkPassphrase, 0,
        focus.WithIgnoreSorobanAuthExpiration())
}
```

The assertion recognizes one signature convention — a `Signature` that is a vector of `{public_key, signature}` maps, the shape the Soroban example and test "account" contracts use. A custom account contract with its own convention is reported as unrecognized rather than guessed at, since what such a contract accepts as proof is up to it, not something an offline assertion can know. An entry naming a contract address, rather than an account, is skipped for the same reason: a contract has no Ed25519 key of its own.

---

## Using `pkg/focus/require` for Fatal Assertions

Every assertion in `pkg/focus` has an identical mirror in `pkg/focus/require` that calls `t.Fatalf` on failure, stopping execution immediately when a prerequisite step fails:

```go
import (
    "github.com/stellar-optics/stellar-focus/pkg/focus"
    "github.com/stellar-optics/stellar-focus/pkg/focus/require"
)

func TestLifecycle(t *testing.T) {
    // Must succeed before continuing test execution:
    require.ConstructorState(t, deployMeta, focus.ConstructorState{...})

    // Assert further steps:
    focus.AssertReturnValue(t, invokeMeta, expectedOutput)
    focus.AssertContractLogMessage(t, invokeMeta, "executed successfully")
}
```

---

## Running the Runnable Example

Check out [`examples/soroban_test.go`](../examples/soroban_test.go) to see a complete runnable suite:

```sh
go test -v ./examples/...
```

## Step 7: Simulated Auth, Fee Floor, and Restore

Simulation results (from `pkg/simulate` or captured RPC responses) can be asserted without re-simulating:

```go
focus.AssertSimulatedAuth(t, sim, "G...", focus.ContractCall{Contract: "C...", Function: "transfer"})
focus.AssertSimulatedMinResourceFeeBelow(t, sim, 500_000)
focus.AssertRestoreRequired(t, sim) // or AssertNoRestoreRequired
focus.AssertSimulatedWrites(t, sim, expectedLedgerKey)
```

These check shapes/budgets (not exact volatile snapshots). Auth shape is exact because signer changes are breaking.

See the [Protocol 23 Migration Guide](guides/protocol_23_migration.md) for the
version 4 metadata shapes, assertion support table, and fixture re-capture
workflow.
