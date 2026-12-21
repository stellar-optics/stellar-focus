# Protocol versioning: fixtures across upgrades

Stellar's protocol upgrades on a cadence — Soroban arrived with Protocol
20, and Protocols 21 and 22 each changed what transactions, metas and
ledger entries can contain. A test suite that keeps golden fixtures has to
answer three questions at every upgrade: which fixtures describe which
protocol version, which differences are the upgrade working as intended,
and which old fixtures are still earning their keep.

This guide is a strategy for those questions, not a catalogue of what any
particular upgrade changed: the specific XDR changes belong to the
protocol's own release notes, and a fixture strategy that depends on
remembering them will rot. The mechanisms it uses — golden fixtures,
ignore rules, `-focus.update`, `focus verify` — are described in the
[golden fixtures guide](../golden_fixtures_guide.md) and the
[CI integration playbook](../ci/integration_playbook.md); this guide is
about organising them around version boundaries.

## Layout: one directory per protocol version

The fixture format (`focus/v1`) records the XDR type, a description, the
base64 payload, the decoded tree, and — for captured fixtures — provenance.
It has no protocol-version field. The version therefore lives in the path,
the fixture name and the description, and the simplest scheme that keeps
all three honest is a directory per version:

```
testdata/
  v20/
    soroban_invoke.golden.json
    soroban_invoke.result.golden.json
  v21/
    payment.golden.json
    fee_bump.golden.json
  v22/
    payment.golden.json
```

Each test points its `Golden` at the directory for the version it asserts:

```go
g := golden.New(t,
    golden.WithDir("testdata/v21"),
    golden.WithType("TransactionEnvelope"),
)
g.Assert("payment", BuildPayment(dest, "100"))
```

Directory-per-version buys three things. A version's fixtures can be
verified, updated or deleted as a unit (`focus verify testdata/v20/`
checks exactly that set). A fixture's version is visible in every path a
failure message prints. And two versions of the "same" fixture — the v21
payment and the v22 payment — can coexist with the same name, so a diff
between them is a diff between two files rather than an edit nobody can
reconstruct.

The alternative is metadata: one flat directory, version encoded in fixture
names (`payment_v21.golden.json`) and descriptions. That works for a small
suite with one or two versions in flight, and `focus verify --filter` can
select by metadata such as `network:testnet` or `type:TransactionEnvelope`
— but note there is no protocol tag to filter on, so name-encoded versions
are selected by glob (`--filter 'payment_v21*'`) rather than by selector.
Once a suite carries three versions, directories are easier to reason
about than name prefixes. Whichever scheme is chosen, write the version
into the fixture `description` as well ("payment envelope, protocol 21
shape"): descriptions survive renames, and they are what a reviewer reads
first.

Naming within a directory should say what the fixture is, not when it was
made: `payment`, `fee_bump_inner_failed`, `soroban_invoke` — the scenario,
in the snake_case the operation and result-code names already use. Dates
and ledger numbers belong in provenance, where they are structured, not in
filenames, where they are not.

## Provenance: what was captured, from where

A fixture captured from a live network carries a `captured` block:

```json
"captured": {
  "network": "testnet",
  "networkPassphrase": "Test SDF Network ; September 2015",
  "ledger": 3966820,
  "txHash": "2b2e276a…",
  "at": "2026-08-05T12:00:00Z"
}
```

Network, ledger, transaction hash and capture time are what make a fixture
checkable later: `focus verify` re-fetches the transaction and reports
drift, and the ledger is what lets it fall back to a history archive when
RPC no longer retains the transaction. Hand-written fixtures carry no
provenance and are skipped by verify — reported as skipped, not silently
passed — because there is nothing on chain to check them against.

For protocol work, provenance answers the question directories cannot: a
fixture in `testdata/v21/` captured after the network moved to v22 is a v21
*directory* holding a v22 *transaction*, and only the capture time and
ledger reveal it. When an upgrade lands, audit the boundary directories by
capture time before trusting them as version exemplars. Conversely, a
historical fixture captured under an old protocol is evidence of that
protocol's shape precisely because its provenance predates the upgrade;
deleting its provenance to "tidy" it destroys the evidence.

## Ignore rules for deprecated arms

An upgrade typically adds union arms, fields or operation types, and
sometimes deprecates old ones. A comparison that spans the boundary — a
builder that now emits the new shape, asserted against a fixture recorded
under the old one — will differ at exactly those paths. That is what ignore
rules are for:

```go
g := golden.New(t,
    golden.WithDir("testdata/v21"),
    golden.WithType("TransactionEnvelope"),
    golden.WithOptions(focus.IgnorePaths("**.SeqNum")),
)
```

`golden.WithIgnorePaths(...)` is the tracked variant: it records the call
site so unused rules can be reported. Two behaviours keep ignore rules
honest across an upgrade:

- **Applied ignores are named in the failure output**, so a reviewer can
  see which paths the comparison chose not to check.
- **A rule that matches nothing is reported.** In a direct assertion, an
  ignore pattern matching no path fails the assertion even when the values
  are otherwise equal. For golden fixtures, running with
  `-focus.prune-ignores` warns about tracked rules that were never matched
  and prints a prune report. This is the signal that an upgrade removed or
  renamed the field a rule was written for — the rule is now dead weight
  that would silently absorb a future difference at a coincidentally
  matching path. Delete it; do not widen it until it matches again.

Scope ignore rules as narrowly as the upgrade allows. Ignoring a whole
subtree (`"**.Ext"`, say) to get past one deprecated arm also ignores every
future change inside that subtree, including the ones the next upgrade
makes deliberately. Prefer the specific arm or field, and put a comment at
the call site naming the protocol version that made the rule necessary, so
the person removing it later knows what changed:

```go
// Protocol 22 deprecated this arm; v21 fixtures still carry it.
// Remove when testdata/v21 is retired.
golden.WithIgnorePaths("**.DeprecatedArm")
```

(The path is illustrative; use the dotted path lens reports for the field
in question.)

## Updating fixtures at an upgrade: the playbook

`-focus.update` rewrites golden files from the values the tests actually
produce. At a protocol boundary that is a powerful and dangerous operation:
it will happily re-record a regression as the new expected behaviour. The
playbook below is mostly about reviewing, because the tooling makes
updating easy and only review makes it safe.

1. **Branch first.** Fixture updates land as their own pull request, or at
   least their own commit, separate from the code change that prompted
   them. A diff that mixes builder changes with forty re-recorded fixtures
   cannot be reviewed.
2. **Run the suite without updating.** The failures are the upgrade's
   footprint: which fixtures drifted, and at which field paths. Read them
   before overwriting anything; a failure at an unexpected path is a bug
   report, not an update candidate.
3. **Preview decoded-tree changes with `focus refresh --dry-run`.** When
   only the decoded rendering is stale — lens improved its formatting, or
   the protocol gained a field the tree now shows — `focus refresh
   testdata/v22/ --dry-run` shows what would change without writing, and
   `focus refresh testdata/v22/` rewrites only the decoded section,
   leaving the XDR and provenance untouched.
4. **Update on the branch:** `go test ./... -focus.update`. There is no
   dry-run flag for `-focus.update` itself; the branch plus `git diff` is
   the dry run.
5. **Review the decoded diffs, fixture by fixture.** The decoded tree
   beside the base64 exists for this moment. Every changed field should be
   explainable as "the upgrade did this" or "we changed the builder on
   purpose". A change nobody can explain is investigated, not accepted.
   Never blind-accept a bulk update because the suite goes green — green
   after `-focus.update` means only that the fixtures now match whatever
   the code produces.
6. **Check the ignore rules.** Run with `-focus.prune-ignores` and remove
   rules the upgrade made stale. Add new rules only for differences that
   are genuinely the boundary, scoped as above.
7. **Re-run without the flag** and confirm the suite passes against the
   committed fixtures, then verify captured fixtures against the network
   (next section) before merging.

## Verifying historical fixtures with `focus verify`

`focus verify` re-fetches each fixture carrying capture provenance from the
network and reports any that no longer match. Paths select what to check —
files, directories (searched recursively) or patterns — and with no path it
checks `testdata`:

```sh
focus verify testdata/v20/
focus verify testdata/v21/ testdata/v22/
```

`--since` narrows a run by **capture time**. It takes a duration counted
back from now, or an RFC3339 timestamp, and only fixtures captured after
that threshold are checked:

```sh
focus verify testdata/ --since 48h
focus verify testdata/ --since 2026-10-01T00:00:00Z
```

It is not a ledger number, and it does not select by protocol version: a
fixture captured yesterday from a historical transaction is "recent" by
this measure however old the transaction is, and a fixture with no capture
time is filtered out entirely. The run reports how many fixtures were
filtered, so a narrowed run that checked nothing cannot be mistaken for a
run that found nothing wrong. Use `--since` to keep a large suite's
per-commit verification fast — re-checking only what was captured recently
— and use path arguments, as above, to select a protocol version's
directory.

Historical fixtures are the other half of the story. RPC endpoints retain
only a window of history, so verifying a v20 fixture years later may fail
to fetch the transaction at all. `--archive-url` points verify at a history
archive for exactly that case, using the ledger recorded in the fixture's
provenance:

```sh
focus verify testdata/v20/ --network mainnet \
  --archive-url https://history.stellar.org/prd/core-live/core_live_001
```

Hand-written fixtures and fixtures captured with `--sanitize` are skipped
and reported as such. Exit status is 0 when every checked fixture matches,
2 when at least one has drifted, and 1 when a fixture could not be checked
at all — the distinction CI needs to tell "the chain moved" from "the
check broke". The [CI integration playbook](../ci/integration_playbook.md)
covers wiring this into a pipeline, including `--drifted-only` re-checks
and JSON/JUnit/TAP reports.

## Deprecation lifecycle: keep, ignore, quarantine, delete

Old-version fixtures do not all deserve the same fate. A workable lifecycle:

- **Keep** a fixture while any supported code path must still read, write
  or correctly reject that protocol's shape — a decoder that must handle
  historical transactions, an indexer replaying old ledgers, a builder
  still targeting the old version for a network that has not upgraded.
  Kept fixtures run in the normal suite and are verified like any other.
- **Ignore** (narrowly, per the rules above) when the fixture is still the
  right exemplar but one deprecated arm or field differs by design. The
  ignore rule names the boundary; the rest of the fixture still asserts.
- **Quarantine** when the fixture's value is historical evidence rather
  than a live assertion: move it out of the directories the suite asserts
  against, or mark the test skipped with the reason and the protocol
  version recorded. Quarantined fixtures should still be *readable* — a
  fixture nothing can decode any more is evidence of nothing — so a
  decode-only check (for example `focus.AssertXDRRoundTrip` over the
  stored payload) is a reasonable quarantine guard. Quarantine is a
  decision with a date on it, not a bin: record when it will be revisited.
- **Delete** when no supported code path touches that protocol's shape,
  the network no longer produces it, and the fixture's scenario is covered
  by a current-version fixture. Deleting is also right for a fixture whose
  provenance is gone and whose origin nobody can reconstruct: an
  unverifiable fixture asserting an unknown shape is worse than no fixture,
  because it still passes.

The trigger to move a fixture along this lifecycle is the upgrade itself,
reviewed while the context is fresh — not a later cleanup by someone
guessing why `testdata/v20/` exists.

## CI matrix suggestions

These are recommendations, framed for a suite that carries more than one
protocol version; adapt them to the versions actually supported:

- **Per pull request:** run the offline suite (`go test ./...`) against
  every version directory the code still supports. Golden assertions are
  offline and fast; there is no reason to sample.
- **Per pull request, narrowed:** `focus verify testdata/ --since 48h` (or
  `--drifted-only`) so recently captured fixtures are re-checked against
  the chain without re-fetching the whole corpus on every commit.
- **Nightly or weekly:** a full `focus verify` over each version directory,
  with `--archive-url` for the historical ones, reporting drift as its own
  job so a network or retention failure (exit 1) is not confused with
  fixture drift (exit 2).
- **At an upgrade:** a matrix job per protocol version — one leg per
  `testdata/vNN/` directory — so the version that breaks is named by the
  job that failed, and the new version's directory can be added as a leg
  before the old one is retired.
- **Guard the update path:** CI should never run with `-focus.update`.
  Fixture changes arrive as reviewed diffs or not at all.

## Related guides

- [Golden fixtures guide](../golden_fixtures_guide.md) — fixture anatomy,
  recording updates, and CI integration.
- [CI integration playbook](../ci/integration_playbook.md) — `focus
  verify` in GitHub Actions and GitLab CI, exit codes and caching.
- [Fee-bump testing](fee_bump_testing.md) — a worked example of a fixture
  scenario worth carrying across versions.
- [Migrating from testify and go-cmp](../migration/from_testify.md) —
  replacing snapshot strings with golden fixtures.
