<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/spotlane-logo-dark.svg">
    <img src="docs/brand/spotlane-logo-light.svg" alt="Spotlane" width="320">
  </picture>
</p>

# Spotlane

Ephemeral CI runners on the cheapest, fastest capacity across **AWS, GCP and Azure**, for
**GitHub Actions, GitLab CI and Buildkite**. Self-hosted in your clouds, or fully managed by
Spotlane Cloud.

This repository holds the open-source parts of Spotlane: everything that runs in or touches
your accounts, so you can audit it.

| Path | What |
|---|---|
| `cmd/spotlane` | CLI: import `runs-on.yml`, validate config, create the GitHub App |
| `pkg/labels` | Job label syntax (`spotlane=`) |
| `pkg/config` | `spotlane.yml` schema, validation, RunsOn importer |
| `pkg/ci` | CI job model; GitHub App manifest |
| `deploy/` | Installers and GitHub App manifest |

Coming here next: the runner agent, one-click installers per cloud, runner image definitions
and the cache action. The control plane is distributed as a signed container image.

## Use

```yaml
jobs:
  build:
    runs-on: spotlane=${{ github.run_id }}/cpu=4/ram=16/arch=arm64
```

Runners are interchangeable across clouds: image names such as `ubuntu24-full-arm64` resolve to
each cloud's own build, so a job runs on any cloud and region the install manages. Add `cloud=`
and `region=` to pin it, each taking one value or a comma-separated list:

```yaml
    runs-on: spotlane=${{ github.run_id }}/cpu=4/arch=arm64/cloud=gcp
    runs-on: spotlane=${{ github.run_id }}/cpu=4/arch=arm64/cloud=aws,azure
    runs-on: spotlane=${{ github.run_id }}/cpu=4/arch=arm64/cloud=aws/region=us-east-1,us-west-2
```

Only `spotlane=` labels are picked up. Jobs labelled for other runner products, such as RunsOn's
`runs-on=`, are left alone, so both can run in the same organization. To migrate, convert
`runs-on.yml` with `spotlane import runs-on` and rename the labels to `spotlane=`.

## CLI

```bash
make build
./bin/spotlane import runs-on .github/runs-on.yml > spotlane.yml
./bin/spotlane validate spotlane.yml
./bin/spotlane github-app create -org <org> -url https://<control-plane>
```

## License

Apache-2.0. See [LICENSE](LICENSE).
