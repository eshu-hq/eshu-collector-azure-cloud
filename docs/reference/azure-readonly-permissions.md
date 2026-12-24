# Azure read-only permissions

The collector only reads Azure management-plane data. It never
creates, updates, or deletes a resource, and it never reads
data-plane contents (object data, secrets, or record payloads).

Grant one of the two options below to the workload identity named
by `targets[].credential_ref`, at exactly the scope the claim reads.
Where that is depends on `targets[].scope_kind`, because
`request()` in `live.go` turns each kind into a different Resource
Graph request:

| `scope_kind` | What `targets[].provider_scope_id` holds | What the request sends | Where to grant |
|---|---|---|---|
| `subscription` | The subscription ID | `Subscriptions: [<provider_scope_id>]` | That subscription: `/subscriptions/<provider_scope_id>` |
| `management_group` | The management group ID | `ManagementGroups: [<provider_scope_id>]` | That management group: `/providers/Microsoft.Management/managementGroups/<provider_scope_id>` |
| `tenant` | The tenant fingerprint, kept as source evidence | Neither list — both stay empty | See the tenant note below |

The `tenant` kind is the odd one out. `provider_scope_id` is still
required (validation rejects a blank value for every kind), but for
a tenant claim it holds the tenant fingerprint from `types.go`, and
`request()` never sends it to Azure: the Resource Graph query goes
out with neither `Subscriptions` nor `ManagementGroups`. Azure
treats that as a tenant-level query and returns resources across
every subscription the identity can already read. So there is no
single scope string to copy from config. Instead, the grants
themselves decide what a tenant claim can see:

- To cover the whole tenant, grant at the tenant root management
  group, `/providers/Microsoft.Management/managementGroups/<tenant-id>`,
  whose name is the tenant ID. Use the real tenant GUID from Azure
  here, not the config fingerprint. The grant inherits down to
  every subscription in the tenant.
- To cover only part of the tenant, grant at each subscription or
  management group you want visible, exactly as you would for the
  narrower claim kinds. The tenant claim then returns only what
  those grants allow, because Resource Graph filters every row by
  the caller's read access (see below).

Prefer a `subscription` or `management_group` claim when you can:
those pin the read to one named scope, while a tenant claim quietly
widens whenever someone later grants the identity read access
somewhere new. Either way, do not grant a wider scope than the
claim needs.

## What the code actually calls

Every permission below maps to a call you can find in this repo:

| Code path | Azure call | RBAC action that authorizes it |
|---|---|---|
| `AzureSDKResourceGraphClient.QueryResources` in `live_client.go`, wired by `defaultLiveProviderFactory` in `cmd/collector/live.go` | Azure Resource Graph `Resources` query (`armresourcegraph` `Client.Resources`, `POST /providers/Microsoft.ResourceGraph/resources`) with the `Resources` KQL table in `live.go` | `Microsoft.ResourceGraph/resources/read`, plus read access to each returned resource (see below) |
| `AzureSDKARMFallbackClient.GetResource` in `livearm.go` | ARM `GET` by resource ID (`armresources` `Client.GetByID`) | `<resource provider>/<resource type>/read` for the allowlisted type only |

Two boundaries matter for least privilege:

- The shipped binary wires only the Resource Graph client.
  `defaultLiveProviderFactory` builds a
  `LiveProviderFactory{ResourceGraphClient: ...}` and nothing else,
  so the ARM fallback `GetByID` path is library-only: it runs only
  when operator code injects an `ARMFallbackClient` with explicit
  allowlist rules. No extra permission is needed for the shipped
  binary.
- The `resource_changes` lane is fixture-only. The live provider
  accepts only the `resource_graph` lane, so there is no live
  Resource Graph `resourcechanges` call to authorize. Tags,
  managed-identity fields, DNS record resources, and image
  references all arrive as fields on `Resources` rows, so the
  collector needs no separate DNS, identity, or
  `Microsoft.Authorization/*` read.

Resource Graph also enforces Azure RBAC per resource: a row is
returned only when the caller can read that resource. That is why
the query permission alone is not enough, and why read access over
the claimed scope is part of both options. Resources the identity
cannot read are simply absent from the result. When the transport
reports a scope as only partially readable, the collector marks
that with an `azure_collection_warning` fact instead of
pretending the read was complete.

## Option 1: built-in Reader role (baseline)

Assign the built-in **Reader** role (role definition
`acdd72a7-3385-48ef-bd42-f606fba81ae7`) at the claimed scope from
the table above: the subscription for a `subscription` claim, the
management group for a `management_group` claim, or — for a
`tenant` claim — the tenant root management group (whole tenant)
or each subscription or management group you want the claim to see
(part of the tenant). That assignment is the whole requirement:

- Reader grants management-plane `*/read`, which covers the
  Resource Graph query and read access to the resources it
  returns.
- Reader grants no write actions and no data-plane actions, which
  matches the collector: it needs no `DataActions` at all.
- No second role is required. In particular, do not add roles for
  Key Vault, Storage data-plane, DNS data-plane, or Microsoft
  Graph access; no code path calls those planes.

## Option 2: custom role definition

Use a custom role when you want the grant recorded as
collector-specific, or when you want to narrow the resource reads
below `*/read`. Replace the `AssignableScopes` value with the scope
the claim reads, following the table above: the one subscription
or management group for a `subscription` or `management_group`
claim. For a `tenant` claim, use the tenant root management group
(`/providers/Microsoft.Management/managementGroups/<tenant-id>`,
with the real tenant GUID) to cover the whole tenant, or list each
subscription or management group you want visible to cover part of
it, and assign the role at those same scopes. Never paste a tenant
claim's `provider_scope_id` fingerprint into `AssignableScopes` —
it is source evidence, not an Azure scope.

```json
{
  "Name": "Eshu Azure Collector Reader",
  "Description": "Read-only Azure Resource Graph access for the Eshu Azure cloud collector.",
  "Actions": [
    "Microsoft.ResourceGraph/resources/read",
    "*/read"
  ],
  "NotActions": [],
  "DataActions": [],
  "NotDataActions": [],
  "AssignableScopes": [
    "/subscriptions/11111111-1111-1111-1111-111111111111"
  ]
}
```

For a `tenant` claim, that `AssignableScopes` entry becomes
`/providers/Microsoft.Management/managementGroups/<tenant-id>` for
a whole-tenant grant, or one entry per subscription or management
group for a partial one.

Why both actions, and how to narrow further:

- `Microsoft.ResourceGraph/resources/read` is the only Azure
  operation the shipped binary invokes directly.
- `*/read` is the management-plane read that lets Resource Graph
  return resource rows at the assigned scope. To narrow it,
  replace `*/read` with one `/read` action per resource type you
  target with `targets[].resource_type_family`, for example
  `Microsoft.Compute/virtualMachines/read`. Types you leave out
  return no rows, so keep the list in step with the families you
  claim.
- If operator code injects the library-only ARM fallback, add
  `<resource provider>/<resource type>/read` for each allowlisted
  `LiveARMFallbackRule.ResourceType` and nothing else. The
  fallback seam exposes only `GetByID`, so no write action can be
  exercised through it.
- Keep `DataActions` empty. Granting a data-plane read (for
  example a blob or secret read) gives the identity access the
  collector will never use.

## Credential shape

Config names the credential with `targets[].credential_ref`; it
never holds a secret value. In live mode the binary resolves that
name through `azidentity.NewDefaultAzureCredential` in
`cmd/collector/live.go` (managed identity, workload identity
federation, or an environment service principal) and fails closed
when no ambient identity is available. See
[Environment variables](../../README.md#environment-variables)
(also linked from
[Configuration](configuration.md#environment-variables)) for the
variables that chain reads.
