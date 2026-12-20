# Integration Playbook

## Simulation resource regression checks

Use `focus verify` on captured simulation fixtures (`*.simulation.json`) to re-simulate and compare resource budgets.

```sh
focus verify testdata/simulations --sim-tolerance 10
```

- Reports per-resource deltas (instructions, read/write bytes, min resource fee, footprint entries).
- Regressions above tolerance fail with exit code 2.
- Improvements above tolerance are reported but do not fail by default.
- Use `--update-baseline` to rewrite simulation fixtures after an intended change.

JSON output (`--format json`) includes per-resource numbers in `diffs`/details.
