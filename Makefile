SHELL := bash
.SHELLFLAGS := -eu -o pipefail -c

GO ?= go
FUZZTIME ?= 30s
GOLANGCI_LINT_VERSION ?= v2.12.2

.PHONY: help test test-verbose cover fuzz tidy-check fmt-check fmt build vet lint smoke examples ci

help:
	@printf '%s\n' \
	  'Targets:' \
	  '  test          run the race-enabled test suite' \
	  '  test-verbose  run the race-enabled test suite with -v' \
	  '  cover         run tests with coverage and print the total' \
	  '  fuzz          run both fuzz targets for FUZZTIME (default $(FUZZTIME))' \
	  '  tidy-check    fail when go.mod or go.sum is not tidy' \
	  '  fmt-check     fail when any Go file is not gofmt-formatted' \
	  '  fmt           format all Go files' \
	  '  build         build every package' \
	  '  vet           run go vet on every package' \
	  '  lint          run golangci-lint' \
	  '  smoke         run the library smoke test (scripts/smoke.sh)' \
	  '  examples      install and type-check the examples npm project' \
	  '  ci            run the checks CI runs, in order'

test:
	$(GO) test -race ./...

test-verbose:
	$(GO) test -v -race ./...

bench:
	go test -run '^$$' -bench . -benchmem -count 6 ./pkg/...

lint:
	golangci-lint run

fmt:
	$(GO) fmt ./...

build:
	go build ./...
