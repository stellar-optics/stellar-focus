# GitHub Action and pre-commit Hooks

The repository publishes a composite GitHub Action (`action.yml`) and pre-commit hook definitions (`.pre-commit-hooks.yaml`) so projects can run `focus verify` and `focus lint` without writing the install, caching and annotation glue themselves.

## Composite GitHub Action

The action downloads a release of the `focus` CLI, verifies its SHA-256 checksum against the release's `checksums.txt`, caches the binary, then runs `focus verify` and `focus lint`:

```yaml
name: Fixtures

on:
  pull_request:

permissions:
  contents: read

jobs:
  focus:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7

      # Pin a release tag for reproducible checks and cache hits.
      - uses: stellar-optics/stellar-focus@v0.2.0
        with:
          version: v0.2.0
          paths: testdata
          verify-args: --format github
```

The default `verify-args` is `--format github`, so drifted or errored fixtures become `::error file=...::message` annotations on the pull request; `focus verify` also appends a Markdown summary to `GITHUB_STEP_SUMMARY`. `focus lint` prints one problem per fixture, and the action turns each one into a `::error file=...::message` annotation too.

### Inputs

| Input | Default | Description |
|---|---|---|
| `version` | `latest` | Release tag to install, e.g. `v0.2.0`. Pin a tag for reproducible checks and cache hits. |
| `release-base-url` | `https://github.com/stellar-optics/stellar-focus/releases/download` | Release download base URL; override for mirrors or local self-tests. |
| `checksums-file` | `checksums.txt` | Checksums file published beside the release assets. |
| `paths` | `testdata` | Space-separated files, directories or patterns passed to both commands. |
| `verify` | `true` | Run `focus verify`. |
| `verify-args` | `--format github` | Extra arguments for `focus verify`. |
| `lint` | `true` | Run `focus lint`. |
| `lint-args` | `` | Extra arguments for `focus lint`. |
| `working-directory` | `.` | Directory the commands run in. |
| `cache` | `true` | Cache the installed binary keyed by OS, architecture and version. |

### Outputs

| Output | Description |
|---|---|
| `bin` | Absolute path of the installed `focus` binary. |

### Install and verification steps

1. Determine the runner OS and architecture (`Linux`/`Darwin`, `x86_64`/`arm64`) and download `focus_<version>_<os>_<arch>.tar.gz` from the release.
2. Download `checksums.txt` from the same release and find the entry for the archive.
3. Compute the archive's SHA-256 and fail with `::error::` if it does not match the published checksum.
4. Extract `focus` to the runner tool cache, add it to `PATH`, and print `focus --version`.

The archive layout is `focus` at the root, optionally beside `README.md` and `LICENSE`. The release workflow publishes archives as `focus_<tag>_<OS>_<arch>.tar.gz` plus a combined `checksums.txt`.

### Examples

Static lint and verify on pull requests, with a pinned binary:

```yaml
- uses: stellar-optics/stellar-focus@v0.2.0
  with:
    version: v0.2.0
    paths: "testdata testdata/soroban"
    verify-args: "--format github --drifted-only"
```

Verify only, against a data lake or archive:

```yaml
- uses: stellar-optics/stellar-focus@v0.2.0
  with:
    version: v0.2.0
    lint: "false"
    verify-args: "--format github --network mainnet --archive-url https://history.stellar.org/prd/core-live/core_live_001"
```

Lint only, with no network access:

```yaml
- uses: stellar-optics/stellar-focus@v0.2.0
  with:
    version: v0.2.0
    verify: "false"
    paths: testdata
```

### Self-test in this repository

The `action-selftest` job in `.github/workflows/ci.yml` builds a local release archive and `checksums.txt` from the current source, serves them over `127.0.0.1`, and runs `uses: ./` against the repository. That exercises download, checksum verification, install, binary caching and the annotation path in CI without waiting for a published release.

## pre-commit hooks

`.pre-commit-hooks.yaml` defines two hooks:

| Hook id | Entry | Files | Stages | Description |
|---|---|---|---|---|
| `focus-lint` | `focus lint` | `*.golden.json`, `*.golden.yaml`, `*.golden.yml`, `*.golden.txt` | default | Static fixture corruption check; no network. |
| `focus-verify` | `focus verify` | all | `pre-push`, `manual` | Re-check fixtures against the chain; needs network access. |

Add the repository to `.pre-commit-config.yaml`:

```yaml
repos:
  - repo: https://github.com/stellar-optics/stellar-focus
    rev: v0.2.0
    hooks:
      - id: focus-lint
      - id: focus-verify
        args: [testdata]
        stages: [pre-push, manual]
```

The hooks use `language: golang`, so pre-commit builds the `focus` command from the pinned revision; no manual install is needed.

Run the hooks across the repository:

```sh
pre-commit run focus-lint --all-files
pre-commit run focus-verify --hook-stage manual --all-files
```

## Related documentation

* [CI/CD Integration Playbook](integration_playbook.md) — workflow configurations, exit codes and report formats.
* [Container Image Guide](container_image.md) — running `focus` from the published distroless image.
* [SEP-54 Data Lake Source Guide](../guides/datastore_source.md) — verifying fixtures against a data lake.
