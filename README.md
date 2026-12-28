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
| `schema.json` | JSON Schema of `spotlane.yml` for editors |
| `deploy/` | Installers and GitHub App manifest |
| `pkg/agent` | Runner agent, with the cache redirect, sticky disks and tmpfs |
| `images/` | Runner image definitions |

The control plane is distributed as a signed container image.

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

### Labels

The label is `spotlane=<run id>` followed by `/key=value` parts. Lists are separated by `,` or `+`.

| Key | Value | Meaning |
|---|---|---|
| `runner` | name | A runner defined in `spotlane.yml`; other keys override its settings |
| `cpu`, `ram` | `4`, `2-8`, `16+` | vCPUs and GiB of memory: exact, range or minimum |
| `arch`, `os` | `x64`, `arm64`; `linux`, `windows` | CPU architecture and operating system; Windows is x64 only |
| `family` | `m7g`, `c4a` | Machine families or types |
| `gpu`, `gpu-model` | `1`, `t4` | Number of GPUs, and optionally the model |
| `image` | name | A built-in image or one from `spotlane.yml` |
| `cloud`, `region` | lists | Where the job may run |
| `spot` | `preferred`, `required`, `disabled` | `preferred` falls back to on-demand |
| `retry` | `false` | Do not rerun the CI job when its machine is lost |
| `private` | `true` | Never a public IP. Only clouds and regions the install prepared for it are used |
| `disk` | `200`, `200:gp3:500mbps:6000iops` | Boot disk size in GiB, and optionally type, throughput and IOPS. A type limits the job to the cloud that has it |
| `extras` | `s3-cache`, `tmpfs` | `s3-cache` keeps [caches](#cache) in your own bucket. `tmpfs` (Linux) keeps the work directory, `/tmp` and Docker data in memory, up to half the RAM; not with `sticky` |
| `sticky` | `name:50` | A disk kept between jobs |
| `pool` | name | A warm pool from `spotlane.yml` |
| `size` | `auto` | Accepted, but has no effect yet; set `cpu` and `ram` |

Nothing is dropped silently. A label with an unknown key or a setting that cannot be honoured is
recorded as a failed job whose error lists every problem, and no machine starts; cancel the CI job
and fix the label. A setting that only loses speed becomes a warning on the job, shown in the "Set up
job" step on GitHub. `spotlane validate` reports both for `spotlane.yml`.

**Lost machines.** When a spot machine is reclaimed, or disappears, while a job runs, Spotlane reruns
the CI job on on-demand capacity, at most twice. Jobs that failed on their own, were cancelled or
succeeded are never rerun. A rerun repeats every step, so use `retry=false` for jobs that must not run
twice, such as deployments. It needs Actions write on the [GitHub App](deploy/github-app/README.md),
the `api` scope on [GitLab](deploy/gitlab/README.md) or `write_builds` on
[Buildkite](deploy/buildkite/README.md).

### Cache

Add `extras=s3-cache` to keep caches in a bucket in your own cloud account. `actions/cache`, the
`setup-*` actions and Docker buildx `type=gha` work unchanged, and fall back to GitHub's cache when
the bucket cannot be used. [How it works and its limits](pkg/agent/README.md#object-storage-cache).

```yaml
    runs-on: spotlane=${{ github.run_id }}/cpu=4/extras=s3-cache
```

Only `spotlane=` labels are picked up. Jobs labelled for other runner products, such as RunsOn's
`runs-on=`, are left alone, so both can run in the same organization. To migrate, convert
`runs-on.yml` with `spotlane import runs-on` and rename the labels to `spotlane=`.

### Sticky disks

`sticky=40` gives a Linux job a 40 GiB disk that keeps Docker images and build layers between runs,
plus a directory of your own at `$SPOTLANE_STICKY_DIR`. Use `sticky=NAME:40` for separate disks in one
repository, and `sticky=NAME:SIZE:TYPE:Nmbps:Niops` to choose the disk type and speed.

- A branch or pull request reads its own disk, then the default branch's, and saves only its own.
  Pull requests from forks never save, but they can read the default branch's disk. Do not store
  secrets on it.
- GitHub and GitLab can give the machine to another waiting job with the same labels. Such a job can
  read the disk, but nothing it does is saved. With organization runners that job may come from
  another repository allowed to use the runner group.
- Parallel jobs each get a copy. The last one to finish is the one the next run sees.
- You pay your cloud for the disk while the job runs, for the stored snapshot, and for the VM
  while it saves, at most about 15 minutes. Disks unused for 10 days are deleted.
- The first read of restored data is slower, because the cloud loads it from the snapshot.

## Warm pools

A pool keeps runners ready before jobs arrive. Jobs use it with `pool=NAME`:

```yaml
version: 1
runners:
  std: {cpu: 4, ram: 16}
pools:
  fast:
    runner: std
    timezone: Europe/Madrid
    schedule:
      - {name: workday, cron: "* 8-18 * * 1-5", hot: 2, stopped: 5}
      - {name: default, stopped: 1}
```

```yaml
    runs-on: spotlane=${{ github.run_id }}/pool=fast
```

- `hot` VMs run and wait, so a job starts within seconds; they cost as much as a busy runner.
  `stopped` VMs are set up and then stopped; they cost only their disk and take a boot to start.
- Each VM still runs one job and is then terminated. The pool is refilled right away. When it is
  empty, jobs launch a new runner with the same definition.
- `cron` is a window, not a trigger: the entry applies during every minute it matches, so
  `* 8-18 * * 1-5` covers 08:00 to 18:59 on weekdays. `0 8 * * 1-5` would cover one minute and is
  rejected; a window must last at least 15 minutes.
- The first matching entry wins; entries are not added up. An entry without `cron` always matches, so
  it must come last. With no match the pool is empty.
- Times are local to `timezone` (an IANA name, default `UTC`) and follow daylight saving.
- The size comes from the pool's runner, so sizing and placement labels next to `pool=` are rejected.
- Standbys are on-demand. `spot: required` on the runner allows spot, for `hot` only.
- At most 50 VMs per pool. Standbys are replaced after 24 hours and when the image or the runner
  definition changes.
- Windows runners cannot be `stopped`. Runners with a sticky disk or automatic sizing cannot be pooled.
  `predictive` is rejected because it is not available yet.

`spotlane import runs-on` converts RunsOn schedules. The start time is included and the end time is
not; anything it cannot express is reported as a warning.

## Metrics and alerts

Both are off until you turn them on in the installer ([AWS](deploy/aws/README.md),
[GCP](deploy/gcp/README.md), [Azure](deploy/azure/README.md)).

- **Metrics** go to any OpenTelemetry (OTLP/HTTP) backend once a minute: jobs, queue and run times,
  runners, interruptions, warm pools and spend.
- **Alerts** go to Slack, email or a signed webhook when a job never starts, loses its machine for
  good or times out, when a warm pool keeps failing, when the control plane reports errors, or when
  the daily budget is reached. Repeated events are grouped into one message.

Choose what you hear about in `spotlane.yml`:

```yaml
version: 1
alerts:
  mute: [job_timeout]
  dailyBudgetUsd: 50
  budgetThresholds: [80, 100]
  costReport: weekly
```

The kinds are `job_not_started`, `job_interrupted`, `job_timeout`, `pool_failing`, `control_plane` and
`budget`. The budget only sends alerts; it never stops a job. Days are in UTC, and a job's cost counts
when it ends. Control planes older than this feature reject a file with `alerts:`, so upgrade first.

## CLI

```bash
make build
./bin/spotlane import runs-on .github/runs-on.yml > spotlane.yml
./bin/spotlane validate spotlane.yml
./bin/spotlane github-app create -org <org> -url https://<control-plane>
```

## License

Apache-2.0. See [LICENSE](LICENSE).
