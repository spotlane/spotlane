# pkg/agent

`spotlane agent` runs on every single-use runner VM. It fetches the job bootstrap from the control
plane, runs the native CI runner for exactly one job, reports events and telemetry, watches for
spot interruption, and exits.

## Environment contract

The installer's user data starts the agent with these variables. Flags of the same name
(`-url`, `-token`, `-token-file`, `-cloud`, `-work-dir`, `-shutdown`, `-run-as`, `-runner-cache`)
override them.

| Variable | Required | Meaning |
|---|---|---|
| `SPOTLANE_URL` | yes | Control plane base URL. Must be `https` (plain `http` only for loopback). Also used as the GCP identity token audience. |
| `SPOTLANE_TOKEN` | one of | One-job bearer token, bound to job + attempt, or a pool token (`pool_…`, see [Standby](#standby)). |
| `SPOTLANE_TOKEN_FILE` | one of | File containing the token, used when `SPOTLANE_TOKEN` is empty. |
| `SPOTLANE_CLOUD` | no | `auto` (default), `aws`, `gcp`, `azure`, or `none` (no identity, no interruption watcher). |
| `SPOTLANE_WORK_DIR` | no | Absolute runner work directory. Default `/var/lib/spotlane/work`, `C:\spotlane\work` on Windows. |
| `SPOTLANE_SHUTDOWN` | no | `true` (default): power the machine off after a hard timeout. |
| `SPOTLANE_RUN_AS` | no | User that runs the CI command. Empty (default): `runner` when the agent runs as root, otherwise the agent's own user. `root` opts in to running the CI command as root. See [Runner user](#runner-user). |
| `SPOTLANE_RUNNER_CACHE` | no | Absolute directory of prefetched runner archives named by their lowercase SHA-256. Default `/var/cache/spotlane/runner`, `C:\spotlane\cache\runner` on Windows. A missing directory is a cache miss. |

`SPOTLANE_TOKEN` and `SPOTLANE_TOKEN_FILE` are removed from the runner's environment. The runner
inherits the rest of the agent's environment plus the bootstrap `env`.

The agent exits with the runner's exit code (1 if the runner was killed by a signal or could not
start, 2 for invalid configuration).

## Flow

1. Detect the cloud (`SPOTLANE_CLOUD` override, else probe AWS, then GCP, then Azure, 2 s each).
   If nothing answers the agent continues without an identity header.
2. `GET /agent/v1/bootstrap` with `Authorization: Bearer <token>` and `X-Spotlane-Instance-Identity`.
   The identity header is sent on every control plane call (bootstrap, events, telemetry) so the
   server can bind the instance; the value is cached for 5 minutes and refetched after that.
3. `Bootstrap.Validate`. On failure: post `finished{exitCode:-1, reason:"bootstrap: …"}` and exit.
4. Start the hard deadline (`Bootstrap.Timeout()`, from `timeoutSeconds`, counted from receipt), the interruption watcher,
   a `heartbeat` every 30 s and telemetry sampling.
5. Resolve the runner user (see [Runner user](#runner-user)); failure posts
   `finished{exitCode:-1, reason:"setup: …"}` before anything is downloaded.
   If `runnerUrl` is set: look for `<SPOTLANE_RUNNER_CACHE>/<lowercase runnerSha256>`. If it is a
   regular file whose SHA-256 matches, extract it and make no request. Otherwise (missing,
   unreadable or corrupted, the last two logged) download it without the bearer token, verify
   SHA-256 (case-insensitive hex) before anything is written to the work dir, then extract (`tar.gz` or `zip`, detected by
   magic bytes) through `os.Root`. Absolute names, `..`, backslashes, links that resolve outside
   the work dir, and device entries are rejected. Download size is capped at 4 GiB, extracted
   size at 8 GiB. Downloads are not written back to the cache. Failure posts
   `finished{exitCode:-1, reason:"setup: …"}`. With a runner user, the work dir and everything in
   it are then `lchown`ed to that user through `os.Root` (symlinks are not followed, nothing
   outside the work dir is touched).
6. For GitHub Actions, write the runner's `.setup_info` (see [Set up job details](#set-up-job-details)).
7. Post `started`, then run `command[0]` with `command[1:]` in the work dir, as the runner user (a relative
   `command[0]` containing a path separator resolves against the work dir). Runner stdout and
   stderr go to the agent's stdout and stderr, which the installer's service unit routes to the
   VM console and system log. On Unix the runner gets its own process group.
8. Post `finished{exitCode}`. Reasons are the `agentapi.Reason*` constants: empty (normal exit),
   `timeout`, `terminated` (agent got SIGTERM or interrupt), `exec: …` (could not start, exit code
   `agentapi.ExitNotStarted`).
9. On `timeout` the runner group gets SIGTERM, then SIGKILL after 10 s, and the agent calls the
   `Shutdowner` (`systemctl poweroff`, fallback `shutdown -h now`; `shutdown /s /f /t 0` on Windows).

Telemetry: one `Sample` every 5 s (gopsutil: total CPU % clamped to 0–100, used/total memory, used bytes of the
work dir filesystem, cumulative network rx/tx bytes since boot across all interfaces). Buffered
samples are posted every 60 s and once on exit, split into batches of at most
`agentapi.MaxTelemetryBatch`. At most 1200 unsent samples are kept; the oldest are dropped.

Retries: control plane calls and the runner download retry network errors, 5xx, 408 and 429 with
exponential backoff (0.5 s doubling to 30 s) and equal jitter (each delay is uniformly drawn from
the upper half of the current ceiling). Other 4xx are not retried. Every event carries a `seq`
assigned once, so a retried event is idempotent on the server. Bootstrap retries for up to
5 minutes, `started` 2 minutes, `finished` and `interrupted` 90 / 60 s, heartbeats 3 attempts,
telemetry 3 attempts (2 on exit).

## Sticky disk

When `Bootstrap.sticky` is set, the agent mounts the second disk before the runner starts (Linux, as
root). Any failure is undone, reported in `JobInfo.Warnings` and the job runs on the normal disk.

1. **Find**: GCP uses `/dev/disk/by-id/google-spotlane-sticky`
   (https://docs.cloud.google.com/compute/docs/disks/disk-symlinks). `lun:N` uses the Azure udev links
   (https://learn.microsoft.com/en-us/azure/virtual-machines/linux/azure-to-guest-disk-mapping).
   `/dev/sdX` is tried as is and as `/dev/xvdX`. NVMe names are not stable
   (https://docs.aws.amazon.com/ebs/latest/userguide/nvme-ebs-volumes.html), so without a link the
   agent takes the only unmounted, unpartitioned disk of exactly the requested size (on AWS only with
   the EBS model name) and gives up when there is not exactly one.
2. **Format**: only when `blkid -p` finds no signature. A filesystem without the label
   `spotlane-sticky` is never touched. A restored disk that does not mount, is 90% full, or on which
   Docker does not start is formatted again, with a warning.
3. **Mount** at `/var/lib/spotlane/sticky` and grow the filesystem. `SPOTLANE_STICKY_DIR` points to its
   `cache` directory, owned by the runner user.
4. **Docker**: `docker` and `containerd` on the disk are bind-mounted over `/var/lib/docker` and
   `/var/lib/containerd`, then Docker is started. Both are needed because Engine 29 keeps images in
   containerd's directory (https://docs.docker.com/engine/storage/containerd/). On a new disk, data
   baked into the runner image is copied first, if it fits in half the disk and copies in 90 s.
   A restored disk hides images baked into a newer runner image; change the disk name to pick them up.

After the runner exits, and only if the disk is to be saved, the agent removes containers, networks
and volumes (except `buildx_buildkit_*` builder state), stops Docker, trims and unmounts within 90 s.
`finished.stickyClean` is true only if all of that worked, the job was not cut short and no
interruption notice arrived. Images and build cache are kept; run `docker image prune` or
`docker builder prune` in the job to keep the disk small.

## Standby

With a pool token the agent first waits for a job: it polls `POST /agent/v1/standby` and continues
with step 2 once it receives a one-job token. When the control plane asks for `prepare` (stopped
standbys), the agent writes the pool token to `/var/lib/spotlane/standby/token` (mode 0600) and enables
`/etc/systemd/system/spotlane-standby.service`, which starts it on the next boot. This is needed on
AWS and Azure, where user data runs only once. On GCP the startup script runs on every boot, so
nothing is written. Both files are removed before the job starts. Only Linux with systemd is
supported.

If the control plane cannot be reached for 15 minutes, or orders `exit`, the machine is shut down.

## Set up job details

The GitHub Actions runner prints machine details in the job's "Set up job" step. At job start
(`JobExtension.InitializeJob` in actions/runner) it reads `<runner root>/.setup_info`, where the
runner root is the parent of the directory holding `Runner.Listener` (the directory with
`run.sh`). The file is a JSON array of `{"group": "...", "detail": "..."}`. Each entry with a
non-empty `detail` is printed as a collapsible `##[group]` with one log line per `\n`; an empty
`group` becomes "Machine Setup Info" and groups named `_internal_*` are not printed. A malformed
file only prints a warning in the log. The runner reads the file once per job, so it must exist
before `run.sh` starts.

The agent writes the file just before it starts the runner, only for `ci: github` and only when
the command's directory (or its parent) holds `bin/Runner.Listener`. It combines:

- `Bootstrap.info` from the control plane: resolved spec, price, expected run time,
  placement reasons, warnings about settings that have no or partial effect, attempt, queue time, UI link;
- the cloud's metadata service (`cloud.Describer`): region, zone, instance type, instance ID and
  spot or on-demand (AWS identity document and `instance-life-cycle`; GCP `zone`, `machine-type`
  and `scheduling/provisioning-model`; Azure `compute`);
- the host: vCPU count, total memory, size of the work dir filesystem, architecture;
- `/etc/spotlane/image.json`, written by the image build: image name, version, build time,
  Ubuntu and kernel versions;
- the agent's own version.

Metadata and host values win over control plane values; any source that fails is skipped and the
file is still written. Control characters in values are replaced, so a value cannot start a new
log line or workflow command. Tokens, the JIT config, environment variables and the identity
document are never written. Failure to write the file is logged and does not fail the job.

```
Spotlane runner
  Cloud:         aws us-east-1 (zone us-east-1b)
  Instance:      m7g.large (spot), id i-0abc123
  Hardware:      2 vCPU, 8 GiB RAM, arm64, 75 GiB disk
  Price:         $0.0331/hour spot
  Est. job cost: ~$0.0055 for an expected 10m run
Spotlane job
  Spec:            spotlane=9876543210/cpu=2-4/ram=8+/arch=arm64/image=ubuntu24-full-arm64/spot=preferred
  Why this runner: lowest expected cost of 14 matching offers (spot, interruption risk 0.4%)
  Attempt:         2
  Queue to runner: 42s
  Warning:         region us-west-9 is not managed on aws and is skipped
  Details:         https://spotlane.example.com/jobs/acme/github/123
Spotlane image
  Image:          ubuntu24-full-arm64
  Version:        20261209120000 (built 2026-12-09T12:00:00Z)
  OS:             Ubuntu 24.04, kernel 6.8.0-1019-aws
  Spotlane agent: 0.3.0
```

## tmpfs (`extras=tmpfs`)

With `Bootstrap.tmpfs` the agent, before it creates the work dir or downloads the runner:

1. Mounts one tmpfs at `/mnt/spotlane-tmpfs`, sized at half of the RAM. That is the kernel's default;
   its documentation warns that a larger one can deadlock the machine
   ([tmpfs](https://docs.kernel.org/filesystems/tmpfs.html)). Pages are used only when written, but
   what a job stores there counts as used memory, so size `ram=` for the job plus its files.
2. Copies the work dir's content there and bind-mounts it over the work dir, and bind-mounts an empty
   directory with mode 1777 over `/tmp`.
3. Stops `docker.socket`, `docker.service` and `containerd.service` (those that are active), copies
   `/var/lib/docker` and `/var/lib/containerd` with `cp -a`, so images baked into the disk image stay
   available, bind-mounts the copies and starts the same units again. With socket activation it also
   starts `docker.service`, so a daemon that cannot run on tmpfs is noticed now and not by the job.

The copy is refused when the content is more than a quarter of the tmpfs; that directory then stays
on disk. Any failure is undone as far as it got (unmount, restart the units), logged, and added to the
warnings in "Set up job"; the job continues on disk. Nothing is mounted when half the RAM is less than
2 GiB, when the agent is not root, outside Linux, or when the job has a sticky disk.

Docker documents only `xfs` with `ftype=1` as a checked backing file system for
[overlay2](https://docs.docker.com/engine/storage/drivers/overlayfs-driver/) and does not mention
tmpfs. The start in step 3 is the safeguard; a daemon that starts but fails later is not detected.
An agent older than this feature ignores the setting; the control plane then adds a warning to the job,
because agents name their features in `X-Spotlane-Agent-Features`.

## Object storage cache

With the label `extras=s3-cache` (alias `extras=cache`) and a cache bucket configured on the control
plane, `actions/cache`, the `setup-*` actions and Docker buildx `type=gha` store their entries in the
operator's bucket (S3, Cloud Storage or Azure Blob) in the runner's own cloud. Workflows do not
change. The control plane only handles metadata; the bytes go between the VM and the bucket through
presigned URLs scoped to one object and valid for at most 45 minutes. The VM gets no cloud role.

### Redirect

The runner sets `ACTIONS_RESULTS_URL` from the job message for each action step
([NodeScriptActionHandler.cs]), after hooks and `$GITHUB_ENV` have been applied, so no supported
setting can change it. The agent therefore changes how the bundled node starts:

1. `ghcache` listens on the VM's primary IPv4 address, random port.
2. `nodeshim` renames `externals/node*/bin/node` to `node-real` and puts a copy of the static agent
   binary in its place. The shim asks the local server whether it accepts the step's upstream
   (750 ms limit). If it does, it replaces `ACTIONS_RESULTS_URL` and nothing else. In every case it
   then `execve`s the real node with the same arguments, so PID, signals and exit code are node's own.
3. Job containers mount the same `externals` directory at `/__e` ([ContainerOperationProvider.cs]),
   so actions in `container:` jobs take the same path. BuildKit receives the URL from buildx and
   reaches the VM's address over the Docker bridge.

The server answers three calls of `github.actions.results.api.v1.CacheService` in their JSON form and
emulates the part of the Azure Blob protocol the clients use. Everything else on that host (artifacts,
job summaries, unknown methods, protobuf bodies, other tokens) is proxied unchanged, with its
`Authorization` header, to the original URL, which must be
`https://<name>.actions.githubusercontent.com`.

### Listener protection

A request needs the exact `Host`, a source address that belongs to the VM or one of its bridges, and
for cache calls a runtime token whose hash the shim registered. Registration needs a random secret
from `externals/spotlane-redirect.json`. That file is readable by the job, because the shim runs as
the job: the secret keeps out other machines, not the job's own code. The job cannot gain from it:
the control plane derives every scope from GitHub's API, never from the VM.

### Fallback

| Failure | Result |
|---|---|
| No bucket for the cloud, GitLab or Buildkite, Windows or macOS, GitHub Enterprise Server | no redirect, a line in "Set up job" |
| Listener or shim cannot be set up | no redirect, a line in "Set up job" |
| Local server does not answer the probe | that step uses GitHub's cache |
| Control plane error, write not allowed, entry too large, key not storable | the call goes to GitHub's cache |
| Miss in the bucket | GitHub's cache is asked too |
| Upload or commit to the bucket fails | the spooled entry is uploaded to GitHub's cache |
| Three control plane failures in a row | GitHub's cache for one minute |

Once a download has started, a bucket failure that outlasts the retries surfaces as a broken
download. `actions/cache` turns that into a warning and a miss.

### Limits

- Uploads are spooled on the disk that holds the work directory, so a save needs free space for one
  compressed copy.
- `run:` steps get no cache variables from the runner at all. Tools started there (for example
  `docker buildx` through an action that exports the variables) are redirected only when the exporting
  step was. Docker container actions get the original URL and use GitHub's cache.
- `http_proxy` or `all_proxy` in the step's environment turns the redirect off for that step.
- Clients that send protobuf instead of JSON use GitHub's cache. This is expected for `sccache` but
  was not tested.
- The old v1 cache service (GitHub Enterprise Server) is not redirected.
- A runner self-update would replace the shim. JIT runners serve one job and the next VM starts clean.
- This depends on runner internals that GitHub does not document. If they change, the shim no longer
  finds its files and the job uses GitHub's cache.
- An agent that predates this feature ignores `Bootstrap.cache`: GitHub's cache is used, and the job gets a warning.

### Sources

- Step environment: [NodeScriptActionHandler.cs], [ContainerActionHandler.cs]
- Container mounts: [ContainerOperationProvider.cs]
- Client protocol: https://github.com/actions/toolkit/tree/main/packages/cache/src
- Buildx and BuildKit: https://github.com/moby/buildkit/blob/master/cache/remotecache/gha/gha.go,
  https://github.com/tonistiigi/go-actions-cache
- Azure client addressing (IP hosts use `/<account>/<container>/<blob>`):
  https://github.com/Azure/azure-sdk-for-js/blob/main/sdk/storage/storage-blob/src/Clients.ts
- Put Block List: https://learn.microsoft.com/rest/api/storageservices/put-block-list

[NodeScriptActionHandler.cs]: https://github.com/actions/runner/blob/main/src/Runner.Worker/Handlers/NodeScriptActionHandler.cs
[ContainerActionHandler.cs]: https://github.com/actions/runner/blob/main/src/Runner.Worker/Handlers/ContainerActionHandler.cs
[ContainerOperationProvider.cs]: https://github.com/actions/runner/blob/main/src/Runner.Worker/ContainerOperationProvider.cs

## Runner user

The installer's user data runs the agent as root: it needs root to power the VM off. The CI
command does not run as root by default, because actions/runner refuses to:
`run-helper.sh.template` (copied to `run-helper.sh` by `run.sh` on every start) and `config.sh`
exit with "Must not run interactively with sudo" / "Must not run with sudo" when `id -u` is 0 and
`RUNNER_ALLOW_RUNASROOT` is unset. `run.sh` also writes into the extracted runner directory, so
that directory must belong to the user that runs it.

Resolution (`ResolveRunAs`, user database injectable for tests):

| Agent | `SPOTLANE_RUN_AS` | Result |
|---|---|---|
| root | empty | `runner`; if it does not exist the job fails (`setup: agent: run-as user: default user "runner" does not exist …`). Fail-closed: nothing runs as root unless asked. |
| root | `root` (or any uid 0 user) | CI command runs as root, unchanged environment. GitHub jobs then also need `RUNNER_ALLOW_RUNASROOT=1` in the agent's environment or the bootstrap `env`. |
| root | other name | That user; unknown user fails the job. |
| not root | empty | Agent's own user, no change. |
| not root | own user name | No change. |
| not root | other name | Fails: switching users needs root. |

For a resolved user the agent (Linux only, `creds_linux.go`) starts the CI command with
`SysProcAttr.Credential{Uid, Gid, Groups}`; `Groups` are the user's supplementary groups from the
group database (for example `docker`), so Docker socket access works without a login session.
`HOME`, `USER` and `LOGNAME` are set to the user's values before the bootstrap `env` is applied
(the bootstrap still wins). The process group handling is unchanged. On other platforms a
resolved user that differs from the agent's fails the job with `ErrRunAs`.

The static (`CGO_ENABLED=0`) binary uses Go's pure-Go `os/user`, which reads `/etc/passwd` and
`/etc/group`; users that exist only in NSS sources such as LDAP are not found.

Docs:
- https://github.com/actions/runner/blob/main/src/Misc/layoutroot/run-helper.sh.template
- https://github.com/actions/runner/blob/main/src/Misc/layoutroot/run.sh
- https://github.com/actions/runner/blob/main/src/Misc/layoutroot/config.sh
- https://pkg.go.dev/syscall#Credential
- https://pkg.go.dev/os/user
- https://pkg.go.dev/os#Root.Lchown

## Windows

- The CI command runs as the agent's own account, which is SYSTEM when the image starts the agent.
  The VM runs one job and has no cloud role, GitHub-hosted Windows runners also run as an
  administrator, and Docker on Windows needs one. Setting `SPOTLANE_RUN_AS` to another user fails
  the job with `ErrRunAs`.
- The command runs in a job object with `KILL_ON_JOB_CLOSE`, so a timeout, a cancel or the end of
  the agent kills the whole process tree.
- GitHub: the runner archive is a zip and the command is `run.cmd`. GitLab and Buildkite use
  `gitlab-runner.exe` and `buildkite-agent.exe` from `PATH`.
- Image description: `C:\spotlane\image.json`.

## Instance identity header

`X-Spotlane-Instance-Identity` is `agentapi.EncodeIdentity`: `base64url(json)` without padding,
at most `agentapi.MaxIdentityHeader` bytes, decoded strictly by `agentapi.DecodeIdentity`:

```json
{"cloud":"aws","document":"<identity document JSON>","signature":"<base64 RSA-SHA256 signature>"}
{"cloud":"gcp","token":"<identity JWT, audience = SPOTLANE_URL, format=full>"}
{"cloud":"azure","signature":"<attested document pkcs7, base64>"}
```

The server verifies with the provider's public certificates / keys:
AWS RSA certificate per region, Google's JWT signing keys, Azure's attested data certificate
(`*.metadata.azure.com`).

## Clouds

All metadata requests go directly to the link-local endpoint with proxies disabled.

### AWS (IMDSv2)

- Token: `PUT http://169.254.169.254/latest/api/token` with
  `X-aws-ec2-metadata-token-ttl-seconds: 21600`; every `GET` sends `X-aws-ec2-metadata-token`.
  The token is reused until one minute before its 6 h TTL and refetched on `401`.
- Detection: the token `PUT` succeeds.
- Identity: `/latest/dynamic/instance-identity/document` and
  `/latest/dynamic/instance-identity/signature`.
- Interruption: poll `/latest/meta-data/spot/instance-action` every 5 s (AWS recommendation).
  `404` means no notice; a JSON body `{"action":…,"time":…}` posts `interrupted` once.
- Rebalance recommendation (`/latest/meta-data/events/recommendations/rebalance`) is logged only.
  It signals elevated risk, not an interruption, and the job cannot be moved mid-run; posting
  `interrupted` would make the control plane give up on a job that may well finish.

Docs:
- https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/configuring-instance-metadata-service.html
- https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/retrieve-iid.html
- https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/verify-iid.html
- https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/instance-identity-documents.html
- https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/spot-instance-termination-notices.html
- https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/rebalance-recommendations.html

### GCP (Compute Engine metadata server)

- Base `http://metadata.google.internal/computeMetadata/v1`, header `Metadata-Flavor: Google`.
- Detection: `GET /instance/id` succeeds.
- Identity: `GET /instance/service-accounts/default/identity?audience=<SPOTLANE_URL>&format=full`
  returns a JWT. The VM needs an attached service account.
- Interruption: `GET /instance/preempted` once, then repeatedly with
  `wait_for_change=true&last_etag=<ETag>&timeout_sec=60`. A `TRUE` body posts `interrupted` once.
  The notice window is the configured preemption notice (0 s default, 120 s recommended) plus a
  best-effort shutdown period of up to 30 s, so Spot VMs should be created with the 120 s notice.

Docs:
- https://docs.cloud.google.com/compute/docs/metadata/querying-metadata
- https://docs.cloud.google.com/compute/docs/instances/verifying-instance-identity
- https://docs.cloud.google.com/compute/docs/instances/spot
- https://docs.cloud.google.com/compute/docs/instances/create-use-spot

### Azure (IMDS)

- Base `http://169.254.169.254`, header `Metadata: true`, explicit `api-version`, no proxy.
- Detection: `GET /metadata/instance/compute/name?api-version=2025-04-07&format=text` succeeds; the
  name is also used to filter scheduled events by `Resources`.
- Identity: `GET /metadata/attested/document?api-version=2025-04-07` returns
  `{"encoding":"pkcs7","signature":…}`. No nonce is sent (IMDS then uses a timestamp).
- Interruption: poll `GET /metadata/scheduledevents?api-version=2020-07-01` every second (Azure
  recommendation). An event with `EventType: "Preempt"` whose `Resources` contains this VM posts
  `interrupted` once. Other events are logged once each. The first call can take up to two
  minutes while Scheduled Events is enabled for the VM.
- Preempt events are not acknowledged. Approving (`POST` with `StartRequests`) lets Azure shorten
  the notice, which only takes time away from reporting; the control plane deletes the VM itself.

Docs:
- https://learn.microsoft.com/en-us/azure/virtual-machines/instance-metadata-service
- https://learn.microsoft.com/en-us/azure/virtual-machines/linux/scheduled-events

## Tests

Unit tests use `httptest` fakes for the control plane and each metadata service; fixtures under
`cloud/testdata` are trimmed copies of the response shapes in the docs above. The runner is the
test binary re-executed in helper mode. The runner-user tests inject the effective uid and a fake
user database; the chown walk runs on a temp dir with the test's own uid/gid. The runner cache
tests count HTTP requests to prove a hit makes none. Clocks are injected (`clock.Fake`) for backoff, tickers
and pollers. No test touches a real metadata endpoint.

```
GOCACHE=$TMPDIR/gocache go test -race ./pkg/agent/...
```

The tests bind `httptest` servers on loopback, so sandboxes that forbid local listening must
allow it.
