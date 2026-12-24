# Getting started

In about a minute you can watch this collector turn Azure
resource data (or checked-in fixture files) into facts for Eshu.
It only collects and returns evidence; the Eshu host validates
the result and stores it. Nothing is stored (or changed) here.

## Run it once

The collector fingerprints tag, identity, DNS, and image values
with a redaction key before it may emit them, so first create a
throwaway local key file. Any non-blank file works as key
material.

```bash
KEY_FILE="$(mktemp)"
head -c 32 /dev/urandom > "$KEY_FILE"
go run ./cmd/collector \
  --redaction-key-file "$KEY_FILE" \
  --generation-id generation-fixture-1
```

That runs the fixture proof: no Azure account, no live call. One
SDK result full of facts goes to stdout, and one health line goes
to stderr. A few key-file details worth knowing:

- Passing a path that does not exist fails the run on purpose
  (`read redaction key file: ...`), and an empty or
  whitespace-only file fails with `redaction key: redaction key
  material must not be blank`, so the collector never runs
  keyless when a key was intended.
- Omitting `--redaction-key-file` is allowed; the run then emits
  resource and `managed_by` relationship facts (and any
  warnings) only, without tag, identity, DNS, or image facts.
  The `resource_changes` lane needs a key and fails without one.
- In production, mount a stable secret read-only at that path.
  Keep it stable across runs so fingerprints stay comparable,
  and never commit it.

By default the collector reads checked-in fixture files
(`testdata/resources_page1.json,testdata/resources_page2.json`);
live Azure reads need the explicit `live` opt-in (see
[Configuration](../reference/configuration.md)).

## What just happened?

The host runs one *claim* (one bounded request to collect one
scope) per process invocation: one `collector-sdk/v1alpha1`
request on stdin, one result full of typed *facts* on stdout.
Eshu can then answer which Azure resources Eshu has seen and how
they connect. The picture and the step-by-step flow live in
[Diagrams](../diagrams/README.md) and
[Architecture](../architecture/README.md).

## Where next?

- Every knob: [Configuration](../reference/configuration.md)
- The Azure role to grant for live reads:
  [Azure read-only permissions](../reference/azure-readonly-permissions.md)
- What comes out: [Facts](../reference/facts.md)
- Day-2 work: [Operate](../guides/operate.md) and
  [Troubleshoot](../guides/troubleshoot.md)
- New words and boundaries: [Concepts](../concepts/README.md)
