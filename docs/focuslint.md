# focuslint: a static checker for focus misuse

`focus lint` (see `focus lint --help`) checks fixture *files*. `focuslint`
checks the Go *source* that calls into package `focus`, catching mistakes
that otherwise surface only in review:

1. `focus.AssertXxx(...)` whose bool result is explicitly discarded with
   `_ =` — the assertion still runs, but a caller who wrote `_ =` meant to
   silence something.
2. A Stellar secret seed literal (`S` + 55 base32 characters) hard-coded in
   source, rather than derived with `focus.TestAccount`.
3. A test-code helper function that reports a failure through `t.Error`,
   `t.Errorf`, `t.Fatal` or `t.Fatalf` without first calling `t.Helper()`, so
   a failure points at the helper instead of its caller.
4. `t.Parallel()` called after earlier statements in a test function, rather
   than as its first statement.
5. A `require.Xxx` call (from `pkg/focus/require`, which already stops the
   test via `t.Fatal`) run in a `defer` or a `go` statement, where `Fatal`
   from any goroutine but the test's own has no effect.

## Install: `go vet -vettool`

```sh
go build -o focusvet ./cmd/focusvet
go vet -vettool="$(pwd)/focusvet" ./...
```

This works everywhere `go vet` does, with no extra configuration.

## Install: golangci-lint module plugin

golangci-lint only loads a third-party `go/analysis` analyzer from a binary
it was *built with the plugin registered in* — its standard release cannot
load one at runtime. To add focuslint to a golangci-lint build:

1. Create a tiny plugin module that registers `focuslint.Analyzer` with
   golangci-lint's plugin registry (`github.com/golangci/plugin-module-register/register`):

   ```go
   package main

   import (
       "github.com/golangci/plugin-module-register/register"
       "golang.org/x/tools/go/analysis"

       "github.com/stellar-optics/stellar-focus/pkg/focuslint"
   )

   func init() {
       register.Plugin("focuslint", func(settings any) (register.LinterPlugin, error) {
           return &plugin{}, nil
       })
   }

   type plugin struct{}

   func (p *plugin) BuildAnalyzers() ([]*analysis.Analyzer, error) {
       return []*analysis.Analyzer{focuslint.Analyzer}, nil
   }

   func (p *plugin) GetLoadMode() string { return register.LoadModeSyntax }
   ```

2. Add it to a `.custom-gcl.yml` and build with
   [`golangci-lint custom`](https://golangci-lint.run/plugins/module-plugins/):

   ```yaml
   version: v2.x.y
   plugins:
     - module: github.com/stellar-optics/stellar-focus
       import: github.com/stellar-optics/stellar-focus/pkg/focuslint/golangciplugin
   ```

3. Enable it in `.golangci.yml`:

   ```yaml
   linters:
     enable:
       - focuslint
   ```

This repository's own CI lints with the standard `golangci-lint-action`
release, not a custom build, so focuslint runs here only through
`go vet -vettool` (see `.github/workflows/ci.yml`'s `build` job), not as a
golangci-lint plugin — rebuilding golangci-lint in CI for one in-repo
analyzer was judged not worth the extra build step and its own maintenance.
A downstream project that already builds a custom `golangci-lint` can wire
it in with the steps above.
