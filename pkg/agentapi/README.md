# pkg/agentapi

Wire contract between `spotlane agent` on runner VMs and the control plane. Paths are versioned
under `/agent/v1/`. Every call carries `Authorization: Bearer <one-job token>` and
`X-Spotlane-Instance-Identity`.

## Bootstrap

`GET /agent/v1/bootstrap` returns `Bootstrap`. `timeoutSeconds` is required and positive; it is the
hard deadline for the job, counted by the agent from receipt (`Bootstrap.Timeout()`).
`runnerUrl` requires a 64-character hex `runnerSha256`.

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
