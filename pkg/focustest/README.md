# pkg/focustest

`focustest` provides `TB`, a recording implementation of `focus.TB` that
captures failure messages instead of aborting the test. Use it to test your
own assertion helpers and check exactly what they report.

```go
tb := focustest.New()
myAssertion(tb, want, got)

msg, err := tb.Message()
if err != nil {
    t.Fatalf("%v", err)
}
if !strings.Contains(msg, "amount") {
    t.Errorf("unexpected failure message:\n%s", msg)
}
```

`TB` implements `focus.TB` (including `Helper`, `Errorf`, `Fatalf`, `Name`,
`Cleanup` and `TempDir`) and adds helpers for inspecting recorded output:

| Method | Purpose |
|---|---|
| `New()` | Return a fresh recording `TB` |
| `Failed()` | Report whether any error or fatal was recorded |
| `Output()` | Join all recorded messages with newlines |
| `Message()` | Return the single recorded message, or an error when the count is not one |
| `Errors`, `Fatals`, `Helpers`, `TestName` | Inspection fields |
| `ErrorCount()`, `FatalCount()`, `TotalCount()` | Count recorded messages |
| `LastError()`, `LastFatal()` | Return the most recent message |
| `ErrorsContaining(substr)`, `FatalsContaining(substr)` | Filter messages by substring |
| `FatalfCalled()` | Report whether `Fatalf` was called |
| `TempDir()`, `TempDirs()` | Create and list real temporary directories |
| `CleanupCount()`, `RunCleanups()` | Inspect and run registered cleanups in LIFO order |
| `Reset()` | Run cleanups and clear all recorded state |
| `AssertErrorCount(n)`, `AssertFatalCount(n)`, `AssertTotalCount(n)` | Check counts and return an error |
| `AssertErrorContaining(substr)`, `AssertFatalContaining(substr)` | Check message text |
| `AssertNoErrors()`, `AssertNoFatals()`, `AssertNoFailures()` | Check that nothing was recorded |

`Fatalf` records rather than aborting: a fake cannot end a goroutine safely.
Registrations made with `Cleanup` and `TempDir` are run by `RunCleanups` or
`Reset`.

See [docs/contributing/fake_test_harness.md](../../docs/contributing/fake_test_harness.md)
for a fuller guide.
