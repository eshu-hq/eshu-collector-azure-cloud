# Getting started

Hi! In about a minute you can watch this collector turn
Azure resource data (or checked-in fixture files) into facts for Eshu. It only collects and
returns evidence; the Eshu host validates the result and stores it.
Nothing is stored (or changed) here.

## Run it once

```bash
KEY_FILE="$(mktemp /tmp/eshu-azure-redaction.XXXXXX.key)"
openssl rand -hex 32 > "$KEY_FILE"
go run ./cmd/collector \
  --redaction-key-file "$KEY_FILE" \
  --generation-id generation-fixture-1
```

`--redaction-key-file` is optional. Omit it and the fixture proof
still exits 0, but tag, identity, DNS, and image facts are not
emitted. Any non-blank key material works (`marker.NewKey` rejects
only blank material); a configured-but-missing or blank file fails
the run instead of silently running keyless.

That runs the fixture proof: no Azure account, no live call. By default the collector reads checked-in fixture files; live Azure reads need the explicit `live` opt-in (see [Configuration](../reference/configuration.md)).

## What just happened?

The host runs one *claim* (one bounded request to collect one scope)
per process invocation: one `collector-sdk/v1alpha1` request on
stdin, one result full of typed *facts* on stdout. Eshu can then
answer which Azure resources Eshu has seen and how they connect. The picture and the step-by-step flow live
in [Diagrams](../diagrams/README.md) and
[Architecture](../architecture/README.md).

## Where next?

- Every knob: [Configuration](../reference/configuration.md)
- What comes out: [Facts](../reference/facts.md)
- Day-2 work: [Operate](../guides/operate.md), [Troubleshoot](../guides/troubleshoot.md), [Seed and install](../guides/seed-and-install.md), [Release](../guides/release.md)
- New words and boundaries: [Concepts](../concepts/README.md)
