# Seed and install

The collector binary ships a `seed` subcommand backed by
`github.com/eshu-hq/eshu-sdk/collector/seed`. An init container or
local install step runs it to write the binary and embedded
[manifest.yaml](../../manifest.yaml) into a target directory:

```bash
collector seed --dest /collector-home \
  --image-ref ghcr.io/eshu-hq/eshu-collector-azure-cloud@sha256:<64-hex-digest>
```

When `--image-ref` is omitted, `seed` falls back to
`$COLLECTOR_IMAGE_REF`. Without either, the embedded manifest is
written unchanged. Re-running `seed` with identical inputs is
idempotent.

You can also run the container image directly; its default
entrypoint is the collector binary with the checked-in fixture
pages and `generation-fixture-1` (see [Dockerfile](../../Dockerfile)):

```bash
docker build --platform linux/amd64 -t azure-cloud-collector:local .
docker run --rm --platform linux/amd64 azure-cloud-collector:local
```

[manifest.yaml](../../manifest.yaml) pins the Linux amd64 image by
digest:
`ghcr.io/eshu-hq/eshu-collector-azure-cloud@sha256:a5dcbc1d4e404ea68a67673c846276f63adb54689e3b6a832b32aeec38df7e29`.
The comment in that file notes that this is a local-build digest to
re-pin with the registry digest on the first image push.

First run? [Getting started](../getting-started/README.md) has the
one-minute fixture proof.
