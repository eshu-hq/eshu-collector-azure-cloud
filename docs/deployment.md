# Deployment, Configuration, and Operations

Everything the collector needs arrives in the host request (or CLI flags in
local mode). See [config.example.json](../config.example.json) for the source
shape.

## Quickstart (fixture mode)

Run the checked-in fixture proof with no Azure account and no live call:

```bash
KEY_FILE="$(mktemp)"
head -c 32 /dev/urandom > "$KEY_FILE"
go run ./cmd/collector \
  --redaction-key-file "$KEY_FILE" \
  --generation-id generation-fixture-1
```

Key-file behavior:
- A missing path fails (`read redaction key file: ...`) and a blank file fails
  (`redaction key: redaction key material must not be blank`), so the collector
  never runs keyless by accident.
- Omitting `--redaction-key-file` emits only resource and `managed_by`
  relationship facts (plus warnings); tag, identity, DNS, and image facts need
  a key, and the `resource_changes` lane fails without one.
- In production, mount a stable secret read-only at that path and keep it
  stable across runs so fingerprints remain comparable.

## Seed and install

The binary ships a `seed` subcommand backed by
`github.com/eshu-hq/eshu-sdk/collector/seed`:

```bash
collector seed --dest /collector-home \
  --image-ref ghcr.io/eshu-hq/eshu-collector-azure-cloud@sha256:<64-hex-digest>
```

When `--image-ref` is omitted, `seed` falls back to `$COLLECTOR_IMAGE_REF`.
Keep image references digest-pinned (`@sha256:...`).

## Configuration

In host mode (`--sdk-stdio`), the request carries `protocol_version`, the host
claim, and `config.source`:

| Name | Required | Default | What it does |
|---|---|---|---|
| `collector_instance_id` | Yes | `azure-instance-1` (local) | Instance that owns target policy |
| `targets` | Yes, at least one | None | Bounded Azure scope shards to read |
| `targets[].tenant_id` | Yes | None | Azure tenant for the shard |
| `targets[].scope_kind` | Yes | None | `subscription`, `management_group`, or `tenant` |
| `targets[].provider_scope_id` | Yes | None | Subscription, management group, or tenant identifier |
| `targets[].resource_type_family` | No | Empty (whole scope) | Provider namespace filter (e.g., `microsoft.compute`) |
| `targets[].location_bucket` | No | Empty (all locations) | Azure location filter (e.g., `eastus`) |
| `targets[].credential_ref` | For live reads | None | Name of the read-only credential; never a secret value |
| `targets[].source_uri` | No | `https://management.azure.com/` | Credential-free source address recorded on facts |
| `targets[].source_lane` | No | `resource_graph` | Read lane (`resource_changes` is fixture-only; `arm_fallback` is not served from fixtures) |
| `targets[].fencing_token` | No | `1` | Ordering token so a stale run cannot replace newer facts |
| `fixture_pages` | When `live` is `false` | None (`--pages` defaults to `testdata/resources_page1.json,testdata/resources_page2.json` in local mode) | Fixture files to read instead of Azure |
| `live` | No | `false` | Explicit opt-in to live Azure reads |
| `redaction_key_file` | No | Empty | Path to read-only key material |
| `limits.max_records_per_claim` | No | `10000` | Maximum facts in one claim (during additive dual-emission of `azure_*` + `cloud.*` facts, plan for ~2x fact and byte headroom on large scopes or shard via `resource_type_family`/`location_bucket`) |
| `limits.max_payload_bytes` | No | `1048576` | Maximum bytes in one fact payload |
| `limits.max_result_bytes` | No | `16777216` | Maximum bytes in the encoded `stdout` SDK Result (`limits.max_page_bytes` is also accepted; telemetry drops before facts if telemetry pushes past the cap; plan for ~2x byte headroom during dual-emission) |
| `limits.claim_timeout_seconds` | No | `300` | Maximum wall-clock seconds for one claim |

### Local flags

| Flag | Default | What it does |
|---|---|---|
| `--pages` | `testdata/resources_page1.json,testdata/resources_page2.json` | Comma-separated fixture page paths |
| `--input` | Empty | Alias for `--pages` (mutually exclusive with `--pages`) |
| `--targets` | Parity fixture target | JSON array of bounded Azure scope shards |
| `--collector-instance-id` | `azure-instance-1` | Collector instance that owns target policy |
| `--generation-id` | Derived per sweep | Durable generation id |
| `--redaction-key-file` | Empty (keyless) | Path to the read-only redaction key file |
| `--live` | `false` | Opt in to live seam (live runs go through `--sdk-stdio`) |
| `--max-records` | `0` (default) | Max records per claim |
| `--max-payload-bytes` | `0` (default) | Max payload bytes per fact |
| `--max-result-bytes` | `0` (default) | Max encoded SDK Result bytes |
| `--claim-timeout-seconds` | `0` (default) | Claim timeout in seconds |
| `--sdk-stdio` | `false` | Read one collector SDK host request from stdin |

### Environment variables

In collection mode, telemetry and tracing optionally read OpenTelemetry and
W3C Trace Context variables (`OTEL_EXPORTER_OTLP_ENDPOINT`,
`OTEL_EXPORTER_OTLP_PROTOCOL`, `OTEL_EXPORTER_OTLP_INSECURE=true`,
`TRACEPARENT`, `TRACESTATE`; all optional and disabled when unset — see
[Telemetry reference](reference/telemetry.md)). `seed` reads
`COLLECTOR_IMAGE_REF` when `--image-ref` is omitted. In live mode only
(`--sdk-stdio` with `"live": true`), `azidentity.NewDefaultAzureCredential(nil)`
(`cmd/collector/live.go`) reads standard Azure SDK variables matching the
active credential type:

| Variable | Used by | Notes |
|---|---|---|
| `AZURE_TENANT_ID` | Environment credential, workload identity | Microsoft Entra tenant ID |
| `AZURE_CLIENT_ID` | Environment credential, workload identity, user-assigned MI | Client ID or user-assigned MI selector |
| `AZURE_CLIENT_SECRET` | Environment service principal | Supply via secret store; never commit |
| `AZURE_CLIENT_CERTIFICATE_PATH` | Environment service principal | PEM or PKCS12 certificate path |
| `AZURE_CLIENT_CERTIFICATE_PASSWORD` | Environment service principal | Optional certificate password |
| `AZURE_CLIENT_SEND_CERTIFICATE_CHAIN` | Environment service principal | `true`/`1` to send `x5c` chain |
| `AZURE_FEDERATED_TOKEN_FILE` | Workload identity federation | Projected OIDC token file path |
| `AZURE_AUTHORITY_HOST` | All live credential types | Sovereign cloud Entra authority override |
| `AZURE_REGIONAL_AUTHORITY_NAME` | Confidential client credentials | Optional region name or `AutoDiscoverRegion` |
| `AZURE_TOKEN_CREDENTIALS` | `DefaultAzureCredential` | Restricts chain (`prod`, `dev`, or specific type) |
| `AZURE_ADDITIONALLY_ALLOWED_TENANTS` | Multi-tenant live reads | Semicolon-separated additional tenant IDs |

See [Azure read-only permissions](reference/azure-readonly-permissions.md)
for the exact RBAC roles, `scope_kind` mapping, and custom role JSON.

## Facts emitted

Mirrors `spec.emittedFacts` in [manifest.yaml](../manifest.yaml) (13 fact kinds:
8 Azure-specific kinds plus 5 canonical provider-neutral `cloud.*` kinds,
schema version `1.0.0`, `reported` confidence):

| Fact kind | What you get |
|---|---|
| `azure_cloud_resource` | One Azure resource seen in the scope |
| `azure_cloud_relationship` | One link between two Azure resources |
| `azure_tag_observation` | Tags seen on one Azure resource |
| `azure_identity_observation` | A managed identity or role assignment seen on a resource |
| `azure_dns_record` | One DNS record seen for an Azure DNS resource |
| `azure_image_reference` | A container or machine image a resource points at |
| `azure_resource_change` | One reported change to an Azure resource |
| `azure_collection_warning` | Part of the scope could not be read fully |
| `cloud.resource` | Canonical provider-neutral resource emitted alongside `azure_cloud_resource` |
| `cloud.relationship` | Canonical provider-neutral relationship emitted alongside `azure_cloud_relationship` |
| `cloud.tag_observation` | Canonical redaction-safe tag fingerprints emitted alongside `azure_tag_observation` |
| `cloud.dns_record` | Canonical fingerprinted DNS record emitted alongside `azure_dns_record` |
| `cloud.warning` | Canonical collection warning emitted alongside `azure_collection_warning` |

## Architecture and trust boundary

- **No direct persistence:** The collector never writes to Eshu's graph,
  Postgres, or any queue. Emitted facts feed the reducer phases
  `azure_resource_materialization` and `dns_record_materialization`.
- **Fail closed:** Zero-value live factories refuse to run; missing ambient
  identities fail closed; runs exceeding claim bounds fail rather than
  returning late or oversized evidence.
- **Partial visibility:** Unreadable resources or throttled scopes emit an
  `azure_collection_warning` fact instead of pretending coverage is complete.
- **Canonical stderr JSON logs and telemetry:** Each run emits canonical JSON
  logs to `stderr` (`telemetrycontract.NewLogger`) carrying effective limits,
  fixture-only flag, fact/warning counts, last success time and digest, or
  closed-set failure classes (never Azure IDs, names, tags, query text, URLs,
  untrusted stdin, or credential names). In-process `eshu_dp_azure_*` metrics
  relay through `collector.Result.Telemetry`; see
  [Telemetry reference](reference/telemetry.md).

## Troubleshooting

- **Missing tag, identity, DNS, or image facts:** Pass a redaction key file.
- **Live run refuses to start:** `live` defaults to `false`; enable it and
  confirm the ambient workload identity behind `credential_ref` is present.
- **Fixture run rejects target:** Fixture pages serve only `resource_graph` or
  `resource_changes`, never mixed lanes.
- **Result fails on a bound:** Shard the scope with `resource_type_family` or
  `location_bucket` before raising limits.

## Dependencies

| Dependency | Version or contract | Where pinned |
|---|---|---|
| `github.com/eshu-hq/eshu-sdk/collector` | `v0.6.1` | [go.mod](../go.mod) |
| `github.com/eshu-hq/eshu-sdk/factschema` | `v0.5.0` | [go.mod](../go.mod) |
| `github.com/eshu-hq/eshu-sdk/otel` | `v0.1.0` | [go.mod](../go.mod) |
| `github.com/eshu-hq/eshu-sdk/runtimecontract` | `v0.6.1` | [go.mod](../go.mod) |
| Host protocol | `collector-sdk/v1alpha1`, `process` adapter | [manifest.yaml](../manifest.yaml) |
| Eshu core compatibility | `>=0.1.1 <0.2.0` | [manifest.yaml](../manifest.yaml) |
| Producer identity | `dev.eshu.collector.azure-cloud`, version `0.2.1` | [manifest.yaml](../manifest.yaml) |

## Release

Run `make ci` before tagging (see [CONTRIBUTING.md](../CONTRIBUTING.md)).
Tag `v<manifest version>` on protected `main` to build, sign, and publish the
image with SBOM and provenance attestations. Manifest version, git tag, and
pinned image digest (`@sha256:...`) must agree.
