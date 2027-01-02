# Telemetry, Tracing, and Structured Logging

`eshu-collector-azure-cloud` instruments every collection invocation through
`BootstrapCollector` from `github.com/eshu-hq/eshu-sdk/otel` and canonical
structured logging from
`github.com/eshu-hq/eshu-sdk/runtimecontract/telemetrycontract`.

The collector runs one claim per short-lived process invocation:

- **`stdout`** carries strictly pure `collector.Result` JSON (no logs, no
  status banners, no trailing noise).
- **`stderr`** carries canonical JSON log records emitted by `rt.Logger`
  (`telemetrycontract.NewLoggerWithWriter`), including operator health
  snapshots, telemetry overflow warnings, and bounded failure classifications.
- **Metrics** are captured in-process with an OpenTelemetry `ManualReader` and
  relayed to the host in `collector.Result.Telemetry` under the
  `eshu_dp_azure_` prefix declared in [manifest.yaml](../../manifest.yaml).
- **Traces** join the host's W3C Trace Context and optionally export over OTLP
  with a bounded, non-fatal shutdown timeout (500ms default).

## Bootstrap lifecycle

On every `--sdk-stdio` and local fixture invocation, `cmd/collector` calls
`otel.BootstrapCollector`:

1. **Trace context extraction:** Joins the host span from
   `request.trace_context` (`traceparent` / `tracestate`) when provided on
   `--sdk-stdio`, falling back to `TRACEPARENT` and `TRACESTATE` environment
   variables when `request.trace_context` is absent.
2. **In-process metrics:** Registers an `sdkmetric.ManualReader` with no
   external metric exporter required.
3. **Optional OTLP span export:** Disabled (zero overhead) unless
   `OTEL_EXPORTER_OTLP_ENDPOINT` is set to a valid, credential-free endpoint.
4. **Canonical stderr logger:** Writes JSON log records to `stderr` with
   `timestamp`, `severity_text`, `message`, `service_name`,
   `service_namespace`, `component`, `runtime_role`, and automatic `trace_id` /
   `span_id` / `severity_number` injection when a span is active.
5. **Canceled-context export & non-fatal flush:** Both
   `rt.CollectTelemetry` and `rt.Shutdown` receive `context.WithoutCancel(ctx)`
   so a canceled or timed-out claim still snapshots recorded metric deltas and
   flushes spans within the 500ms shutdown budget. Export or shutdown errors
   are logged as bounded `WARN` records on `stderr` and never fail fact
   collection.

## Metrics (`eshu_dp_azure_`)

Every counter and histogram exported in `collector.Result.Telemetry` uses the
`eshu_dp_azure_` prefix declared in `manifest.yaml`. All duration histograms
declare explicit seconds bucket boundaries:

```text
[0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300]
```

| Metric | Type | Unit | Closed-set labels |
|---|---|---|---|
| `eshu_dp_azure_claims_total` | Counter | `{claim}` | `status` |
| `eshu_dp_azure_api_calls_total` | Counter | `{call}` | `scope_kind`, `source_lane`, `operation`, `status_class` |
| `eshu_dp_azure_skip_token_resumes_total` | Counter | `{resume}` | `scope_kind`, `source_lane` |
| `eshu_dp_azure_facts_emitted_total` | Counter | `{fact}` | `scope_kind`, `source_lane`, `fact_kind` |
| `eshu_dp_azure_warnings_total` | Counter | `{warning}` | `scope_kind`, `source_lane`, `reason` |
| `eshu_dp_azure_collect_duration_seconds` | Histogram | `s` | `mode`, `outcome` |
| `eshu_dp_azure_fetch_duration_seconds` | Histogram | `s` | `source_lane`, `operation`, `status_class` |
| `eshu_dp_azure_freshness_lag_seconds` | Histogram (reserved, unemitted) | `s` | `scope_kind`, `source_lane` |

> **Reserved metric note:** `eshu_dp_azure_freshness_lag_seconds` is registered
> on `collector.Metrics` (`RecordFreshnessLag`) and reserved for future
> provider snapshot-freshness observations. Current production collection paths
> do not emit it in `collector.Result.Telemetry`.

### Closed-set label allowlists

Every label value passes through an explicit allowlist before recording; any
unrecognized value collapses to `unknown`:

| Label | Allowed values |
|---|---|
| `mode` | `fixture`, `live` |
| `status`, `outcome` | `succeeded`, `partial`, `failed`, `unknown` |
| `scope_kind` | `subscription`, `management_group`, `tenant`, `unknown` |
| `source_lane` | `resource_graph`, `resource_changes`, `arm_fallback`, `unknown` |
| `operation` | `resources_list`, `resource_changes_list`, `arm_fallback_get`, `unknown` |
| `status_class` | `success`, `throttled`, `error`, `unknown` |
| `fact_kind` | `azure_cloud_resource`, `azure_cloud_relationship`, `azure_tag_observation`, `azure_identity_observation`, `azure_dns_record`, `azure_image_reference`, `azure_resource_change`, `azure_collection_warning`, `cloud.resource`, `cloud.relationship`, `cloud.tag_observation`, `cloud.dns_record`, `cloud.warning`, `unknown` |
| `reason` | `partial_scope`, `permission_hidden`, `result_truncated`, `throttled`, `fallback_skipped`, `fallback_capped`, `stale`, `unsupported`, `redaction`, `unknown` |

Tenant IDs, subscription IDs, management group IDs, ARM resource IDs, regions,
resource names, tags, KQL text, URLs, and credential references are never used
as metric labels.

## Spans

| Span name | Brackets | Bounded attributes | Error status |
|---|---|---|---|
| `azure_cloud.collect` | Full claim collection (fixture or live) | `collector.mode`, `azure.scope_kind`, `azure.source_lane`, `azure.fact_count`, `azure.warning_count`, `azure.claim_status` | `codes.Error` with bounded failure class |
| `azure_cloud.fetch` | Each Resource Graph or resource-change page read (child of `azure_cloud.collect`) | `azure.scope_kind`, `azure.source_lane`, `azure.operation`, `azure.resumed`, `azure.row_count`, `azure.truncated` | `codes.Error` (`fetch_failed`) |

## Result byte budget (`MaxResultBytes` / `MaxPageBytes`)

The collector enforces `limits.max_result_bytes` (and `limits.max_page_bytes`,
default `16777216` bytes / 16 MiB, or `--max-result-bytes` in local mode)
**after** attaching `collector.Result.Telemetry`:

- If the encoded JSON fits within the cap, `Result.Telemetry` is included on
  `stdout`.
- If attaching `Result.Telemetry` pushes the encoded JSON over the cap while
  the facts-only result still fits, `Result.Telemetry` is dropped and a
  bounded canonical `WARN` record is written to `stderr` so collected facts
  survive within budget.
- If the facts-only result itself exceeds the cap, the invocation fails with a
  bounded `limit_exceeded` error.

## Environment variables

| Variable | Default | What it does |
|---|---|---|
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Unset (disabled) | OTLP trace collector endpoint (`host:port`, `http://host:port`, or `https://host:port[/prefix]`). Must not carry userinfo (`@`), query strings (`?`), or fragments (`#`). |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | `grpc` | OTLP transport protocol: `grpc` or `http/protobuf` (`http`). |
| `OTEL_EXPORTER_OTLP_INSECURE` | `false` | Set `OTEL_EXPORTER_OTLP_INSECURE=true` to disable TLS for bare `host:port` OTLP endpoints (also enabled automatically for `http://` endpoints). |
| `TRACEPARENT` | Unset | W3C `traceparent` fallback when `--sdk-stdio` request omits `trace_context`. |
| `TRACESTATE` | Unset | W3C `tracestate` fallback paired with `TRACEPARENT`. |

## Redaction and zero-leak guarantees

- **Closed-set error reporting:** All `stderr` failure logs, `health.last_error`
  values, and error span descriptions use closed-set failure class tokens (such
  as `invalid_sdk_request`, `unsupported_protocol`, `invalid_trace_context`,
  `claim_unauthorized`, `limit_exceeded`, `otlp_config_invalid`,
  `collection_failed`).
- **Zero raw input echo:** Malformed stdin JSON, unknown field names, invalid
  protocol strings, URLs, query parameters, and credentials are never echoed to
  `stderr`.
- **Malformed OTLP pre-check:** If `OTEL_EXPORTER_OTLP_ENDPOINT` contains
  embedded credentials (`@`), query parameters (`?`), fragments (`#`),
  whitespace, or an unsupported scheme, or if `OTEL_EXPORTER_OTLP_PROTOCOL` is
  unsupported, the collector emits a bounded `WARN` (`otlp_config_invalid`) to
  `stderr` without echoing the value and continues with in-process telemetry
  only.
- **Silenced OpenTelemetry global diagnostics:** Before OTLP exporter
  initialization, the collector binds `otel.SetLogger(logr.Discard())` and a
  discarding `otel.SetErrorHandler` so OpenTelemetry internal diagnostics (such
  as refused OTLP endpoint URLs or unreadable TLS certificate paths) never
  write plain-text lines or secrets to `stderr`.
- **Pure `stdout`:** `stdout` emits only the validated `collector.Result` JSON
  envelope; all diagnostics, warnings, and health snapshots go to `stderr`.
