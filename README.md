# eshu-collector-azure-cloud

This collector reads Azure resource data and hands Eshu evidence
about what exists in an Azure scope, how those resources relate,
and what changed. Eshu can then answer which Azure resources it
has seen and how they connect. The collector only collects and
returns evidence; it doesn't store anything itself.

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
and the `resource_changes` lane fails without one. See
[Getting started](docs/getting-started/README.md) for what
happens next.

## Environment variables

The collector binary itself reads no environment variables: there
is no `os.Getenv` in this module, and every local option is a CLI
flag on `cmd/collector` (see
[Configuration](docs/reference/configuration.md)). The one
exception is indirect. In live mode,
`azidentity.NewDefaultAzureCredential` (in `cmd/collector/live.go`)
resolves the ambient workload identity, and that Azure SDK chain
reads the variables below when the matching credential type is
used. None of them are read in fixture mode.

| Variable | Used by | Notes |
|---|---|---|
| `AZURE_TENANT_ID` | Environment / workload identity | Tenant of the service principal or federated identity |
| `AZURE_CLIENT_ID` | Environment / workload identity / user-assigned managed identity | Client (application) ID; also selects a user-assigned managed identity |
| `AZURE_CLIENT_SECRET` | Environment service principal | Secret value — supply through your secret store, never commit it |
| `AZURE_CLIENT_CERTIFICATE_PATH` | Environment service principal | Path to a PEM/PKCS12 certificate instead of a client secret |
| `AZURE_CLIENT_CERTIFICATE_PASSWORD` | Environment service principal | Password for that certificate, when it has one |
| `AZURE_FEDERATED_TOKEN_FILE` | Workload identity federation | Path to the projected service-account token file |
| `AZURE_AUTHORITY_HOST` | All live credential types | Overrides the Microsoft Entra authority host (sovereign clouds) |
| `AZURE_TOKEN_CREDENTIALS` | `DefaultAzureCredential` chain selection | Limits which credential types the chain tries |
| `AZURE_ADDITIONALLY_ALLOWED_TENANTS` | Multi-tenant live reads | Extra tenants the credential may request tokens for |

System-assigned managed identity needs none of these. The
least-privilege role to assign that identity is in
[Azure read-only permissions](docs/reference/azure-readonly-permissions.md).

## Documentation

Start at the [docs index](docs/README.md). Shortcuts people use most:

| Page | What you'll find there |
|---|---|
| [Getting started](docs/getting-started/README.md) | Run it once, see facts come back |
| [Configuration](docs/reference/configuration.md) | Every config field, flag, credential, and the claim budget |
| [Azure read-only permissions](docs/reference/azure-readonly-permissions.md) | The least-privilege Azure role to grant, mapped to the code |
| [Facts](docs/reference/facts.md) | The fact kinds it emits, mirroring the manifest |
| [Diagrams](docs/diagrams/README.md) | Every diagram, with captions and text versions |

Writing a collector of your own? The canonical guides live with
Eshu core and the SDK:
[Collector authoring](https://github.com/eshu-hq/eshu/blob/main/docs/public/guides/collector-authoring.md)
and
[Wire up a collector](https://github.com/eshu-hq/eshu-sdk/blob/main/docs/guides/wire-up-a-collector.md).

## Related repos

- [eshu](https://github.com/eshu-hq/eshu), Eshu core
- [eshu-sdk](https://github.com/eshu-hq/eshu-sdk), collector and fact-schema contracts
- [eshu-deploy](https://github.com/eshu-hq/eshu-deploy), deployment charts and activations
- [Collector and Reducer Readiness](https://github.com/eshu-hq/eshu/blob/main/docs/public/reference/collector-reducer-readiness.md), [Start Here](https://github.com/eshu-hq/eshu/blob/main/docs/public/start-here.md), and the 31-repo [Repository Map](https://github.com/eshu-hq/eshu/blob/main/REPOSITORIES.md).

## Development

Run `make ci` to check a change the way CI does.

## Contributing, security, and license

See [CONTRIBUTING.md](CONTRIBUTING.md) before opening a change.
The license is MIT; see [LICENSE](LICENSE).
Source files also carry `SPDX-License-Identifier: MIT` headers.
Report security problems privately through [GitHub Private Vulnerability Reporting](https://github.com/eshu-hq/eshu/security/advisories/new); see the [organization security policy](https://github.com/eshu-hq/.github/blob/main/SECURITY.md). Do not open a public issue for a vulnerability.
