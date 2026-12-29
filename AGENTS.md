# Agent Rules

`eshu-collector-azure-cloud` is a standalone Eshu Azure cloud collector
satellite. It reads Azure control-plane metadata (fixtures by default; live
Resource Graph behind explicit opt-in and claim authorization) and emits
typed, versioned source facts over `collector-sdk/v1alpha1`. It never writes
graph truth, Postgres rows, or queue state.

## Hard invariants

- **Local CI parity:** Run `make ci` after the final edit (including doc or
  comment changes) before committing or pushing. Every gate must pass:
  `go vet`, `golangci-lint run`, `gofumpt`, `go mod tidy -diff`, the 500-line
  `.go` file cap, `go build`, `go test`, and `go test -race`.
- **Coverage floor:** Keep statement coverage at or above the 90% floor in
  `.github/workflows/ci.yml`. Never lower the floor, exclude packages, or
  weaken assertions.
- **Module and import boundary:** Never commit `replace` directives in
  `go.mod`. Require published Eshu SDK modules only. Keep `boundary_test.go`
  strict so no Eshu core or cross-collector imports enter the module.
- **File hygiene:** Every `.go` file must carry the MIT SPDX header
  (`// SPDX-License-Identifier: MIT` and `// Copyright (c) 2026 eshu-hq`) and
  stay at or below 500 lines. Every non-test Go package must have a `doc.go`.
- **Fail-closed live seam:** Fixture mode is the default. Zero-value live
  factories and missing credentials must fail closed; no default code path or
  test may make live Azure network calls.
- **Telemetry and logging contract:**
  - Wire telemetry through `github.com/eshu-hq/eshu-sdk/otel`
    (`BootstrapCollector`) with `eshu_dp_azure_*` metrics matching
    `manifest.yaml`.
  - Enforce explicit closed-set allowlists on all metric labels (never tenant
    IDs, subscription IDs, ARM IDs, regions, URLs, or credentials).
  - Pass explicit `metric.WithExplicitBucketBoundaries(...)` on every
    histogram.
  - Pass `context.WithoutCancel(ctx)` to `CollectTelemetry` and `Shutdown` so
    canceled claims still export deltas and flush spans.
  - Enforce `MaxResultBytes` / `MaxPageBytes` after attaching
    `Result.Telemetry` (drop `Result.Telemetry` with a bounded `stderr`
    `WARN` if telemetry alone pushes encoded bytes past the cap).
  - Keep `stdout` strictly pure `collector.Result` JSON; send all logs and
    health snapshots to `stderr` via canonical structured JSON logging with
    closed-set failure classes and zero raw stdin, URL, or secret echo.
- **Public repository hygiene:** Keep commits, code comments, and docs free of
  internal issue trackers or private links, and never bypass checks.
