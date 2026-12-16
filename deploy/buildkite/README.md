# Spotlane for Buildkite

Spotlane receives Buildkite **job webhooks** and, for each scheduled command job whose agent rules
include `spotlane=`, starts a VM whose agent acquires exactly that job and disconnects when it ends.

## Configure the control plane

The installers set this from their Buildkite parameters (`CIProvider=buildkite` on AWS,
`buildkite` on GCP, `buildkiteEnabled` on Azure). In `server.yaml`:

```yaml
ci:
  buildkite: {}
```

## Tokens and secrets

| Secret | Value | Required |
|---|---|---|
| `buildkite/webhook-secret` | The webhook token | yes |
| `buildkite/agent-token` | A cluster agent token for the cluster that runs Spotlane jobs | yes |
| `buildkite/api-token` | A REST API access token with the scopes `read_build_logs`, `read_builds` and `write_builds` | no |

Store them through the installer parameters, or in the web UI under **Setup → CI provider**. All
three installers create `buildkite/api-token` empty and let the server write it:

- AWS: put a value into the `<stack>/buildkite/api-token` secret.
- GCP: set `buildkite_api_token` (write-only) and `buildkite_api_token_version = 1`.
- Azure: set the `buildkiteApiToken` parameter.

`buildkite/api-token` has two uses. `read_build_logs` lets failure triage read job logs; without it,
triage works from the job record and telemetry. `read_builds` and `write_builds` let Spotlane find and
[retry](https://buildkite.com/docs/apis/rest-api/jobs) a job whose machine was lost (spot
interruption); without them that job stays failed and its record says why. If your pipelines already
[retry automatically](https://buildkite.com/docs/pipelines/configure/retry) on exit status `-1`,
Spotlane sees the job was retried and does not retry it again. The agent token is placed on each VM to start its agent.

Create the agent token under **Agents → your cluster → Agent tokens**. Organizations created before
clusters existed can still use an unclustered token, which Buildkite has deprecated.

## Webhook

In **Organization Settings → Notification Services → Add → Webhook**:

- URL: `<control plane>/webhooks/buildkite`
- Token: the value stored as `buildkite/webhook-secret`, sent as a token or as an HMAC signature
- Events: `job.scheduled`, `job.started`, `job.finished`
- Pipelines: the pipelines Spotlane serves

With a signature Spotlane checks `X-Buildkite-Signature` and rejects deliveries older than 5
minutes; otherwise it compares `X-Buildkite-Token`.

## Use it in `pipeline.yml`

```yaml
steps:
  - command: make test
    agents:
      spotlane: "$BUILDKITE_BUILD_ID/cpu=4/ram=16"
```

The `spotlane` agent rule selects the machine; the label syntax is the same as on every CI provider.
Buildkite interpolates `$BUILDKITE_BUILD_ID` when the pipeline is uploaded. Other `key=value` rules
(for example `queue`) are passed to the agent as tags; wildcard rules are ignored.

## Troubleshooting

- **Webhook returns 401**: the webhook token differs from `buildkite/webhook-secret`.
- **Webhook returns 503**: Buildkite is enabled but `buildkite/webhook-secret` or
  `buildkite/agent-token` is missing. Store both under **Setup → CI provider**.
- **Job stays scheduled**: the step has no `spotlane` agent rule, or the webhook does not send
  `job.scheduled`.
- **Agent fails to register**: the agent token belongs to a different cluster than the pipeline.
- **Triage says no log is available**: store `buildkite/api-token` with `read_build_logs`.
- **Job not retried after an interruption**: `buildkite/api-token` is empty or lacks `read_builds` and
  `write_builds`.
