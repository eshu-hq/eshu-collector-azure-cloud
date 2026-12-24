# eshu-collector-azure-cloud

Standalone Azure cloud collector for Eshu. It reads Azure
resource data and emits versioned source facts through the
`collector-sdk/v1alpha1` stdio contract; the Eshu host owns
admission, identity, projection, and persistence. Fixture mode is
the default and issues no live Azure call. Live reads remain
opt-in via `live: true` (or `--live`) plus a host claim the
collector authorizes before any adapter is built.

In a nutshell: this collector reads Azure resource data and hands
Eshu evidence about what exists in an Azure scope, how those
resources relate, and what changed. Eshu can then answer which
Azure resources it has seen and how they connect. The collector
only collects and returns evidence; it doesn't store anything
itself.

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
- Don't expect live Azure reads without opting in.
  Live transport ships behind the explicit `live: true` opt-in,
  and the zero-value live factory fails closed.
- Don't use it for non-Azure clouds or for Azure data-plane
  contents (object data, secrets, or record payloads).

## How Eshu runs it

The host runs one claim per process invocation.
It starts the binary with `--sdk-stdio`, writes one
`collector-sdk/v1alpha1` request to stdin, and reads one result
from stdout. The host owns admission and storage; this binary
never commits facts itself.

## Quickstart (fixture proof, no Azure account)

```bash
KEY_FILE="$(mktemp /tmp/eshu-azure-redaction.XXXXXX)"
openssl rand -hex 32 > "$KEY_FILE"
go run ./cmd/collector --redaction-key-file "$KEY_FILE" --generation-id generation-fixture-1
```

`--redaction-key-file` is optional: omit it and the run still
succeeds, but tag, identity, DNS, and image facts are not emitted.
A configured-but-missing or blank key file fails the run. See
[Getting started](docs/getting-started/README.md) and the
[least-privilege permissions](docs/reference/configuration.md#credentials-and-least-privilege)
section in Configuration.

## Environment variables

The collector binary reads no environment variables directly.
Live authentication resolves through `azidentity.NewDefaultAzureCredential`
(see [Configuration](docs/reference/configuration.md#environment-variables)).

| Variable | Used by | Notes |
|---|---|---|
| `AZURE_TENANT_ID` | Environment / workload identity credential | Tenant for the service principal or federated identity |
| `AZURE_CLIENT_ID` | Environment / workload / managed identity | Client (application) ID; for managed identity, selects a user-assigned identity when set |
| `AZURE_CLIENT_SECRET` | Environment credential only | Service-principal secret; never put this in collector config (`credential_ref` is a name only) |
| `AZURE_CLIENT_CERTIFICATE_PATH` | Environment credential only | Path to a PEM/PKCS12 certificate for the service principal |
| `AZURE_FEDERATED_TOKEN_FILE` | Workload identity credential | Path to the projected federated token file |
| `AZURE_AUTHORITY_HOST` | All `azidentity` credentials | Sovereign-cloud authority host when not using public Azure |

## Documentation

Start at the [docs index](docs/README.md). Shortcuts people use most:

| Page | What you'll find there |
|---|---|
| [Getting started](docs/getting-started/README.md) | Run it once, see facts come back |
| [Configuration](docs/reference/configuration.md) | Every config field, credentials, and the claim budget |
| [Facts](docs/reference/facts.md) | The fact kinds it emits, mirroring the manifest |
| [Diagrams](docs/diagrams/README.md) | Every diagram, with captions and text versions |


## Related repos

- [eshu](https://github.com/eshu-hq/eshu), Eshu core
- [eshu-sdk](https://github.com/eshu-hq/eshu-sdk), collector and fact-schema contracts
- [eshu-deploy](https://github.com/eshu-hq/eshu-deploy), deployment charts and activations
- [Collector and Reducer Readiness](https://github.com/eshu-hq/eshu/blob/main/docs/public/reference/collector-reducer-readiness.md), [Start Here](https://github.com/eshu-hq/eshu/blob/main/docs/public/start-here.md), and the 31-repo [Repository Map](https://github.com/eshu-hq/eshu/blob/main/REPOSITORIES.md).
- [Collector authoring](https://github.com/eshu-hq/eshu/blob/main/docs/public/guides/collector-authoring.md), [Community extension authoring](https://github.com/eshu-hq/eshu/blob/main/docs/public/extend/community-extension-authoring.md), and the canonical [Azure cloud collector contract](https://github.com/eshu-hq/eshu/blob/main/docs/public/reference/azure-cloud-collector-contract.md) in Eshu core.

## Development

Run `make ci` to check a change the way CI does.

## Contributing, security, and license

See [CONTRIBUTING.md](CONTRIBUTING.md) before opening a change.
There's no `SECURITY.md` and no `LICENSE` file in this repo.
Source files carry `SPDX-License-Identifier: MIT` headers.
