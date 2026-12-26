# Configuration

Everything the collector needs arrives in the host request.
[config.example.json](../../config.example.json) shows the source shape.
In host mode the request carries `protocol_version`, the host claim,
and `config.source` with the fields below.

| Name | Required | Default | What it does |
|---|---|---|---|
| `collector_instance_id` | Yes | Flag default `azure-instance-1` in local mode | Instance that owns target policy |
| `targets` | Yes, at least one | None | Bounded Azure scope shards to read |
| `targets[].tenant_id` | Yes | None | Azure tenant for the shard |
| `targets[].scope_kind` | Yes | None | `subscription`, `management_group`, or `tenant` |
| `targets[].provider_scope_id` | Yes | None | Subscription, management group, or tenant identifier |
| `targets[].resource_type_family` | No | Empty means whole scope | Provider namespace filter, such as `microsoft.compute` |
| `targets[].location_bucket` | No | Empty means all locations | Azure location filter, such as `eastus` |
| `targets[].credential_ref` | For live reads | None | Name of the read-only credential; never a secret value |
| `targets[].source_uri` | No | `https://management.azure.com/` | Credential-free source address recorded on facts |
| `targets[].source_lane` | No | `resource_graph` | Read lane. `resource_changes` is fixture-only; `arm_fallback` is not served from fixture pages by the stdio runner |
| `targets[].fencing_token` | No | `1` | Ordering token so a stale run can't replace newer facts |
| `fixture_pages` | No | `testdata/resources_page1.json,testdata/resources_page2.json` via `--pages` | Fixture files to read instead of Azure |
| `live` | No | `false` | Explicit opt-in to live Azure reads |
| `redaction_key_file` (`--redaction-key-file`) | No | Empty | Path to read-only key material; enables tag, identity, DNS, and image facts |
| `limits.max_records_per_claim` | No | `10000` | Maximum facts in one claim |
| `limits.max_payload_bytes` | No | `1048576` | Maximum bytes in one fact payload |
| `limits.claim_timeout_seconds` | No | `300` | Maximum wall-clock seconds for one claim |

That `source_lane` note comes straight from the stdio runner:
`singleFixtureLane` in `cmd/collector/stdio.go` rejects any lane
other than `resource_graph` or `resource_changes` for fixture
pages, so an `arm_fallback` target never gets served from fixtures.

## Local flags

Local (non-host) runs take the flags defined in
`cmd/collector/main.go`. There are no environment-variable
equivalents for any of them.

| Flag | Default | What it does |
|---|---|---|
| `--pages` | `testdata/resources_page1.json,testdata/resources_page2.json` | Comma-separated fixture page paths |
| `--input` | Empty | Fixture page path alias for `--pages` (mutually exclusive with `--pages`) |
| `--targets` | The parity fixture target | JSON array of bounded Azure scope shards |
| `--collector-instance-id` | `azure-instance-1` | Collector instance that owns target policy |
| `--generation-id` | Derived per sweep | Durable generation id |
| `--redaction-key-file` | Empty (keyless) | Path to the read-only redaction key material file |
| `--live` | `false` | Opt in to the live provider seam (local mode still fails closed; live runs go through `--sdk-stdio`) |
| `--max-records` | `0` (default bound) | Max records per claim |
| `--max-payload-bytes` | `0` (default bound) | Max payload bytes per fact |
| `--claim-timeout-seconds` | `0` (default bound) | Claim timeout in seconds |
| `--sdk-stdio` | `false` | Read one collector SDK host request from stdin |

Zero limit flags select the default; negative values fail.

Try the fixture proof locally, no Azure account needed. Create a
throwaway redaction key file first — any non-blank file works,
while a path that does not exist fails the run so the collector
never runs keyless by accident:

```bash
KEY_FILE="$(mktemp)"
head -c 32 /dev/urandom > "$KEY_FILE"
go run ./cmd/collector \
  --redaction-key-file "$KEY_FILE" \
  --generation-id generation-fixture-1
```

In production, mount a stable secret read-only at that path and
never commit it. Omitting the flag also works, but emits only
resource and `managed_by` relationship facts (and any warnings)
— no tag, identity, DNS, or image facts — and the
`resource_changes` lane fails without a key.

## Environment variables

In collection mode, the collector binary reads no environment
variables itself: local options are CLI flags (`cmd/collector/main.go`),
and live mode opt-in is configured through `config.source.live: true`
in the `--sdk-stdio` host request (`cmd/collector/stdio.go`). The
`seed` subcommand reads `COLLECTOR_IMAGE_REF` as the fallback when
`--image-ref` is omitted.

In live mode only (`--sdk-stdio` with `"live": true`),
`defaultLiveProviderFactory` in `cmd/collector/live.go` calls
`azidentity.NewDefaultAzureCredential(nil)` (`azidentity` v1.15.0)
to resolve the ambient workload identity. Depending on which
credential type in that chain authenticates, the Azure SDK reads the
variables below. Fixture mode reads none of them, and a
system-assigned managed identity needs none of them.

| Variable | Used by | Notes |
|---|---|---|
| `AZURE_TENANT_ID` | Environment credential, workload identity | Microsoft Entra tenant (directory) ID of the service principal or federated identity |
| `AZURE_CLIENT_ID` | Environment credential, workload identity, user-assigned managed identity | Client (application) ID; also selects a user-assigned managed identity |
| `AZURE_CLIENT_SECRET` | Environment service principal | Client secret value — supply through your secret store, never commit it |
| `AZURE_CLIENT_CERTIFICATE_PATH` | Environment service principal | Path to a PEM or PKCS12 certificate file (including private key) instead of a client secret |
| `AZURE_CLIENT_CERTIFICATE_PASSWORD` | Environment service principal | Optional password for the certificate file |
| `AZURE_CLIENT_SEND_CERTIFICATE_CHAIN` | Environment service principal | Set to `true` or `1` to send the certificate chain (`x5c` header) for subject name/issuer auth |
| `AZURE_FEDERATED_TOKEN_FILE` | Workload identity federation | Path to the projected OIDC/service-account token file |
| `AZURE_AUTHORITY_HOST` | All live credential types | Overrides the Microsoft Entra authority host (for example, sovereign clouds); defaults to Azure Public Cloud |
| `AZURE_REGIONAL_AUTHORITY_NAME` | Confidential client credentials | Optional Azure region name (or `AutoDiscoverRegion`) for regional Entra endpoints |
| `AZURE_TOKEN_CREDENTIALS` | `DefaultAzureCredential` chain selection | Restricts which credential types the chain tries (`prod`, `dev`, or a specific credential type name) |
| `AZURE_ADDITIONALLY_ALLOWED_TENANTS` | Multi-tenant live reads | Semicolon-separated list of additional tenant IDs (or `*`) the credential may request tokens for |

## Credentials and least privilege

Config names a credential with `credential_ref`; it never holds a
secret value. For live reads, the collector resolves that name from
the ambient workload identity (the identity of the running
workload) and fails closed otherwise. Credential names and values
are never read from fixture config into facts and never logged.

Grant that identity the built-in Azure **Reader** role at the
claimed scope, or the custom collector role, exactly as written
in [Azure read-only permissions](azure-readonly-permissions.md).
That page maps each permission to the Azure call in this repo
that needs it (a Resource Graph `Resources` query, and nothing
else in the shipped binary). No data-plane permission is
required; do not grant one.

## Claim budget

One claim is bounded by the limits above (defaults: 10,000 records,
1,048,576 payload bytes per fact, 300 seconds). A run that passes a
bound fails instead of returning late or oversized evidence. If
you're seeing failures on a big scope, shard the scope with
`resource_type_family` or `location_bucket` before you raise limits.

---

Looking for what comes out the other side? See [Facts](facts.md).
Stuck on a value? [Troubleshoot](../guides/troubleshoot.md) covers
the failures people hit most.
