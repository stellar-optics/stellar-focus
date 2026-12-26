# Container Image

The `focus` CLI is published as a distroless, multi-architecture container image for container-based CI jobs and one-off captures.

## Image details

* **Base image:** `gcr.io/distroless/static-debian12:nonroot` — static binary only, no shell or package manager, non-root user `65532:65532`.
* **Architectures:** `linux/amd64` and `linux/arm64`.
* **Entrypoint:** `focus` (`ENTRYPOINT ["/usr/local/bin/focus"]`).
* **Registry:** `ghcr.io/stellar-optics/stellar-focus`.
* **Tags:** every release tag (e.g. `v0.2.0`) and `latest`.
* **Build:** multi-stage `Dockerfile` that compiles a static binary with `CGO_ENABLED=0` and stamps the version through `-X github.com/stellar-optics/stellar-focus/internal/cli.Version`.

## Pull and run

```sh
docker pull ghcr.io/stellar-optics/stellar-focus:latest
docker run --rm ghcr.io/stellar-optics/stellar-focus:latest --version
```

Mount a repository to verify or lint fixtures:

```sh
docker run --rm \
  -v "$PWD:/work" -w /work \
  ghcr.io/stellar-optics/stellar-focus:v0.2.0 \
  verify testdata/ --format github
```

Capture from a local SEP-54 data lake:

```sh
docker run --rm \
  -v "$PWD:/work" -w /work \
  ghcr.io/stellar-optics/stellar-focus:v0.2.0 \
  capture tx <hash> --datastore /work/testdata/datastore --ledger 100 --out testdata/
```

## Container-based CI

GitHub Actions can run the job inside the image:

```yaml
jobs:
  verify-fixtures:
    runs-on: ubuntu-latest
    container:
      image: ghcr.io/stellar-optics/stellar-focus:v0.2.0
    steps:
      - uses: actions/checkout@v7
      - run: focus verify testdata/ --format github
```

Because the image is distroless, commands such as `sh` or `ls` are not available inside it; run `focus` directly as the container command.

## Release pipeline

`.github/workflows/release.yml` runs on `v*` tags and:

1. Builds `focus` for Linux and macOS on amd64 and arm64, packages `focus_<tag>_<OS>_<arch>.tar.gz`, and publishes a combined `checksums.txt` on the GitHub release.
2. Attaches build provenance attestations to the release archives with `actions/attest-build-provenance`.
3. Builds and pushes the multi-arch image to GHCR with Buildx `--sbom=true` and `--provenance=mode=max`, which attaches SBOM and SLSA provenance attestations to the image manifest.
4. Runs a smoke test inside the published image (`focus --version` must equal the release tag).
5. Signs the image digest keylessly with `cosign`.
6. Scans the image digest with Trivy and fails the release on unfixed `HIGH` or `CRITICAL` vulnerabilities.

Verify the signature and attestations of a published image:

```sh
cosign verify ghcr.io/stellar-optics/stellar-focus:v0.2.0 \
  --certificate-identity-regexp 'https://github.com/stellar-optics/stellar-focus/.*' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

docker buildx imagetools inspect ghcr.io/stellar-optics/stellar-focus:v0.2.0
```

## Building locally

```sh
docker build --build-arg VERSION=dev -t focus:dev .
docker run --rm focus:dev --version
```

For a cross-platform local build:

```sh
docker buildx build --platform linux/amd64,linux/arm64 --build-arg VERSION=dev -t focus:dev .
```

The continuous integration workflow builds the image for `linux/amd64` and checks that `docker run --rm focus:ci --version` reports the stamped version, so a broken Dockerfile or version injection is caught before a release.

## Related documentation

* [GitHub Action and pre-commit Hooks](github_action.md) — install the CLI without a container.
* [CI/CD Integration Playbook](integration_playbook.md) — exit codes, report formats and caching.
* [SEP-54 Data Lake Source Guide](../guides/datastore_source.md) — bulk ledger capture from a data lake.
