# Examples

This directory contains runnable examples demonstrating Stellar and Soroban workflows.

## Go test assertion guides

For offline Go tests using `stellar-focus`, see the
[Soroban constructor testing guide](../docs/guides/contract_constructor_testing.md)
and the [multisig and signatures cookbook](../docs/cookbook/multisig_and_signatures.md).
For fee-bump envelopes, [`fee_bump_test.go`](fee_bump_test.go) is the runnable
companion to the [fee-bump testing guide](../docs/guides/fee_bump_testing.md):
inner versus outer assertions, fee source versus source account, and
inner result-code isolation.
For claimable balance lifecycles and multi-operation transactions, see the
[claimable balances cookbook](../docs/cookbook/claimable_balances.md) and
[multi-operation pipelines cookbook](../docs/cookbook/multi_operation_pipelines.md).
For Protocol 23 metadata changes, see the
[Protocol 23 migration guide](../docs/guides/protocol_23_migration.md).

## Lifecycle Example (`lifecycle.ts`)

A TypeScript example that drives a full testnet flow and records the resulting
transaction hashes for `focus capture`:

1. **FUND** - Create a claimable balance (10 XLM)
2. **CLAIM** - Claim the balance by the designated claimant
3. **ATTEST** - Optionally invoke an attestation contract
4. **SETTLE** - Transfer 1 XLM through the native Stellar Asset Contract, which
   emits a Soroban contract event

The example uses `@stellar/stellar-sdk` v17 (`rpc.Server`) and handles both
Protocol 23 `TransactionMetaV4` operation events and older V3 metadata.

By default it generates throwaway keypairs and funds them through Friendbot, so
no secret keys are required. It writes the transaction hashes to
`examples/out/hashes.txt` in the `prefix hash` form accepted by
`focus capture tx --batch`.

### Prerequisites

- Node.js 22+ and npm (required by `@stellar/stellar-sdk` v17)
- For capturing fixtures and running the recorded Go test: Go 1.22+ and the
  repository toolchain (no network access is needed for the Go test)

### Setup

```bash
cd examples
npm install
```

### Run against testnet

```bash
# Type-check only (also runs in CI)
npm run typecheck

# Run directly with ts-node: generates two throwaway keypairs, funds them via
# Friendbot, runs fund/claim/settle, and writes out/hashes.txt
npm run dev

# Or build and run the compiled JavaScript
npm run build && npm run start
```

Expected output ends with:

```text
📝 Transaction Hashes:
   FUND: <hex tx hash>
   CLAIM: <hex tx hash>
   SETTLE: <hex tx hash>

   Saved to: .../examples/out/hashes.txt
```

### Configuration

Everything is optional. With no environment variables set, keypairs are
generated and funded through Friendbot on each run.

```bash
# Use existing testnet accounts instead of generating throwaway keypairs
export FUNDER_SECRET="SXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXX"
export CLAIMANT_SECRET="SXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXX"

# Optional: pin an existing testnet account for the attestation contract call
export ATTESTOR_SECRET="SXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXX"
export ATTESTATION_CONTRACT_ID="CXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXX"

# Optional endpoint overrides
export RPC_URL="https://soroban-testnet.stellar.org"
export FRIENDBOT_URL="https://friendbot.stellar.org"
```

When `FUNDER_SECRET` or `CLAIMANT_SECRET` is set, the account must already exist
on testnet. Placeholder secrets are no longer used.

### Capture fixtures and test offline

`out/hashes.txt` lists each transaction as `prefix hash`. Capture the batch from
the repository root:

```bash
go run ./cmd/focus capture tx --batch examples/out/hashes.txt --out examples/testdata/lifecycle
```

The checked-in `testdata/lifecycle/` fixtures come from one recorded run. The Go
test reads those fixtures and `out/hashes.txt` without making network calls:

```bash
go test ./examples/... -run TestLifecycleRecordedFixtures -v
```

`TestLifecycleRecordedFixtures` asserts with `stellar-focus` that:

- the fund transaction created a 10 XLM claimable balance for the recorded
  claimant (`AssertClaimableBalanceCreated`);
- the claim transaction removed that exact balance
  (`AssertClaimableBalanceRevoked`, with the id read from the fund result);
- the settle transaction invoked the native Stellar Asset Contract and emitted
  the `transfer` contract event with the recorded accounts and amount
  (`AssertEventEmitted` on Protocol 23 V4 metadata).

If you record a new run with new throwaway keypairs, re-capture with `--force`
and update the recorded account addresses in `examples/lifecycle_test.go`:

```bash
go run ./cmd/focus capture tx --batch examples/out/hashes.txt --out examples/testdata/lifecycle --force
```

### CI Integration

CI stays offline. The TypeScript job type-checks the example, and the Go test
suite runs `TestLifecycleRecordedFixtures` against the checked-in fixtures:

```yaml
- name: Type-check TypeScript examples
  run: |
    cd examples
    npm ci
    npm run typecheck

- name: Test examples against recorded fixtures
  run: go test ./examples/...
```

### Optional Attestation Contract

The `ATTEST` step is skipped unless `ATTESTATION_CONTRACT_ID` is set. The
default `SETTLE` step needs no deployed contract because it calls the built-in
native Stellar Asset Contract. If you want to exercise your own attestation
contract, deploy it on testnet and set `ATTESTATION_CONTRACT_ID`:

```rust
// soroban contract
#[contract]
pub struct AttestationContract;

#[contractimpl]
impl AttestationContract {
    /// Record that a claim occurred
    pub fn attest(env: Env, claimer: Address, claim_tx_hash: BytesN<32>) {
        claimer.require_auth();
        env.storage().instance().set(&claim_tx_hash, &claimer);
    }
}
```
