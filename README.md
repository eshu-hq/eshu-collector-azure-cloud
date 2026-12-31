# eshu-collector-azure-cloud

> **Experimental / unverified on a live Azure tenant.** This collector passes
> offline unit and fixture tests, has not completed live Azure tenant cutover
> proof, and is excluded from default `eshu-deploy` deployments.

This collector reads Azure control-plane resource data and hands
Eshu typed source facts about what exists in an Azure scope, how
those resources relate, and what changed. Within Eshu's end-to-end
context graph and supply-chain story, it supplies the read-only
Azure cloud resource, identity, DNS, tag, and container/machine
image reference evidence that Eshu reducers join with repository,
build, and deployment facts to trace code and images to running
cloud infrastructure. The collector only collects and returns
evidence; it stores nothing itself.

```mermaid
flowchart LR
    A[Azure, or fixture files] --> C[This collector]
    C --> H[Eshu host process]
    H --> E[Eshu core]
```

In text: Azure (or fixture files) -> this collector -> Eshu host
process -> Eshu core.

## When to use it

Use it when Eshu needs evidence about Azure resources in a
subscription, management group, or tenant-level scope, including
their tags, identities, DNS records, image references, and
reported changes.

## When not to use it

- Don't use it as a live Azure browser or reporting tool.
  It returns facts to the Eshu host; it has no user interface.
- Don't expect a live Azure read without opting in. Live
  transport needs the explicit `live` opt-in plus an ambient
  read-only credential, and it fails closed when either is
  missing.
- Don't use it for non-Azure clouds or for Azure data-plane
  contents (object data, secrets, or record payloads).

## How Eshu runs it

The host runs one claim per process invocation.
It starts the binary with `--sdk-stdio`, writes one
`collector-sdk/v1alpha1` request to stdin, and reads one result
from stdout. The host owns admission and storage; this binary
never commits facts itself.

## Quickstart

Run the checked-in fixture proof — no Azure account and no live
call. The redaction key file holds secret material that
fingerprints tag, identity, DNS, and image values before they can
be emitted, so create a throwaway local one first:

```bash
KEY_FILE="$(mktemp)"
head -c 32 /dev/urandom > "$KEY_FILE"
go run ./cmd/collector \
  --redaction-key-file "$KEY_FILE" \
  --generation-id generation-fixture-1
```

That prints one SDK result full of facts to stdout and one health
line to stderr. Any non-blank file works as key material; a
missing or blank file at a path you pass fails the run on
purpose, so the collector never runs keyless by accident. In
production, mount a stable secret read-only and never commit it.
Omitting `--redaction-key-file` also works, but then only
resource and `managed_by` relationship facts (and any warnings)
are emitted; tag, identity, DNS, and image facts need a key,
and the `resource_changes` lane fails without one. See [Deployment](docs/deployment.md#quickstart-fixture-mode) for what
happens next.

## Environment variables

In collection mode, local options are CLI flags on `cmd/collector` and live
opt-in is set through `config.source.live: true` in the `--sdk-stdio` host
request. Telemetry and tracing read the standard OpenTelemetry variables
(`OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_EXPORTER_OTLP_PROTOCOL`,
`OTEL_EXPORTER_OTLP_INSECURE`, `TRACEPARENT`, `TRACESTATE`; all optional and
disabled by default — see [Telemetry reference](docs/reference/telemetry.md)).
The `seed` subcommand reads `COLLECTOR_IMAGE_REF` when `--image-ref` is
omitted. In live mode only, `azidentity.NewDefaultAzureCredential`
(in `cmd/collector/live.go`) resolves the ambient workload identity
and reads the standard Azure SDK credential variables when the
matching credential type is used (system-assigned managed identity
needs none, and fixture mode reads none). See the full table in
[Deployment — Environment variables](docs/deployment.md#environment-variables).

## Required permissions and least-privilege roles

Fixture mode needs no Azure account or permissions. Live mode reads
Azure management-plane metadata only through Azure Resource Graph
(`Microsoft.ResourceGraph/resources/read`); it never modifies
resources and requires no data-plane permissions (`DataActions`
stays empty). Grant the workload identity named by
`targets[].credential_ref` at the claimed scope one of:

- **Built-in Reader role** (`acdd72a7-3385-48ef-bd42-f606fba81ae7`)
  at the claimed subscription, management group, or tenant scope.
- **Custom read-only role** granting
  `Microsoft.ResourceGraph/resources/read` and `*/read` (or
  per-resource-type `/read` actions matching
  `targets[].resource_type_family`), with empty `DataActions`.

```mermaid
flowchart LR
    ID["Workload identity"] -->|"DefaultAzureCredential"| Auth["Entra token"]
    Auth -->|"POST ResourceGraph/resources"| RBAC{"Scope RBAC read?"}
    RBAC -->|"full"| Rows["Resource rows"]
    RBAC -->|"partial"| Warn["azure_collection_warning"]
    Rows --> Out["Emit facts"]
    Warn --> Out
```

See [Azure read-only permissions](docs/reference/azure-readonly-permissions.md)
for the scope-kind mapping (`subscription`, `management_group`,
`tenant`), the code-to-RBAC action table, and the custom role JSON
template.

## Documentation

| Page | What you'll find there |
|---|---|
| [Deployment guide](docs/deployment.md) | Quickstart, install, config, flags, env vars, facts, troubleshooting, and release |
| [Azure read-only permissions](docs/reference/azure-readonly-permissions.md) | Least-privilege Azure RBAC role, scope mapping, and custom role JSON |
| [Telemetry reference](docs/reference/telemetry.md) | `BootstrapCollector`, `eshu_dp_azure_*` metrics, spans, W3C tracing, canonical `stderr` JSON logs, and OTLP env vars |
| [Contributing](CONTRIBUTING.md) | Local `make ci` checks, CI lanes, and coverage floor |

For the broader platform docs, see the central
[Eshu documentation](https://github.com/eshu-hq/eshu/blob/main/docs/public/index.md),
the [Azure Cloud Collector Contract](https://github.com/eshu-hq/eshu/blob/main/docs/public/reference/azure-cloud-collector-contract.md),
and [Supply-Chain Traceability](https://github.com/eshu-hq/eshu/blob/main/docs/public/supply-chain-traceability.md).
Writing a collector of your own? The canonical guides live with
Eshu core and the SDK:
[Collector authoring](https://github.com/eshu-hq/eshu/blob/main/docs/public/guides/collector-authoring.md)
and
[Wire up a collector](https://github.com/eshu-hq/eshu-sdk/blob/main/docs/guides/wire-up-a-collector.md).

## Related repos

- [eshu](https://github.com/eshu-hq/eshu), Eshu core
- [eshu-sdk](https://github.com/eshu-hq/eshu-sdk), collector and fact-schema contracts
- [eshu-deploy](https://github.com/eshu-hq/eshu-deploy), deployment charts and activations
- [Collector and Reducer Readiness](https://github.com/eshu-hq/eshu/blob/main/docs/public/reference/collector-reducer-readiness.md), [Start Here](https://github.com/eshu-hq/eshu/blob/main/docs/public/start-here.md), and the [Repository Map](https://github.com/eshu-hq/eshu/blob/main/REPOSITORIES.md).

## Development

Run `make ci` to run the full local lint, test, and race checks, or run the
offline producer-fixture conformance check directly:

```bash
go test ./... -run TestProducerFixtureConformance -count=1
```

## Contributing, security, and license

See [CONTRIBUTING.md](CONTRIBUTING.md) before opening a change.
The license is MIT; see [LICENSE](LICENSE).
Source files also carry `SPDX-License-Identifier: MIT` headers.
Report security problems privately through [GitHub Private Vulnerability Reporting](https://github.com/eshu-hq/eshu/security/advisories/new); see the [organization security policy](https://github.com/eshu-hq/.github/blob/main/SECURITY.md). Do not open a public issue for a vulnerability.
