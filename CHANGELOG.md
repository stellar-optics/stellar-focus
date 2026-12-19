# Changelog

Notable changes to stellar-focus. The library API is not frozen before 1.0
(see [docs/roadmap.md](docs/roadmap.md)); every signature change is listed
here.

## Unreleased

### Added

- `AssertContractDataChanged` pins one contract storage key's value before and
  after a transaction: created (`before == nil`), updated or removed
  (`after == nil`), in persistent, temporary (`WithDurability`) or instance
  storage (`InInstanceStorage`), on V0–V4 metas. `WithSpec` compares a struct
  by field name. A failure shows the actual values, the field that differs and
  the contract's other changed storage. (#428)
- `AssertContractUpgraded` and `AssertContractNotUpgraded` read the contract
  instance's executable before and after a transaction, so an upgrade through
  `update_current_contract_wasm` — or the absence of one — can be asserted.
  Failures print both WASM hashes in hex, with the code size when the meta
  carries the code. (#430)
- `AssertEventsContainInOrder` matches wanted events as an ordered
  subsequence, so unrelated events between them do not fail the test. (#429)
- `require` mirrors for all of the above.

### Changed: assertion signatures (#432)

Every exported assertion now takes `t focus.TB` first and `focus.Value` for the
XDR it checks. `Value` is `any`, so existing calls that pass the SDK type keep
compiling; what changes is that base64, raw bytes, pointers and decoded
`*lens.Value`s are accepted too. The `require` mirrors changed the same way.

| Assertion | Parameter | Was | Now |
|---|---|---|---|
| `AssertAccountFlags` | `op` | `xdr.Operation` | `Value` |
| `AssertContractWasmHash` | `op` | `xdr.Operation` | `Value` |
| `AssertInvokeHostFunctionArgs` | `op` | `xdr.Operation` | `Value` |
| `AssertLiquidityPoolWithdraw` | `op`, `poolID` | `xdr.Operation`, `xdr.PoolId` | `Value`, `Value` (hex, `xdr.PoolId`, pool-share asset or LedgerKey) |
| `AssertRevokeSponsorship`, `AssertRevokeAccountSponsorship`, `AssertRevokeSignerSponsorship` | `op` | `xdr.Operation` | `Value` |
| `AssertSetTrustLineFlags` | `op` | `xdr.Operation` | `Value` |
| `AssertClaimableBalanceID` | `result` | `xdr.OperationResult` | `Value` |
| `AssertClawbackClaimableBalanceMeta` | `meta`, `wantBalanceID` | `xdr.TransactionMeta`, `xdr.ClaimableBalanceId` | `Value`, `Value` |
| `AssertLedgerCloseMetaProtocol`, `AssertLedgerCloseTime` | `meta` | `xdr.LedgerCloseMeta` | `Value` |
| `AssertNoFootprintConflicts` | `txs` | `[]xdr.TransactionEnvelope` | `Value`: a slice of envelopes in any form (`[]xdr.TransactionEnvelope`, `[]string`, `[]focus.Value`, …) |
| `AssertContractDataDurability` | `key` | `xdr.ScVal` | `Value` (an `xdr.ScVal`, or a Go value converted as a contract writes it) |

These took `t TestingT` and now take `t TB`, with their XDR inputs, typed
`any` before, now spelled `Value`: `AssertAccountThresholds`,
`AssertClaimPredicateTree`, `AssertClawbackRevocation`,
`AssertContractDataDurability`, `AssertContractInstanceOwner`,
`AssertContractLogMessage`, `AssertContractPanicReason`,
`AssertFeeBumpInnerResultCode`, `AssertHashSigner`,
`AssertLiquidityPoolShares`, `AssertOfferPriceRatio`, `AssertOperationsMatch`,
`AssertPassiveOffer`, `AssertPreAuthTxSigner`, `AssertSignerWeight`,
`AssertSponsorshipTransition`, `AssertTradeVolume` and `AssertTrustlineFlags`.
`AssertAccountFlags`, the three `AssertRevoke*Sponsorship` assertions and
`AssertSetTrustLineFlags` in the table above also moved from `TestingT` to
`TB`. `AssertAuthInvocationTree`'s `xdrInput` is now spelled `Value`.

An AST test (`TestAssertionSignaturesAreConsistent`) keeps it this way: an
exported assertion must take `TB` first and `Value` for XDR inputs, with the
expectation-only SDK types (enums, amounts, expected structures) and two
non-XDR `any` parameters listed as explicit exceptions.

### Deprecated

- `focus.TestingT`: use `focus.TB`. The alias remains for one release.
