// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

// Command collector is the standalone Eshu Azure cloud collector satellite
// binary. It observes Azure provider truth from fixtures and emits versioned
// source facts through the published SDK stdio contract
// (collector-sdk/v1alpha1).
//
// It runs in three modes:
//
//   - seed subcommand: installs this binary and the embedded manifest into
//     --dest (optionally stamping a digest-pinned --image-ref or
//     $COLLECTOR_IMAGE_REF) through github.com/eshu-hq/eshu-sdk/collector/seed.
//   - --sdk-stdio (host protocol): reads one collector SDK host request from
//     stdin, collects the claim-authorized scope, and writes one SDK Result to
//     stdout. The host owns admission, identity, projection, persistence, and
//     recovery; this binary never commits facts or writes graph truth.
//   - local fixture flags (default): collects the configured fixture pages
//     (--pages or --input) for one synthesized fixture claim and writes the
//     SDK Result to stdout. This is the fixture proof path; it issues no live
//     Azure call.
//
// Fixture mode is the default. Live transport stays behind an explicit opt-in
// (--live, or "live": true in a stdio request) and the gated live seam, which
// fails closed until a read-only adapter is injected. No default code path and
// no test issues a live Azure request. Credentials are referenced by NAME
// only; a credential value or name is never read from config and never logged.
//
// Telemetry and logging follow the Eshu SDK OpenTelemetry contract
// (github.com/eshu-hq/eshu-sdk/otel): in-process eshu_dp_azure_* counters and
// explicit-bucket duration histograms relay through collector.Result.Telemetry,
// azure_cloud.collect and azure_cloud.fetch spans join host W3C traceparent
// context (from req.TraceContext or TRACEPARENT/TRACESTATE) with bounded OTLP
// flush, and canonical structured JSON logs write strictly to stderr so stdout
// remains pure collector.Result JSON.
package main
