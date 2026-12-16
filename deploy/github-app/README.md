# Spotlane GitHub App

Spotlane receives `workflow_job` webhooks and registers one single-use (JIT) self-hosted runner
per job. Each self-hosted install gets its own private GitHub App; Spotlane Cloud uses one public app.

## Create it (recommended)

```bash
spotlane github-app create -org <your-org> -url https://<spotlane-control-plane>
```

Opens a local page → GitHub shows the app for review → you confirm → GitHub redirects back to
the CLI, which exchanges the one-time code and writes `spotlane-github-app.json` (mode 0600):
app ID, private key, webhook secret, client ID/secret. Put these in your secret manager and
delete the file. Then install the app on the repositories (or all repositories) Spotlane serves.

Flags: `-name` (default `Spotlane (<org>)`, must be unique on GitHub, ≤ 34 chars),
`-repo-runners` (personal accounts, see below), `-public` (Spotlane Cloud only).

## Create it manually

`manifest.json` here is a template: replace `YOUR-ORG` and `https://spotlane.example.com`, or
print one with `spotlane github-app manifest -org <org> -url <url>`. Then either POST it as the
`manifest` form field to `https://github.com/organizations/<org>/settings/apps/new`, or create the
app by hand at that URL with the settings below.

## Permissions and why

| Permission | Access | Why |
|---|---|---|
| Organization → Self-hosted runners | write | Generate JIT runner configs, manage runner groups |
| Repository → Actions | write | Job details, logs for AI failure triage, and rerunning a job whose machine was lost (spot interruption) |
| Repository → Contents | read | Repo-level `.github/spotlane.yml` overrides |
| Repository → Metadata | read | Required by GitHub for every app |
| Repository → Administration | write | **Only with `-repo-runners`**: personal accounts have no org-level runners, so runners must be registered per repository |

Events: `workflow_job` only. Webhook URL: `<control plane>/webhooks/github`.

Spotlane never requests write access to code, pull requests, issues or secrets.

### Existing apps: approve Actions write

Apps created before automatic reruns existed have Actions set to read. Changing the manifest does not
change them:

1. The app's owner sets **Repository permissions → Actions** to **Read and write** under
   `https://github.com/organizations/<org>/settings/apps/<app>/permissions`.
2. Every organization or account that installed the app then has to approve the new permission.
   GitHub asks its owners by email and shows a prompt on the installation's settings page. Until
   they approve, the installation keeps the old permissions
   ([docs](https://docs.github.com/en/apps/maintaining-github-apps/modifying-a-github-app-registration)).

Nothing else depends on it. Without the permission Spotlane behaves as before: a job whose machine is
lost fails, and its record says that the app needs Actions write. The rerun endpoint and its
permission are documented
[here](https://docs.github.com/en/rest/authentication/permissions-required-for-github-apps?apiVersion=2022-11-28).
To keep Actions at read on purpose, leave the permission as it is, or add `retry=false` to the labels.
