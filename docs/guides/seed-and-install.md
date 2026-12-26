# Seed and install

This collector has no `seed` subcommand and no separate install
step. The container image entrypoint is the collector binary itself
(see [Dockerfile](../../Dockerfile)), with the checked-in fixture
pages and `generation-fixture-1` as default arguments, and the Eshu
host starts it per claim.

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
