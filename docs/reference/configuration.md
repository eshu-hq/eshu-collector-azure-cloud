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
| `targets[].source_lane` | No | `resource_graph` | Read lane. `resource_changes` is fixture-only (and requires a non-zero redaction key); `arm_fallback` is not served from fixture pages by the stdio runner |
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

Local flags mirror the limits: `--max-records`,
`--max-payload-bytes`, and `--claim-timeout-seconds`.
Zero selects the default; negative values fail.

Try the fixture proof locally, no Azure account needed:

```bash
KEY_FILE="$(mktemp /tmp/eshu-azure-redaction.XXXXXX)"
openssl rand -hex 32 > "$KEY_FILE"
go run ./cmd/collector \
  --redaction-key-file "$KEY_FILE" \
  --generation-id generation-fixture-1
```

`--redaction-key-file` is optional (empty default). Omit it and
the default `resource_graph` fixture proof still succeeds without
tag, identity, DNS, or image facts. (`source_lane:
"resource_changes"` instead requires a non-zero redaction key.)
`marker.NewKey` rejects only blank material, so any non-blank file
works; a configured-but-missing or blank file is a hard error.

## Credentials and least privilege

Config names a credential with `credential_ref`; it never holds a
secret value. For live reads, the collector resolves that name from
the ambient workload identity (the identity of the running
workload) and fails closed otherwise. Credential names and values
are never read from fixture config into facts and never logged.

Grant the identity behind `credential_ref` read-only access at
exactly the claimed scope (subscription, management group, or
tenant). The built-in `Reader` role
(`Microsoft.Authorization/roleDefinitions` built-in `acdd72a7-3385-48ef-bd42-f606fba81ae7`)
at that scope is sufficient. For least privilege, prefer the
custom role below: every action is a control-plane `read`, with
empty `NotActions`, `DataActions`, and `NotDataActions`, so no
data-plane or write access is granted.

Live calls this collector actually makes, and the RBAC action
each one needs:

| Call in code | Azure endpoint | Required action |
|---|---|---|
| `AzureSDKResourceGraphClient.QueryResources` (`live_client.go`: `armresourcegraph.Client.Resources`) | `POST https://management.azure.com/providers/Microsoft.ResourceGraph/resources` | `Microsoft.ResourceGraph/resources/read` |
| Scope resolution for subscription targets (`live.go` request builder) | Subscription scope on the same Resource Graph query | `Microsoft.Resources/subscriptions/read` |
| Scope resolution for management-group scope (`scope_kind: "management_group"`) | Management group scope on the same Resource Graph query | `Microsoft.Management/managementGroups/read` (add it to `Actions` for management-group/tenant scopes) |
| Scope resolution for resource-group context | Resource group enumeration implied by Resource Graph results | `Microsoft.Resources/subscriptions/resourceGroups/read` |
| Optional ARM fallback `AzureSDKARMFallbackClient.GetResource` (`livearm.go`: `armresources.Client.GetByID`) — only when an operator wires `LiveProviderFactory.ARMFallbackClient` and `LiveProviderFactory.ARMFallbackRules`; the shipped binary's live factory does not enable it | `GET https://management.azure.com/{resourceId}?api-version={rule}` | `{provider}/{resourceType}/read` for each allowlisted type (for example `Microsoft.Compute/virtualMachines/read`) |

Resource Graph returns only resources the identity can already
read at the query scope, so the per-type `read` actions for the
resource families in the claimed scope must accompany
`Microsoft.ResourceGraph/resources/read`. No `*/write`,
`*/delete`, `*/action`, or data-plane action is ever called.

Least-privilege custom role definition (assign at the claimed
scope; extend the `Actions` list with one `*/read` entry per
resource family the collector must see, or keep `Reader` if a
broad read is acceptable):

```json
{
  "Name": "Eshu Azure Collector Reader",
  "Description": "Read-only Resource Graph and ARM read access for the Eshu Azure cloud collector.",
  "Actions": [
    "Microsoft.ResourceGraph/resources/read",
    "Microsoft.Resources/subscriptions/read",
    "Microsoft.Resources/subscriptions/resourceGroups/read",
    "Microsoft.Resources/subscriptions/resourceGroups/resources/read",
    "Microsoft.Management/managementGroups/read"
  ],
  "NotActions": [],
  "DataActions": [],
  "NotDataActions": [],
  "AssignableScopes": ["/subscriptions/{subscriptionId}"],
  "IsCustom": true
}
```

For management-group targets, set `AssignableScopes` to
`/providers/Microsoft.Management/managementGroups/{managementGroupId}`.
For tenant-wide targets, use the Tenant Root Management Group
`/providers/Microsoft.Management/managementGroups/{tenantId}`:
Azure ARM rejects the root tenant scope `"/"` on custom role
definitions. Add the exact `Microsoft.<Provider>/<type>/read`
actions for any ARM fallback rule an operator configures.

## Environment variables

The collector binary reads no environment variables directly
(verified: no `os.Getenv`/`os.LookupEnv` in the command or library
outside tests). Live mode resolves `credential_ref` by name through
`azidentity.NewDefaultAzureCredential` in `cmd/collector/live.go`;
the variables below are the ones that credential chain honors.
Never place a secret value in collector config.

| Variable | Required for | Notes |
|---|---|---|
| `AZURE_TENANT_ID` | Environment and workload identity credentials | Tenant ID for the service principal / federated identity |
| `AZURE_CLIENT_ID` | Environment and workload identity credentials; optional selector for managed identity | Application (client) ID; with managed identity it selects a user-assigned identity |
| `AZURE_CLIENT_SECRET` | Environment credential (secret variant) | Service-principal secret held by the workload environment, never in `config` |
| `AZURE_CLIENT_CERTIFICATE_PATH` | Environment credential (certificate variant) | Filesystem path to the service-principal certificate |
| `AZURE_FEDERATED_TOKEN_FILE` | Workload identity credential | Path to the projected service-account token file |
| `AZURE_AUTHORITY_HOST` | Sovereign clouds only | Authority host override (for example `https://login.microsoftonline.us/`) |

Without a resolvable ambient identity the live factory fails
closed before any Azure call; fixture mode needs none of these.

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
