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
| `SPOTLANE_TOKEN` | one of | One-job bearer token, bound to job + attempt. |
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
   `Shutdowner` (`systemctl poweroff`, fallback `shutdown -h now`; `shutdown /s /t 0` on Windows).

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

- `Bootstrap.info` from the control plane: resolved spec, auto-size, price, expected run time,
  placement reasons, attempt, queue time, UI link;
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
  Spec:            spotlane=9876543210/size=auto/cpu=2-4/ram=8+/arch=arm64/image=ubuntu24-full-arm64/spot=preferred
  Sizing:          size=auto picked m7g.large
  Why this runner: lowest expected cost of 14 matching offers (spot, interruption risk 0.4%)
  Attempt:         2
  Queue to runner: 42s
  Details:         https://spotlane.example.com/jobs/acme/github/123
Spotlane image
  Image:          ubuntu24-full-arm64
  Version:        20261209120000 (built 2026-12-09T12:00:00Z)
  OS:             Ubuntu 24.04, kernel 6.8.0-1019-aws
  Spotlane agent: 0.3.0
```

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
