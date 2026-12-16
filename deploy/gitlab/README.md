# Spotlane for GitLab CI

Spotlane receives GitLab **Job events** and, for each pending job that carries a `spotlane=` tag,
creates a single-use runner locked to the job's project, starts a VM for it and deletes the runner
when the job ends. Works with GitLab.com and self-managed GitLab.

## Configure the control plane

The installers set this from their GitLab parameters (`CIProvider=gitlab` and `GitLabBaseUrl` on
AWS, `gitlab` on GCP, `gitlabBaseUrl` on Azure). In `server.yaml`:

```yaml
ci:
  gitlab:
    baseURL: https://gitlab.com
    runnerType: project_type
```

`runnerType` is `project_type` (default: runners are created for the job's project) or `group_type`
together with `groupID: <group id>` (runners are created for that group).

## Access token and secrets

Create a personal, group or project access token with the scopes `create_runner`, `manage_runner`
and `api`. The token's user needs the Owner role (or Maintainer to delete project runners) on
the projects or group Spotlane serves. The `api` scope is what lets Spotlane
retry a job whose machine was lost (spot interruption); GitLab documents no narrower scope for
[retrying a job](https://docs.gitlab.com/api/jobs/). It grants full API access to everything the token
can reach, so prefer a project or group token over a personal one. With `read_api` instead, everything
else works, including job logs for failure triage, and a job whose machine is lost stays failed with a
message that says why.

| Secret | Value |
|---|---|
| `gitlab/api-token` | The access token above |
| `gitlab/webhook-secret` | The webhook secret token, or a `whsec_` signing token (GitLab 19.0+) |

Store them through the installer parameters, or in the web UI under **Setup → CI provider**. The
token is never placed on a VM; each VM only gets its own short-lived runner token.

## Webhook

In the project or group: **Settings → Webhooks → Add new webhook**.

- URL: `<control plane>/webhooks/gitlab`
- Secret token: the value stored as `gitlab/webhook-secret` (or set a signing token)
- Trigger: **Job events** only

With a signing token Spotlane checks the `webhook-signature` header and rejects deliveries older
than 5 minutes; otherwise it compares `X-Gitlab-Token`.

## Use it in `.gitlab-ci.yml`

```yaml
test:
  tags:
    - spotlane=$CI_PIPELINE_ID/cpu=4/ram=16
  script:
    - make test
```

The `spotlane=` tag selects the machine; the label syntax is the same as on every CI provider.
GitLab expands CI/CD variables in `tags`. Tags must not contain commas.

## How jobs are matched

GitLab cannot bind a runner to one job id, so Spotlane matches by tags: each runner is created with
exactly the job's tags, locked to the project and limited to one build. Jobs in the same project with
the same tags are interchangeable, which keeps totals right. If another runner with matching tags
takes the job first, the Spotlane runner exits after its wait timeout (10 minutes) and the VM is
removed. Always use a `spotlane=` tag; untagged jobs are not served.

## Troubleshooting

- **Webhook returns 401**: the secret token in GitLab differs from `gitlab/webhook-secret`.
- **Webhook returns 503**: GitLab is enabled but `gitlab/api-token` or `gitlab/webhook-secret` is
  missing. Store both under **Setup → CI provider**.
- **403 when creating runners**: the token lacks `create_runner` or the user lacks the Owner role.
- **Job not retried after an interruption**: the token has `read_api` instead of `api`, or its user
  cannot run the job (Developer role, or access to a protected branch or environment).
- **Runner left over in GitLab**: deletion needs `manage_runner`; Spotlane retries cleanup.
