# Godoc Example Coverage

`pkg/focus` has around 150 assertions; `pkg/golden` is the fixture
read/write/lint entry point every one of them sits on top of. Runnable
`Example*` functions exist for one representative of each assertion
*family* below, plus the golden entry points, so `pkg.go.dev` shows at least
one worked usage per family rather than a bare signature. They compile and
run as part of `go test ./...`, so a broken example fails CI like any other
test.

This list tracks which families have one; add a row (and the example) when
a new family is added, and check an existing row off by adding a sibling
example when you touch that family for an unrelated reason.

| Family (file)            | Representative assertion         | Example                                        |
| ------------------------ | --------------------------------- | ----------------------------------------------- |
| equal                    | `AssertEnvelopeEqual`             | `pkg/focus/equal_example_test.go`                |
| asset_events              | `AssertAssetTransfer`             | `pkg/focus/asset_events_test.go`                 |
| ttl                       | `AssertTTLExtended`               | `pkg/focus/ttl_test.go`                          |
| fees                      | `AssertConsumedFeeWithin`         | `pkg/focus/examples_test.go`                     |
| account_flags             | `AssertAccountFlags`              | `pkg/focus/examples_test.go`                     |
| balance                   | `AssertBalanceChanged`            | not yet — see below                              |
| clawback                  | `AssertClawbackOp`                | not yet — see below                              |
| claimable                 | `AssertClaimableBalanceCreated`   | not yet — see below                              |
| dex_offers                | `AssertOfferCreated`              | not yet — see below                              |
| auth                      | `AssertContractAuthValid`         | not yet — see below                              |
| assert_ledger             | `AssertLedgerCloseMetaProtocol`   | not yet — see below                              |
| assert_soroban            | `AssertContractWasmHash`          | not yet — see below                              |
| assert_liquidity_pool     | `AssertLiquidityPoolWithdraw`     | not yet — see below                              |
| diagnostic_order          | `AssertDiagnosticEventOrder`      | not yet — see below                              |
| golden (fixture I/O)      | `Save` / `Load`                   | `pkg/golden/examples_test.go`                    |
| golden (static checks)    | `Lint`                            | `pkg/golden/examples_test.go`                    |

Rows marked "not yet" are tracked, not forgotten: each family's remaining
assertions already have thorough table-driven tests (see the matching
`*_test.go`), just not yet a runnable godoc `Example*`. Add one the next
time you are in that file for another reason, following the pattern in
`pkg/focus/examples_test.go`: build the input with plain XDR struct literals
(no `*testing.T`-only helper, since an `Example` function receives none),
run the assertion through `focus.Check` so the example works outside a test,
and end with an `// Output:` comment so `go test` verifies it.
