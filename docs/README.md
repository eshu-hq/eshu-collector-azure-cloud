# Documentation

These docs explain the Azure cloud collector: what it does, how
to run it, and how to look after it. New here? Start with
[Getting started](getting-started/README.md), then keep
[Concepts](concepts/README.md) nearby while the vocabulary is new.

| Section | What you'll find there |
|---|---|
| [Getting started](getting-started/README.md) | Run it once, see facts come back |
| [Concepts](concepts/README.md) | What this is, why it exists, and its boundaries |
| [Configuration](reference/configuration.md) | Every config field, flag, credentials, claim budget |
| [Azure read-only permissions](reference/azure-readonly-permissions.md) | The least-privilege Azure role to grant, mapped to the code |
| [Facts](reference/facts.md) | The fact kinds it emits, mirroring the manifest |
| [Architecture](architecture/README.md) | Where it sits and how one claim flows |
| [Diagrams](diagrams/README.md) | Every diagram in one place, with text versions |
| [Seed and install](guides/seed-and-install.md) | Install the component or pin its image |
| [Operate](guides/operate.md) | Run it and watch the health line |
| [Troubleshoot](guides/troubleshoot.md) | A claim failed, came back empty, or looks wrong |
| [Release](guides/release.md) | Cut a new version |

Contributing rules live in the repo-root
[CONTRIBUTING.md](../CONTRIBUTING.md). Writing a collector of
your own? Start with the canonical
[Collector authoring](https://github.com/eshu-hq/eshu/blob/main/docs/public/guides/collector-authoring.md)
guide in Eshu core and the SDK's
[Wire up a collector](https://github.com/eshu-hq/eshu-sdk/blob/main/docs/guides/wire-up-a-collector.md)
guide; this repo's docs cover only what is specific to Azure.
