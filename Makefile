SHELL := bash
.SHELLFLAGS := -eu -o pipefail -c

GO ?= go
FUZZTIME ?= 30s
GOLANGCI_LINT_VERSION ?= v2.12.2

.PHONY: help test test-verbose cover bench fuzz tidy-check fmt-check fmt build vet lint smoke examples ci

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

cover:
	$(GO) test -race -covermode=atomic \
	  -coverprofile=coverage.out \
	  -coverpkg=./pkg/...,./internal/cli \
	  ./...
	$(GO) tool cover -func=coverage.out | tail -1

bench:
	$(GO) test -run '^$$' -bench . -benchmem -count 6 ./pkg/...

# Fuzzing with -fuzztime needs the fix for go.dev/issue/75804, which landed
# in Go 1.27.4. Older toolchains can fail a healthy target after the deadline;
# warn locally so the failure is not mistaken for a bug in the parser.
fuzz:
	@v="$$($(GO) env GOVERSION)"; v="$${v#go}"; major="$${v%%.*}"; rest="$${v#*.}"; minor="$${rest%%.*}"; patch="$${rest#*.}"; patch="$${patch%%[!0-9]*}"; patch="$${patch:-0}"; \
	if [ "$$major" -eq 1 ] && { [ "$$minor" -lt 27 ] || { [ "$$minor" -eq 27 ] && [ "$$patch" -lt 4 ]; }; }; then \
	  echo "warning: fuzzing with -fuzztime needs Go 1.27.4 or newer (found $$($(GO) env GOVERSION))"; \
	fi
	$(GO) test ./pkg/fuzz -run '^$$' -fuzz '^FuzzGoldenDeserializer$$' -fuzztime $(FUZZTIME) -fuzzminimizetime 10s
	$(GO) test ./pkg/fuzz -run '^$$' -fuzz '^FuzzInterpolate$$' -fuzztime $(FUZZTIME) -fuzzminimizetime 10s

tidy-check:
	$(GO) mod tidy
	git diff --exit-code -- go.mod go.sum || { echo "go.mod/go.sum are not tidy; run 'go mod tidy'"; exit 1; }

fmt-check:
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
	  echo "These files are not gofmt'd:"; echo "$$unformatted"; exit 1; \
	fi

fmt:
	$(GO) fmt ./...

build:
	$(GO) build ./...

vet:
	$(GO) vet ./...

lint:
	@command -v golangci-lint >/dev/null 2>&1 || { \
	  echo "golangci-lint is not on PATH. Install the pinned version:"; \
	  echo "  go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)"; \
	  exit 1; \
	}
	golangci-lint run

smoke:
	bash scripts/smoke.sh

examples:
	cd examples && npm ci && npm run typecheck

ci: tidy-check fmt-check build vet lint test cover fuzz smoke examples
