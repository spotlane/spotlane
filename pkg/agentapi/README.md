# pkg/agentapi

Wire contract between `spotlane agent` on runner VMs and the control plane. Paths are versioned
under `/agent/v1/`. Every call carries `Authorization: Bearer <one-job token>` and
`X-Spotlane-Instance-Identity`.

## Bootstrap

`GET /agent/v1/bootstrap` returns `Bootstrap`. `timeoutSeconds` is required and positive; it is the
hard deadline for the job, counted by the agent from receipt (`Bootstrap.Timeout()`).
`runnerUrl` requires a 64-character hex `runnerSha256`.

`info` (`JobInfo`, optional) carries what only the control plane knows about the job: the resolved
`spotlane=` spec, whether it was auto-sized, the placement it chose (cloud, region, zone, instance
type, vCPU, RAM, arch, spot, price per hour, expected run seconds), the image name, disk size,
human-readable placement reasons, the attempt number, when the job was queued and a link to the job
in the Spotlane UI. `warnings` lists settings of the job that have no or only part of their effect. The
agent only displays it; nothing in it is a secret, and an agent that gets
no `info` still works.

## Standby

A warm pool VM boots before its job exists. Its user data holds a pool token (prefix `pool_`,
`IsPoolToken`) instead of a one-job token. The agent then polls `POST /agent/v1/standby` with a
`StandbyReport` and gets a `StandbyOrder`:

| `action` | Agent does |
|---|---|
| `wait` | Polls again after `pollSeconds` (1 to 60, default 5) |
| `prepare` | Makes itself start on the next boot, then polls with `prepared: true`. The control plane stops the VM |
| `run` | Uses `token`, a normal one-job token, for bootstrap and everything after it |
| `exit` | Stops and shuts down; `reason` says why |

`prepared` must only be set once the agent would survive a reboot; a failure goes in `error`. The
server ignores unknown report fields, so newer agents work with older servers of the same protocol.

## Events

`POST /agent/v1/events` with `Event`. `seq` is assigned once per event by the agent and reused on
retries, so the server can deduplicate. `finished` requires `exitCode`.

`reason` on `finished` starts with one of:

| Constant | Value | Meaning |
|---|---|---|
| (empty) | | Runner exited on its own |
| `ReasonTimeout` | `timeout` | Hard deadline reached, runner killed |
| `ReasonTerminated` | `terminated` | Agent received SIGTERM or interrupt, runner stopped |
| `ReasonSetup` | `setup` | Runner download, checksum or extraction failed (`setup: <detail>`) |
| `ReasonBootstrap` | `bootstrap` | Bootstrap failed validation (`bootstrap: <detail>`) |
| `ReasonExec` | `exec` | Runner could not be started (`exec: <detail>`) |

`ExitNotStarted` (`-1`) is the exit code when the runner never ran or was killed by a signal.

## Telemetry

`POST /agent/v1/telemetry` with 1..`MaxTelemetryBatch` samples.

| Field | Meaning |
|---|---|
| `cpuPct` | Total CPU utilisation across all cores, 0–100 |
| `memBytes` / `memTotal` | Used and total physical memory |
| `diskBytes` | Used bytes of the filesystem holding the work directory |
| `netRxBytes` / `netTxBytes` | Cumulative bytes received / sent since boot, summed over all interfaces |

## Instance identity

`X-Spotlane-Instance-Identity` is `EncodeIdentity(Identity)`: unpadded base64url of the JSON
`Identity`, at most `MaxIdentityHeader` bytes. `DecodeIdentity` rejects padding, unknown fields,
trailing data and identities missing the fields their cloud needs:

| `cloud` | Fields |
|---|---|
| `aws` | `document` (instance identity document), `signature` (base64 RSA-SHA256 signature) |
| `gcp` | `token` (metadata server identity JWT, audience = control plane URL, `format=full`) |
| `azure` | `signature` (attested document, PKCS#7, base64) |
