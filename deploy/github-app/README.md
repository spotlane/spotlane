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
| Repository → Actions | read | Job details, and logs for AI failure triage |
| Repository → Contents | read | Repo-level `.github/spotlane.yml` overrides |
| Repository → Metadata | read | Required by GitHub for every app |
| Repository → Administration | write | **Only with `-repo-runners`**: personal accounts have no org-level runners, so runners must be registered per repository |

Events: `workflow_job` only. Webhook URL: `<control plane>/webhooks/github`.

Spotlane never requests write access to code, pull requests, issues or secrets.
