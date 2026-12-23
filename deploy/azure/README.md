# Spotlane on Azure (self-hosted)

Bicep installer for the Spotlane control plane in your own Azure subscription. Everything is
serverless and scales to zero: Container Apps (min replicas 0), Cosmos DB for NoSQL serverless,
Storage queue/blob, Key Vault, a per-minute Container Apps Job for the tick. Runner VMs (one per CI
job, spot preferred) are created by the server in a separate resource group.

[![Deploy to Azure](https://aka.ms/deploytoazurebutton)](https://portal.azure.com/#create/Microsoft.Template/uri/https%3A%2F%2Fraw.githubusercontent.com%2Fspotlane%2Fspotlane%2Fmain%2Fdeploy%2Fazure%2Fazuredeploy.json)

> **Server prerequisite.** This installer targets a `spotlane-server` image that implements the
> Azure queue consumer and the `tick` subcommand described in
> [Server changes required](#server-changes-required). With an older image, set
> `enableTickJob=false`; queued work is then not processed on Azure.

| File | Purpose |
|---|---|
| `main.bicep` | Subscription-scope entry point: resource groups, subscription custom role, modules |
| `modules/controlplane.bicep` | Identity, Cosmos DB, Storage, Key Vault, Container Apps environment/app/job, data-plane RBAC, `server.yaml` |
| `modules/runners.bicep` | Runner VNet/subnet/NSG, optional NAT gateway |
| `modules/runner-rbac.bicep` | Custom role on the runner resource group |
| `modules/images.bicep` | Compute Gallery, image definitions, image builder identity, gallery RBAC |
| `modules/image-build-rbac.bicep` | Contributor for the image builder on the build resource group |
| `modules/image-builder.bicep` | Scheduled image build job and the deployment script that starts it |
| `scripts/bootstrap-secrets.sh` | Deployment script: creates keys and CI placeholders in Key Vault only when absent |
| `azuredeploy.json` | ARM JSON compiled from `main.bicep` (the portal button only accepts ARM JSON) |
| `example.bicepparam` | Example parameters (CLI deployments) |

## What gets deployed

```
<prefix>-control-plane                         <prefix>-runners
├─ <prefix>-server-id (user-assigned MI)       ├─ <prefix>-runners-vnet / subnet "runners"
├─ Container Apps env (Consumption profile)    ├─ <prefix>-runners-nsg (no inbound rules)
│  ├─ <prefix>-server  app, ingress external   ├─ [<prefix>-runners-nat + public IP]  (runnerOutbound=natGateway)
│  └─ <prefix>-tick    job, cron "* * * * *"   └─ spotlane-* VMs, NICs, OS disks (created by the server)
├─ Cosmos DB NoSQL serverless: db spotlane / jobs, instances, settings
├─ Storage (no shared key): queue spotlane, blob containers spotlane, cache
├─ Key Vault (RBAC mode, soft delete 7 days)
├─ <prefix>-bootstrap-id + deployment script  (keyMode=script)
├─ Log Analytics workspace                    (enableLogs=true)
├─ <prefix>-image-build  job, cron runnerImageBuildSchedule  (runnerImageBuild=true)
└─ <prefix>-image-start-id + deployment script               (runnerImageBuildOnDeploy=true)

<prefix>-images (runnerImageBuild=true)        <prefix>-image-build (runnerImageBuild=true)
├─ <prefix>_images Compute Gallery             └─ temporary Packer build VMs, disks, NICs,
│  ├─ ubuntu24-full-x64   (x64, Gen2)             public IPs, VNets (created and deleted per build)
│  └─ ubuntu24-full-arm64 (Arm64, Gen2)
└─ <prefix>-image-builder-id (user-assigned MI)
```

### Cosmos DB containers

Transcribed from `internal/platform/azure/store.go` `Containers()` / `IndexingPolicy()` /
`PartitionKeyPath` (spotlane-server): containers `jobs`, `instances`, `settings`; partition key
`{"kind":"Hash","paths":["/pk"],"version":2}`; indexing policy
`{"automatic":true,"indexingMode":"consistent","includedPaths":[{"path":"/orgId/?"},{"path":"/state/?"},{"path":"/ord/?"},{"path":"/hist/?"}],"excludedPaths":[{"path":"/*"}],"compositeIndexes":[[{"path":"/hist","order":"ascending"},{"path":"/ord","order":"descending"}]]}`;
`defaultTtl: -1` (`PerItemTTL`) on every container, so items that carry a `ttl` expire and all
others never do: ephemeral entries in `settings` and hourly spend buckets in `jobs` (kept
`platform.SpendRetention`, 400 days, after their hour). On serverless accounts the deletion of
expired items is billed in RU like a delete.
The `/hist` paths serve the job history used by triage (recent runs of the same job, newest
first, one single-partition query); a two-property `ORDER BY` needs that composite index, so
redeploy the template before rolling out a server that queries history. Updating the policy
starts an online index transformation; jobs written by older server versions have no `hist`
and simply do not appear in history, so no backfill is needed.
Serverless: no throughput on the database or containers. Local (key) auth is disabled, so only
Entra ID data-plane RBAC works.

### `server.yaml` delivery

The template builds `server.yaml` as JSON (valid YAML, decoded by `app.LoadConfig` with
`KnownFields`), stores it as the Container Apps secret `server-config` and mounts it with a
`Secret` volume at `/etc/spotlane/server.yaml` (volume `secrets[].path`), the server's default
`-config` path; `SPOTLANE_SERVER_CONFIG` is set to the same path. The optional `azureCaPem`
becomes `/etc/spotlane/azure-ca.pem` and `identity.azureCAFile`, a preload of the intermediate CAs
for IMDS attested data. Without it the server fetches the issuing intermediate from the signing
certificate's AIA `CA Issuers` URL (hosts restricted to `www.microsoft.com` and
`caissuers.microsoft.com`, result cached; see [Attested-data intermediates](#attested-data-intermediates)).
The app and the job mount the
same volume. `AZURE_CLIENT_ID` is set to the user-assigned identity's client id so
`azidentity.NewDefaultAzureCredential` picks that identity. The file contains no secrets (the SSH
public key only); secrets stay in Key Vault and are read by the server at startup.

Generated `server.yaml` (shape):

```yaml
controlPlaneURL: https://<prefix>-server.<env default domain>   # or controlPlaneUrl
platform:
  kind: azure
  azure: {cosmosEndpoint, cosmosDatabase: spotlane, queueServiceURL, queueName: spotlane,
          keyVaultURL, blobServiceURL, blobContainer: spotlane}
clouds:
  azure: {regions: [<runnerLocation>], subscriptionID, resourceGroup: <prefix>-runners,
          networks: {<runnerLocation>: {subnetID}}, sshPublicKey, osDiskType}
ci: {github: {appID, clientID?}} | {gitlab: {baseURL}} | {buildkite: {}}
identity: {azureSubscriptions: [<subscription>], azureCAFile?: /etc/spotlane/azure-ca.pem}
auth: {adminTokenSecretName: auth/admin-token, sessionKeySecretName: auth/session-keys,
       issuer?, clientID?, clientSecretName?: auth/oidc-client-secret, allowedEmails?, allowedDomains?, allowedGroups?}
images: {ubuntu24-full-x64: {azure: <runnerImageX64>}, ubuntu24-full-arm64: {azure: <runnerImageArm64>}}
scheduler: {defaultOrg}
telemetry?: {otlp: {endpoint, temporality, headersSecret?: telemetry/otlp-headers, resourceAttributes?}}
alerts?: {slack?: {urlSecret}, webhook?: {url, signingSecret}, email?: {host, port, from, to, username?, passwordSecret?}}
```

### Key Vault secrets

Names are `EncodeSecretName()` of the server's logical names (`[a-z0-9]` kept, other bytes become
`-` + two hex digits):

| Logical name | Key Vault name | Source |
|---|---|---|
| `token-key` | `token-2dkey` | generated (≥ 32 bytes) |
| `internal-key` | `internal-2dkey` | generated (≥ 32 bytes) |
| `github/private-key` | `github-2fprivate-2dkey` | parameter or placeholder |
| `github/webhook-secret` | `github-2fwebhook-2dsecret` | parameter or placeholder |
| `gitlab/api-token` | `gitlab-2fapi-2dtoken` | parameter or placeholder |
| `gitlab/webhook-secret` | `gitlab-2fwebhook-2dsecret` | parameter or placeholder |
| `buildkite/webhook-secret` | `buildkite-2fwebhook-2dsecret` | parameter or placeholder |
| `buildkite/agent-token` | `buildkite-2fagent-2dtoken` | parameter or placeholder |
| `buildkite/api-token` | `buildkite-2fapi-2dtoken` | optional `buildkiteApiToken` or placeholder (then triage reads no Buildkite logs and lost jobs are not retried) |
| `auth/admin-token` | `auth-2fadmin-2dtoken` | generated (64 characters), or `adminToken` with `keyMode=provided` |
| `auth/session-keys` | `auth-2fsession-2dkeys` | generated (base64 of 48 bytes), or `sessionKey` with `keyMode=provided`; rotated by the server |
| `auth/oidc-client-secret` | `auth-2foidc-2dclient-2dsecret` | `oidcClientSecret` or placeholder; only with `oidcConfidentialClient=true` |
| `telemetry/otlp-headers`, `alerts/…` | see [Metrics and alerts](#metrics-and-alerts) | parameter or placeholder; only for enabled features |

**How keys are generated.** Bicep/ARM has no random-bytes function. `newGuid()` is the only
non-deterministic function and "can only be used in the default value for a parameter"; it is
re-evaluated on every deployment that does not pass the value, so keys would rotate on every
upgrade (invalidating in-flight runner tokens) [bicep-functions-string]. .NET's `Guid.NewGuid`
documentation also says applications should **not** use it for cryptographic purposes (at most 122
bits of entropy, partially predictable bit pattern) [guid-newguid]. So with `keyMode=script`
(default) a Bicep deployment script (Azure CLI) running as `<prefix>-bootstrap-id` (Key Vault
Secrets Officer on this vault only) writes `head -c 48 /dev/urandom | base64` (48 random bytes →
64-character value, the value's bytes are used as the HMAC key; the server requires ≥ 32) **only if
the secret does not exist**. CI secrets are written when a non-empty parameter is passed, otherwise
a `REPLACE_ME` placeholder is created only if absent. Redeploying never rotates keys or overwrites
secrets you set by hand. The script runs on every deployment (`forceUpdateTag = utcNow()`), which
is safe because it is idempotent. Secure values are passed as `secureValue` environment variables
and written through a temp file (never echoed) [deployment-script].

The deployment script service creates a temporary storage account and container instance
(`*azscripts`), deleted after success (`cleanupPreference: OnSuccess`, `retentionInterval: PT1H`)
[deployment-script]. If policy forbids that, use `keyMode=provided` and pass `tokenKey` /
`internalKey` (e.g. `openssl rand -base64 48`); pass the **same** values on every upgrade. In that
mode CI secrets are not created by the template; set them with `az keyvault secret set`.
`adminToken` and `sessionKey` are required on the first `provided` deployment; afterwards leave them
empty to keep the stored values (passing them again writes a new version, and a session key the
server rotated in the meantime would be replaced, signing users out).

### Authentication

The web UI and `/api/v1` require sign-in; the server refuses to start on Azure without the `auth`
block, which the template always writes.

- **Admin token** (`auth-2fadmin-2dtoken`): 64 characters, inside the server's 32 to 512 range.
  Read it with `az keyvault secret show --vault-name <keyVaultName> --name auth-2fadmin-2dtoken --query value -o tsv`
  (needs a data-plane role such as the `adminPrincipalId` Secrets Officer). Use it as
  `Authorization: Bearer <token>` or at `<controlPlaneUrl>/auth/token-login`. Writing CI secrets
  from the setup wizard requires an admin-token session. Optional hardening: replace the value with
  `sha256:<64 hex>` of the token (accepted by the server), keeping the raw token elsewhere.
- **Session keys** (`auth-2fsession-2dkeys`): the server expects one base64 key of at least 32 bytes
  per line; `head -c 48 /dev/urandom | base64` is exactly that (64 characters, 48 bytes). Created
  up front so two cold replicas do not race to generate it.
- **OIDC**: register a client with the `oidcRedirectUri` output (`<controlPlaneUrl>/auth/callback`)
  as redirect URI. The default `controlPlaneUrl` depends on the Container Apps environment domain,
  so deploy once, register, then redeploy with `oidcIssuer`, `oidcClientId`, at least one of
  `oidcAllowedEmails` / `oidcAllowedDomains` / `oidcAllowedGroups` and, for a confidential client,
  `oidcConfidentialClient=true` plus `oidcClientSecret`. Bicep has no template-level assertions, so
  an incomplete OIDC configuration (no client id, no allow list) is rejected by the server at start
  (`auth: invalid config`), not by the deployment.
- `controlPlaneUrl` must be an `https` origin without path or trailing slash; the session cookie
  uses the `__Host-` prefix and the auth routes are mounted at the root.

## Deploy

### Prerequisites

- Owner (or Contributor + Role Based Access Control Administrator) on the subscription: the
  template creates resource groups, two custom role definitions and role assignments.
- Resource providers registered: `Microsoft.App`, `Microsoft.DocumentDB`, `Microsoft.Storage`,
  `Microsoft.KeyVault`, `Microsoft.Network`, `Microsoft.Compute`, `Microsoft.ManagedIdentity`,
  `Microsoft.OperationalInsights`, `Microsoft.ContainerInstance` (deployment scripts).
- Runner images: by default the template builds them in your subscription (see
  [Runner images](#runner-images)). With `runnerImageBuild=false`, bring an image containing
  `/usr/local/bin/spotlane` (agent), referenced by `runnerImageX64` / `runnerImageArm64`
  (`Publisher:Offer:Sku:Version`, a Compute Gallery image id, or `/CommunityGalleries/...`). If it
  is a private gallery image in another resource group, grant the server identity
  `Microsoft.Compute/galleries/images/versions/read` on it.
- Quota for one `Standard_D2s_v5` (x64) and one `Standard_D2ps_v5` (arm64) on-demand VM in
  `runnerLocation` while an image build runs.
- An SSH public key (`ssh-keygen -t ed25519 -f runner && cat runner.pub`); runners have no inbound
  access, keep or discard the private key.
- Optional: the Azure intermediate CA certificates (PEM) from the Azure Certificate Authority
  details page [azure-ca], passed as `azureCaPem`, only when the server cannot reach the AIA hosts
  (see [Attested-data intermediates](#attested-data-intermediates)).

### Portal ("Deploy to Azure")

1. Click the button. The template is subscription-scoped (`subscriptionDeploymentTemplate.json`
   schema), so the portal asks for a deployment region; the scope comes from the schema
   [deploy-button].
2. Fill `serverImage`, `runnerSshPublicKey`, the CI section (e.g. `githubAppId`,
   `githubPrivateKey`, `githubWebhookSecret` from `spotlane github-app create`, see
   `deploy/github-app`; GitLab and Buildkite: `deploy/gitlab`, `deploy/buildkite`),
   optionally `runnerImageX64` / `runnerImageArm64` (only to use your own images instead of the
   built ones), `azureCaPem` and `adminPrincipalId` (your object id, to manage secrets later).
3. After deployment, read the outputs: `controlPlaneUrl`, `githubWebhookUrl`,
   `runnerImageBuildCommand`. The first runner image build takes 30–60 minutes; CI jobs cannot
   start a runner until it has published a version.
4. If you left CI secrets empty, set them, then restart the revision:

   ```bash
   az keyvault secret set --vault-name <keyVaultName> --name github-2fprivate-2dkey --file app.pem --encoding utf-8
   az keyvault secret set --vault-name <keyVaultName> --name github-2fwebhook-2dsecret --file webhook.txt --encoding utf-8
   az containerapp revision restart -g <prefix>-control-plane -n <prefix>-server \
     --revision $(az containerapp show -g <prefix>-control-plane -n <prefix>-server --query properties.latestRevisionName -o tsv)
   ```

5. Point the CI provider's webhook at `<controlPlaneUrl>/webhooks/github` (or the provider's path).

### CLI

```bash
az deployment sub create --location eastus --template-file deploy/azure/main.bicep \
  --parameters deploy/azure/example.bicepparam
```

### Building `azuredeploy.json`

The portal button cannot deploy Bicep, only ARM JSON from a public URL [deploy-button]. After any
change to the Bicep files, regenerate and commit:

```bash
az bicep build --file deploy/azure/main.bicep --outfile deploy/azure/azuredeploy.json
# or the standalone CLI: bicep build deploy/azure/main.bicep --outfile deploy/azure/azuredeploy.json
```

`bicep build` is offline (no Azure login). CI should fail when the committed JSON differs from a
fresh build. The button URL is `https://portal.azure.com/#create/Microsoft.Template/uri/` + the
URL-encoded raw URL of `azuredeploy.json`.

## Parameters

| Parameter | Default | Notes |
|---|---|---|
| `location` | deployment region | Control plane region |
| `runnerLocation` | `location` | Single runner region (one VNet); add more by extending `runners.bicep` and `clouds.azure.networks` |
| `prefix` | `spotlane` | 3–11 chars, lowercase letters, digits, `-` |
| `controlPlaneResourceGroupName`, `runnerResourceGroupName` | `<prefix>-control-plane`, `<prefix>-runners` | |
| `serverImage` | required | Pin a digest in production |
| `registryServer`, `registryUsername`, `registryPassword` | empty | Private registry credentials (stored as a Container Apps secret) |
| `controlPlaneUrl` | app default FQDN | Set when using a custom domain; `https://host`, no path |
| `oidcIssuer`, `oidcClientId` | empty | Empty issuer = admin token only |
| `oidcConfidentialClient`, `oidcClientSecret` | false, empty | Secure secret; empty keeps the stored value |
| `oidcAllowedEmails`, `oidcAllowedDomains`, `oidcAllowedGroups` | `[]` | At least one with OIDC; a user must match every category that is set |
| `otlpEndpoint`, `otlpTemporality` | empty, `cumulative` | OTLP/HTTP metrics receiver, and `cumulative` or `delta`. Empty sends no metrics. See [Metrics and alerts](#metrics-and-alerts) |
| `otlpHeadersEnabled`, `otlpHeaders` | false, empty | Authentication headers of the receiver (needs `https`). Secure value; empty keeps the stored value |
| `otlpResourceAttributes` | `{}` | Extra resource attributes on every metric; values must be strings |
| `alertsSlackEnabled`, `alertsSlackWebhookUrl` | false, empty | Slack alerts. Secure URL; empty keeps the stored value |
| `alertsWebhookUrl`, `alertsWebhookSigningSecret` | empty | `https` URL that receives signed alerts. Secure signing secret; empty keeps the stored value |
| `alertsEmailHost`, `alertsEmailPort`, `alertsEmailFrom`, `alertsEmailTo` | empty, 587, empty, `[]` | Alert email; a host needs a sender and at least one recipient. Each address is `ci@example.com` or `Spotlane <ci@example.com>`, one per entry; the name may hold only letters, digits, `-`, `_` and single spaces |
| `alertsEmailUsername`, `alertsSmtpPassword` | empty | SMTP sign-in; empty user name sends without authentication. Secure password; empty keeps the stored value |
| `defaultOrg` | `default` | `scheduler.defaultOrg` |
| `githubAppId`, `githubClientId` | 0, empty | 0 disables GitHub |
| `gitlabBaseUrl` | empty | Empty disables GitLab |
| `buildkiteEnabled` | false | |
| `githubPrivateKey`, `githubWebhookSecret`, `gitlabApiToken`, `gitlabWebhookSecret`, `buildkiteWebhookSecret`, `buildkiteAgentToken`, `buildkiteApiToken` | empty | Secure. Empty keeps the stored value. `buildkiteApiToken` is optional: `read_build_logs` for failure-triage logs, `read_builds` and `write_builds` to retry jobs whose machine was lost |
| `keyMode` | `script` | `script` or `provided` (see above) |
| `tokenKey`, `internalKey` | empty | `keyMode=provided` only |
| `adminToken`, `sessionKey` | empty | `keyMode=provided` only; required on the first deployment, then empty keeps the stored value |
| `adminPrincipalId`, `adminPrincipalType` | empty, `User` | Gets Key Vault Secrets Officer |
| `runnerSshPublicKey` | required | |
| `runnerImageX64`, `runnerImageArm64` | empty | Become `images.ubuntu24-full-{x64,arm64}.azure` (the server's default image names). Empty with `runnerImageBuild=true` = the built gallery image definition id (latest version); an explicit value wins |
| `runnerImageBuilder` | required (pinned in release bundles) | `spotlane-image-builder` container image; pin a digest |
| `runnerImageBuild` | true | Build runner images in this subscription. false: at least one of `runnerImageX64` / `runnerImageArm64` is required, else the deployment fails |
| `runnerImageBuildOnDeploy` | true | Start a build during deployment when `runnerImageBuilder` or `runnerImageBuildImages` changes |
| `runnerImageBuildSchedule` | `0 3 * * 0` | Rebuild cron, UTC (Sundays 03:00) |
| `runnerImageKeep` | 3 | Gallery versions kept per image |
| `runnerImageBuildImages` | `ubuntu24-full-x64`, `ubuntu24-full-arm64` | Drop arm64 in regions without `Dpsv5` VMs. Opt-in: `ubuntu24-gpu-x64` (builds on `Standard_NC4as_T4_v3`, needs NCASv3_T4 quota) and `windows25-full-x64` (builds on `Standard_D4s_v5` at the Windows rate). Both are added to the server config when listed. The GPU image has the CUDA driver; for NVadsA10_v5 or NCv6 build it with `azure_gpu_driver=grid` and set `clouds.azure.gpuDriver: grid` |
| `runnerImageResourceGroupName`, `runnerImageBuildResourceGroupName` | `<prefix>-images`, `<prefix>-image-build` | Gallery group; dedicated build group (the builder is Contributor on it) |
| `runnerOsDiskType` | `StandardSSD_LRS` | |
| `runnerOutbound` | `default` | `default` or `natGateway` (see Networking) |
| `runnerVnetAddressPrefix`, `runnerSubnetAddressPrefix` | `10.80.0.0/16`, `10.80.0.0/20` | /20 = 4,091 usable addresses = concurrent runners |
| `azureCaPem` | empty | Optional preload of the intermediate CA PEM bundle for IMDS attested data (`identity.azureCAFile`); empty = fetched via AIA |
| `maxReplicas` | 5 | App replica cap |
| `queueLengthPerReplica` | 20 | KEDA `queueLength` target |
| `enableTickJob` | true | Needs a server with `tick` |
| `enableLogs` | true | Log Analytics workspace (30-day retention) |
| `objectStorageCache`, `cacheRetentionDays` | true, 10 | Blob container for GitHub Actions jobs labelled `extras=s3-cache`, and the days before an entry expires. Needs `githubAppId`; free until a job uses it. Deploys the storage account's lifecycle policy (an account has only one) |

## Metrics and alerts

Both are off by default, and then `server.yaml` has no `telemetry` or `alerts` section. A server
older than these settings refuses the sections at start, so upgrade the server image before (or
together with) turning them on. Alert rules (daily budget, muted alerts, cost reports) are not
installer settings: set them under `alerts:` in the organization's `spotlane.yml`.

```bicep
param otlpEndpoint = 'https://otlp.example.com'
param otlpHeadersEnabled = true
param otlpHeaders = readEnvironmentVariable('SPOTLANE_OTLP_HEADERS', '')
param otlpResourceAttributes = { 'deployment.environment.name': 'prod' }
param alertsSlackEnabled = true
param alertsWebhookUrl = 'https://hooks.example.com/spotlane'
param alertsEmailHost = 'smtp.example.com'
param alertsEmailFrom = 'Spotlane <ci@example.com>'
param alertsEmailTo = ['ops@example.com']
param alertsEmailUsername = 'apikey'
```

Invalid combinations fail the deployment. The server reads these Key Vault secrets:

| Secret | Key Vault name | Value | While unset |
|---|---|---|---|
| `telemetry/otlp-headers` | `telemetry-2fotlp-2dheaders` | one `Name=Value` header per line, or separated by commas. A comma or a percent sign inside a value must be percent-encoded (`%2C`, `%25`) | exports go out without headers |
| `alerts/slack-webhook-url` | `alerts-2fslack-2dwebhook-2durl` | the [incoming webhook](https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/) URL (`https://hooks.slack.com/…` or `https://hooks.slack-gov.com/…`) | Slack alerts fail |
| `alerts/webhook-signing-secret` | `alerts-2fwebhook-2dsigning-2dsecret` | any random string, for example `openssl rand -hex 32`. `X-Spotlane-Alert-Signature` is then `v1=` and the hex HMAC-SHA256 of `<X-Spotlane-Alert-Timestamp>.<body>` | requests are sent unsigned |
| `alerts/smtp-password` | `alerts-2fsmtp-2dpassword` | the SMTP password | email alerts fail |

With `keyMode=script` each secret of an enabled feature is created, from its secure parameter
(`otlpHeaders`, `alertsSlackWebhookUrl`, `alertsWebhookSigningSecret`, `alertsSmtpPassword`) or as a
`REPLACE_ME` placeholder, which counts as unset. Enter or change the values on the dashboard's
Settings page, signed in with the admin token, or with the CLI:

```bash
az keyvault secret set --vault-name <keyVaultName> --name telemetry-2fotlp-2dheaders --file headers.txt --encoding utf-8
```

With `keyMode=provided` a secret is created, and becomes writable from the Settings page, only when
its parameter is passed; otherwise set it with the CLI. No restart is needed: alert secrets are read
for every message, headers are cached for up to 5 minutes. Changing the other settings starts a new
revision, because the template then changes `SPOTLANE_CONFIG_REVISION` on the app.

**Backends.** Metrics go out once a minute with the tick as OTLP over HTTP (protobuf, gzip) to
`<endpoint>/v1/metrics`; an endpoint that already ends in `/v1/metrics` is used as is.

| Backend | Endpoint | Temporality | Headers secret |
|---|---|---|---|
| [Grafana Cloud](https://grafana.com/docs/grafana-cloud/send-data/otlp/send-data-otlp/) | `https://otlp-gateway-<region>.grafana.net/otlp` | `cumulative` | `Authorization=Basic <base64 of instance-id:token>` |
| [Datadog](https://docs.datadoghq.com/opentelemetry/setup/otlp_ingest/metrics/) | `https://otlp.datadoghq.com` (use your site's host) | `delta` | `dd-api-key=<API key>` |

Datadog accepts only delta sums and histograms: it answers a cumulative export with success and
drops those metrics. Use `delta` for any backend with that rule, `cumulative` for
Prometheus-style ones.

**Network.** The tick job sends metrics and the server app sends alerts. Both run in a Container Apps
environment without a custom VNet, which
[reaches the internet](https://learn.microsoft.com/azure/container-apps/networking) whatever
`runnerOutbound` is. If you put an egress firewall in front of the environment, allow the OTLP
endpoint, `hooks.slack.com`, the alert webhook's host (all HTTPS) and the SMTP host on its port.
Email always uses TLS: implicit on port 465, STARTTLS (required) on any other port.
[Port 25 is not supported](https://learn.microsoft.com/troubleshoot/azure/virtual-network/troubleshoot-outbound-smtp-connectivity);
use 587 or 465.

`alertsWebhookUrl` is stored in plain text in the `server.yaml` secret and in the deployment's
parameters, so do not put a token in it. Metrics need `enableTickJob=true`. URLs need a host name or
an IPv4 address; IPv6 literals are rejected.

**Turning a feature off keeps its secret.** The deployment is
[incremental](https://learn.microsoft.com/azure/azure-resource-manager/templates/deployment-modes), so
the Key Vault secret and its value stay, and turning the feature on again uses them. Delete the
secret from the vault yourself if the value should be gone.

## Runner images

With `runnerImageBuild=true` (the default) runner images are built in your subscription from the
pinned `runnerImageBuilder` container (Packer `azure-arm`, `images/builder`); no image is pulled
from a Spotlane-hosted gallery.

- **Where.** A Compute Gallery `<prefix>_images` in `<prefix>-images` (region `runnerLocation`)
  with one image definition per entry of `runnerImageBuildImages` (Linux, generalized, Hyper-V
  Gen2, identifier `spotlane` / `spotlane-runner` / `<image>`). Versions are named
  `YYYY.MMDD.hhmm`. Unless `runnerImageX64` / `runnerImageArm64` are set, the server config
  points at the image **definition** id, which Azure resolves to the latest version at VM
  creation, so a finished build is used by the next runner without a redeploy.
- **When.** On deployment: a deployment script starts the job whenever `runnerImageBuilder` (pinned
  per release) or the image list changes, so every release upgrade rebuilds. The script resource
  is kept 26 days (`retentionInterval`); a redeploy after that starts one extra build even without
  a change. Weekly: the job's own schedule, `runnerImageBuildSchedule` (UTC), picks up Ubuntu and
  package updates.
- **Manual run.** Use the `runnerImageBuildCommand` output:

  ```bash
  az containerapp job start -n <prefix>-image-build -g <prefix>-control-plane
  az containerapp job execution list -n <prefix>-image-build -g <prefix>-control-plane -o table
  ```

  Logs are in Log Analytics (`ContainerAppConsoleLogs_CL`, `enableLogs=true`).
- **Locked-down subscriptions.** Deployment scripts need Azure Container Instances and create a
  temporary storage account with shared key access [deployment-script]; a policy that denies either
  fails the deployment. Set `runnerImageBuildOnDeploy=false` and start the job manually after each
  upgrade; the weekly schedule still runs.
- **Disabling.** `runnerImageBuild=false` plus `runnerImageX64` and/or `runnerImageArm64`.
  Resources from an earlier build-enabled deployment stay (incremental mode): delete
  `<prefix>-images`, `<prefix>-image-build` and the `<prefix>-image-build` job yourself.
- **Retention.** After each build, versions beyond `runnerImageKeep` (oldest first) are deleted
  per image. A failed build publishes nothing and leaves the previous versions in place.
- **Network.** Packer creates a VNet, a public IP and a NIC for each build VM in
  `<prefix>-image-build` and connects over SSH from the job's outbound address [packer-azure] (Container Apps
  egress, not fixed). SSH uses a key generated per build; the VM lives for the length of the build.
  An egress firewall on the Container Apps environment must allow SSH (TCP 22) to Azure public IPs
  and HTTPS to Azure Resource Manager, Ubuntu mirrors and `ghcr.io`.
- **Identity.** Container Apps jobs have no IMDS endpoint, and Packer's managed-identity auth only
  uses IMDS, so the builder signs in with `az login --identity --client-id <builder clientId>`
  (the job's `IDENTITY_ENDPOINT`) and Packer uses Azure CLI auth; pruning uses a token from the same
  endpoint. The job therefore sets `AZURE_CLIENT_ID` to `<prefix>-image-builder-id` and passes the
  subscription explicitly (`PKR_VAR_azure_subscription_id`).
- **Timeouts and orphans.** One execution may run 4 hours (`replicaTimeout` 14400 s) and is not
  retried (`replicaRetryLimit` 0) so a hung build never stacks a second one. A replica killed at the
  timeout cannot run Packer's cleanup, so its VM, disk, NIC, public IP and VNet stay in
  `<prefix>-image-build`. That group is used only for builds: when no execution is running, delete
  everything in it (`az resource list -g <prefix>-image-build`). A manual start during a running
  execution runs a second build in parallel; avoid it.
- **Cost (estimate).** Per build: two on-demand VMs (`Standard_D2s_v5`, `Standard_D2ps_v5`, each
  about $0.08–$0.10/hour in `eastus`) with a standard OS disk and a public IP for 30–60 minutes,
  plus the job (1 vCPU, 2 GiB) for the same time; about $0.10–$0.25 per build, under $1/month
  with the weekly schedule. Gallery storage: `runnerImageKeep` versions per image, billed as
  Standard LRS snapshot storage of the used OS disk size (a few GB each), roughly $1–$2/month for
  two images. Check [retail-prices] for your region.

## Attested-data intermediates

The IMDS attested document carries only the signing certificate. The server completes the chain
by fetching the issuing intermediate from that certificate's AIA `CA Issuers` URL, enabled by
default: only `www.microsoft.com` and `caissuers.microsoft.com` are allowed (redirects included),
results are cached (24 h or until the certificate expires; failures for 5 min), and roots never
come from the message or from AIA. Those URLs are plain `http`, so the control plane needs outbound
HTTP (port 80) to both hosts; Container Apps allows it unless you add an egress firewall.

- Locked-down or offline outbound: pass `azureCaPem` (the intermediates from [azure-ca]); it is
  written to `identity.azureCAFile` and preloaded, so no fetch is needed while it covers the
  signing certificate's issuer.
- Sovereign clouds (Azure operated by 21Vianet) need `identity.azureAIAHosts` set to their AIA
  hosts. The template does not expose it; pass that cloud's intermediates as `azureCaPem` instead.
  (`identity.azureDisableAIA: true` turns fetching off; also not exposed.)

## Networking for runner VMs

The driver gives runner NICs no public IP, so the subnet needs outbound access to reach the
control plane, the CI provider and package mirrors.

- For API versions released after 31 March 2026, **new** VNets get private subnets
  (`defaultOutboundAccess: false`) by default; VMs in them need an explicit outbound method.
  Existing VNets are unchanged, and "you can still configure subnets as nonprivate" [default-outbound].
- Explicit methods: NAT gateway on the subnet (recommended by Microsoft), Standard public IP on the
  NIC, Standard load balancer outbound rules, or firewall/NVA [default-outbound]. All bill per hour
  even when idle, except a per-VM public IP that only exists while the VM exists.

`runnerOutbound=default` (the default) sets `defaultOutboundAccess: true` explicitly on the runner
subnet: $0, no idle cost. Trade-offs per Microsoft: the outbound IP is Microsoft-owned and may
change, no ICMP or fragmented packets, and it relies on implicit platform behaviour
[default-outbound]. None of these matter for an ephemeral runner making HTTPS calls; it does matter
if you need a fixed egress IP (allow lists), in which case use `runnerOutbound=natGateway`
(NAT gateway + Standard static public IP: hourly charge plus per-GB data processed, see
[nat-pricing]; the Standard static IPv4 address is $0.005/hour [retail-prices]). A per-VM Standard
public IP (~$0.005/hour only while the VM runs) would be the cheapest explicit method but requires
a driver change (`internal/cloud/azure` does not create public IPs today).

Every runner is private in the sense of the `private=true` label, so the label needs no extra
configuration on Azure. It also never excludes Azure: the driver cannot see whether the subnet has
egress, so a subnet you bring yourself needs one of the methods above.

The NSG on the subnet has no custom rules; Azure's default rules deny inbound from the Internet.

## Identity and least privilege

One user-assigned identity, `<prefix>-server-id`, is used by the app, the tick job and the KEDA
scale rule. Roles are derived from the calls in `internal/platform/azure` and `internal/cloud/azure`:

| Scope | Role | Why (server call) |
|---|---|---|
| Cosmos DB account | Custom data-plane role: `readMetadata`, `items/create`, `items/read`, `items/replace`, `executeQuery`, `readChangeFeed` | `CreateItem`, `ReadItem`, `ReplaceItem` (If-Match), queries; the SDK needs `readMetadata`, and queries need both `executeQuery` and `readChangeFeed` [cosmos-rbac]. No `delete`/`upsert` (unused). Scoped to the account, which contains only the Spotlane database |
| Queue `spotlane` | Storage Queue Data Message Sender (`c6a89b2d-…`) | `Enqueue` (Put Message) |
| Queue `spotlane` | Storage Queue Data Message Processor (`8a0f0c08-…`) | `Poller.Receive` / `Delete` (Get/Delete Messages) |
| Queue `spotlane` | Storage Queue Data Reader (`19e7f393-…`) | KEDA `azure-queue` reads the approximate message count (Get Queue Metadata); a queue-level assignment covers queue properties and metadata |
| Blob container `spotlane` | Storage Blob Data Contributor (`ba92f5b4-…`) | `Put` / `Get` / `Delete` |
| Blob container `cache` | Storage Blob Data Contributor (`ba92f5b4-…`) | `CacheBucket`, with `objectStorageCache` only. Runner VMs get a user delegation SAS for one blob, no role |
| Storage account | Storage Blob Delegator (`db58b8e5-…`) | Get User Delegation Key for `PresignGet` (needs `generateUserDelegationKey` at account scope) |
| Key Vault | Key Vault Secrets User (`4633458b-…`) | `Secrets.Get` |
| Each writable secret: `auth-2fsession-2dkeys` and the enabled CI provider's, metrics and alert secrets | Custom "Spotlane secret writer": data action `Microsoft.KeyVault/vaults/secrets/setSecret/action` only | `Secrets.Put` (`SetSecret`, which adds a version): session-key rotation, setup wizard and Settings page `POST /api/v1/setup/secrets` |
| Runner resource group | Custom "Spotlane runner operator": `virtualMachines/{read,write,delete,start/action,deallocate/action,instanceView/read}`, `disks/{read,write,delete,beginGetAccess/action}`, `snapshots/{read,write,delete,beginGetAccess/action}`, `networkInterfaces/{read,write,delete,join/action}`, `virtualNetworks/subnets/join/action` | `Launch` (NIC, VM with implicit OS disk), `Terminate` (VM, NIC, disks), `ListManaged` (VM list), stopping and starting standbys of warm pools, sticky disk snapshots (`disks/beginGetAccess/action` is not granted: it only [returns a SAS URI](https://learn.microsoft.com/en-us/azure/role-based-access-control/permissions/compute)) |
| Compute Gallery `<prefix>_images` (`runnerImageBuild=true`) | Reader (`acdd72a7-…`) | VM create with a gallery image id reads the image definition and versions |
| Subscription | Custom "Spotlane compute reader": `Microsoft.Compute/skus/read`, `Microsoft.Compute/locations/operations/read`, `Microsoft.Compute/locations/diskOperations/read`, `Microsoft.Network/locations/operations/read`, `Microsoft.Network/locations/operationResults/read` | Resource SKUs - List is subscription-scoped; long-running-operation status URLs live under `/subscriptions/<id>/providers/<RP>/locations/...` |

Not granted: Resource Graph (`useResourceGraphEviction` is off by default),
`networkSecurityGroups/join/action` (the NSG is on the subnet, not the NIC),
`userAssignedIdentities/assign/action` (runner VMs get no managed identity; they prove identity with
IMDS attested data). The Retail Prices API is anonymous.

**Why secret scope.** `setSecret/action` "sets the value of a secret. If the secret does not
exist, the first version is created", so at vault scope it would let the server overwrite
`token-key`, `internal-key` and `auth-2fadmin-2dtoken` [kv-permissions]. The RBAC guide supports
role assignments on an individual secret ("Secret scope role assignment") but calls them
not recommended except for limited scenarios such as a secret shared between applications
[kv-rbac]; write access to a few named secrets is such a limited scenario, and read access stays
at vault scope as recommended. A role assignment's scope is an existing resource ID, and the
guide only shows assignments to secrets that were already created, so the template never assigns
to a secret that may not exist: with `keyMode=script` the assignments depend on the deployment
script that creates every secret first; with `keyMode=provided` only `auth-2fsession-2dkeys` and the
metrics and alert secrets get the role, and only in a deployment that creates them (incremental mode keeps the assignment
afterwards). CI secrets in `provided` mode are not created by the template, so the wizard cannot
write them; set them with `az keyvault secret set`. The wizard also lists disabled providers'
secret names as writable; writing those fails because the server cannot write them.
The custom role is defined in the control-plane resource group (assignable scope = that group).

Image build identities (`runnerImageBuild=true`):

| Identity | Scope | Role | Why |
|---|---|---|---|
| `<prefix>-image-builder-id` (job) | Compute Gallery `<prefix>_images` | Compute Gallery Artifacts Publisher (`85a2d0d9-…`) [gallery-roles] | Packer creates image versions; the builder lists and deletes old versions |
| `<prefix>-image-builder-id` (job) | Resource group `<prefix>-image-build` | Contributor (`b24988ac-…`) | Packer's ARM deployment of the build VM, NIC, public IP, VNet; capture and cleanup |
| `<prefix>-image-start-id` (deployment script) | Job `<prefix>-image-build` | Custom "Spotlane image build starter": `Microsoft.App/jobs/read`, `Microsoft.App/jobs/start/action` | `az containerapp job start` |

The builder has no subscription-level role, which is why it needs a dedicated, pre-created build
group instead of Packer's temporary one. Anyone who can change or start the image build job can
publish runner images that every CI job then boots; treat job write/start rights like the
right to change runner images.

The bootstrap identity only has Key Vault Secrets Officer on the vault. Note that anyone who can
start the tick job (`Microsoft.App/jobs/start/action`) can run code with the server identity
[aca-jobs]; keep job operator rights to the people who already administer Spotlane.

## Server changes required

Exact changes needed in `spotlane-server` for this installer. Nothing below is implemented by the
installer itself.

### (a) Queue consumer (Storage Queue → KEDA wake-up → server pulls)

Facts: Container Apps evaluates custom (KEDA) rules every 30 s, scales from 0 to 1 when the queue
length is > 0, and scales back to 0 after a 300 s cooldown once the metric is 0 [aca-scale]. This template defines only an HTTP rule and the queue rule (no CPU
rule), so a replica that keeps polling an empty queue does not keep itself alive.
KEDA `azure-queue` with the default `queueLengthStrategy: all` counts visible **and**
invisible messages [keda-queue]; `x-ms-approximate-messages-count` is never lower than the real
count [get-queue-metadata]. Delayed messages (`watch`, 5 min) therefore keep one replica running
until they are consumed; that is intended (the replica is there to process them). Scaled-to-zero
apps incur no usage charges [aca-billing]. Hot standbys of a warm pool poll over HTTP every 5 s, so
the app stays up while a pool has any.

1. `internal/platform/azure`:
   - Add `Raw string` to `Delivery` (the undecoded text) so poison messages can be preserved.
   - New `consumer.go`:
     ```go
     type Handler func(ctx context.Context, m platform.Message) error
     type ConsumerOptions struct {
         Concurrency   int                                   // default 8
         MaxDeliveries int32                                 // default 5
         MinIdle, MaxIdle time.Duration                      // default 1s, 10s
         Permanent     func(error) bool                      // errors that will never succeed
         DeadLetter    func(ctx context.Context, d Delivery, reason string) error
         Log           *slog.Logger
     }
     func (p *Poller) Run(ctx context.Context, h Handler, o ConsumerOptions) error
     ```
   - Loop: `Receive` (batch 32, lease = `ReceiveLease`, default 5 min). Empty batch → sleep with
     exponential backoff `MinIdle`…`MaxIdle` (reset on any message). Per delivery, bounded by
     `Concurrency`:
     - `d.Err != nil` (undecodable) or `d.DequeueCount > MaxDeliveries` → `DeadLetter(d, reason)`
       then `Delete`. Queue Storage has no dead-letter queue; `DequeueCount` from Get Messages is
       the only delivery counter [get-messages].
     - Otherwise call `h` with a context deadline of lease − 30 s (the handler must finish before
       the message becomes visible again; `PlaceBudget` is 20 s plus VM create LROs).
     - `nil` or `Permanent(err)` → `Delete` (log permanent errors at error level).
     - Other errors → leave the message; it reappears after the lease (at-least-once, handlers are
       idempotent, DESIGN.md §1.3). `Delete` returning `platform.ErrNotFound` means the lease
       expired and another replica may have processed it: log at warn, no retry.
   - On `ctx.Done()`: stop receiving, wait for in-flight handlers up to 45 s
     (`terminationGracePeriodSeconds` is 60 in this template), return. Unfinished messages
     reappear after the lease.
   - Optional faster retry: `Poller.Release(ctx, h, after)` via Update Message with a visibility
     timeout. Update Message is a queue write; if added, replace Sender + Processor with Storage
     Queue Data Contributor on the queue.
2. `internal/app/build.go`: in `platform()` case `azure`, keep the `*platazure.Clients`; after
   `core.New`, set `App.Consumer = func(ctx) error { return c.Poller.Run(ctx, svc.HandleMessage, opts) }`
   with `Permanent = errors.Is(err, core.ErrBadRequest) || errors.Is(err, core.ErrUnknownMsg) ||
   errors.Is(err, core.ErrIgnored)` and `DeadLetter` writing
   `deadletter/<insertedAt RFC3339>-<messageID>.json` (`{raw, dequeueCount, reason}`) to
   `Platform.Blobs`. Other platforms leave `Consumer` nil.
3. `cmd/spotlane-server/main.go` (serve path): if `a.Consumer != nil`, start it in a goroutine with
   the signal context and wait for it (bounded) after `srv.Shutdown`.
4. Azure does not use `POST /internal/v1/messages`: messages never cross HTTP, so the per-queue
   "signer hook" open item (DESIGN.md §6) does not apply to Azure. Queue access is authorised by
   RBAC on the queue.

### (b) Tick: in-process `tick` subcommand, not an HTTP call

```
spotlane-server tick [-config /etc/spotlane/server.yaml] [-timeout 50s] [-drain=false]
```

- `main.run`: if `args[0] == "tick"`, parse its own `FlagSet` (`-config` default
  `SPOTLANE_SERVER_CONFIG` or `/etc/spotlane/server.yaml`; `-timeout` default 50s; `-drain` default
  false), `app.LoadConfig`, `app.Build` (same managed identity; no UI), then
  `rep, err := a.Core.Tick(ctx)` under the timeout, print `rep` as one JSON line to stdout, exit 1
  if `err != nil` (the job execution shows Failed; the next minute retries).
- `-drain`: after the tick, run `Consumer` until a `Receive` returns empty or the deadline; a
  safety net if the KEDA rule ever fails to wake the app. Off by default.
- The image's `ENTRYPOINT` must be the `spotlane-server` binary in exec form: the job passes
  `args: ["tick", "-config", "/etc/spotlane/server.yaml", "-timeout", "50s"]`.
- `replicaTimeout` 55 s and `-timeout` 50 s keep executions from overlapping (`* * * * *`, UTC)
  [aca-jobs]; overlapping ticks would still be safe (CAS updates).

Why not "job signs and POSTs `/internal/v1/tick`": the HMAC would need `internal-key` in the job
(possible via a Key Vault reference), but every POST is an HTTP request to the app, so the HTTP rule
starts a replica every minute and the 300 s cooldown never elapses: the app would run 24/7
(≈ 657,000 vCPU-s and 1.3 M GiB-s per month at 0.25 vCPU/0.5 GiB, ≈ $14/month after the free grant
[retail-prices]) instead of scaling to zero. In-process tick needs no HMAC; `internal-key` remains
because `app.Build` requires it.

### Other changes

- Attested-data intermediates: done, see
  [Attested-data intermediates](#attested-data-intermediates).
- Optional cost: let `platform/azure.Secrets.Get` read `SPOTLANE_SECRET_<NAME>` (existing
  `app.SecretEnvName`) before Key Vault. The installer can then map secrets to env vars through
  Container Apps Key Vault references (fetched by the platform, refreshed within 30 minutes)
  [aca-secrets], removing ~4 Key Vault reads per tick and per cold start.

## Cost

Prices: Azure Retail Prices API, `eastus`, USD, retrieved 2026-12-03 [retail-prices]; free grants
from [aca-billing].

| Meter | Price |
|---|---|
| Container Apps vCPU active / idle | $0.000024 / $0.000003 per vCPU-s |
| Container Apps memory active / idle | $0.000003 / $0.000003 per GiB-s |
| Container Apps requests | $0.40 per million |
| Container Apps free grant | 180,000 vCPU-s, 360,000 GiB-s, 2 M requests per subscription per month. Jobs are billed at the active rate from start to completion of each execution; the docs do not say explicitly whether job usage draws from the grant |
| Cosmos DB serverless | $0.25 per million RU; storage $0.25 per GB-month |
| Queue Storage (Standard LRS) | $0.004 per 10,000 operations |
| Blob (Hot LRS) | writes $0.05, reads $0.004 per 10,000 |
| Key Vault (Standard) | $0.03 per 10,000 operations |
| Log Analytics | first 5 GB/month ingestion free, then $2.30/GB |
| Spot `Standard_D2as_v5` | $0.018155/hour (on-demand $0.086) |
| Standard SSD E4 (32 GiB) | $2.40/month |

### Idle (no CI jobs)

| Item | Monthly |
|---|---|
| Server app | $0 (scaled to zero) |
| Tick job: 43,800 executions × ~10 s × 0.25 vCPU / 0.5 GiB ≈ 110,000 vCPU-s, 219,000 GiB-s | $0 if covered by the free grant; $3.28 otherwise |
| Key Vault: ~4 reads per tick ≈ 175,000 ops | $0.53 (≈ $0 with the secret overlay change) |
| Key Vault, auth: admin token re-read at most once a minute and session keys every 5 minutes per awake replica, only while UI/API requests arrive | < $0.01 |
| Cosmos: one cross-partition `ListInstances` per tick, ~3 RU ≈ 130,000 RU | $0.03 |
| KEDA queue metadata polls every 30 s ≈ 87,600 ops | $0.04 |
| Storage/Cosmos capacity, logs (< 0.1 GB) | ≈ $0 |
| Runner network (`runnerOutbound=default`) | $0 |
| **Total** | **≈ $0.60** (≈ $3.90 without free grant); add NAT gateway hours with `natGateway` |

The ~10 s execution time per tick (cold start + config/secret load + tick) is an estimate, not a
measurement.

### Per 1,000 jobs (10-minute jobs on spot `Standard_D2as_v5`, ~2 min boot/teardown)

| Item | Per 1,000 jobs |
|---|---|
| Spot VM: 1,000 × 0.2 h × $0.018155 | $3.63 |
| OS disk E4, prorated hourly: 1,000 × 0.2 h × $2.40/730 h | $0.66 |
| Cosmos: ~200 RU per job (estimate) | $0.05 |
| Queue: ~3 messages × 3 ops + receive polls while awake | $0.05 |
| Key Vault, Blob, requests (webhooks + agent calls ≈ 20 per job) | < $0.05 (requests within the 2 M free grant) |
| Server app, worst case every job isolated: ~630 s awake (place + 5 min `watch` delay + 300 s cooldown) × 0.25 vCPU / 0.5 GiB | $0 – $4.73 (free grant first; concurrent jobs share replicas) |
| **Total** | **≈ $4.40 – $9.20**, dominated by VM time |

Runner egress to the Internet is billed as bandwidth (see
https://azure.microsoft.com/pricing/details/bandwidth/); not included above.

## Upgrade

Redeploy the same template with the new `serverImage` (portal: redeploy from the deployment, or the
CLI command above). A new release also pins a new `runnerImageBuilder`, which starts a runner image
build during the deployment; runners keep using the previous image version until it finishes. Leave secret parameters empty to keep stored values. With `keyMode=script` the
script re-runs and changes nothing that exists; with `keyMode=provided` pass the same keys. For an
image-only change:

```bash
az containerapp update -g <prefix>-control-plane -n <prefix>-server --image <image>
az containerapp job update -g <prefix>-control-plane -n <prefix>-tick --image <image>
```

With `objectStorageCache`, the template owns the storage account's lifecycle policy, and an account has
only one. Rules you added to it yourself are replaced on redeploy: move them elsewhere first, or set
`objectStorageCache=false`.

`activeRevisionsMode` is `Single` (required with non-HTTP scale rules [aca-scale]): the new revision
replaces the old one; in-flight queue messages reappear after their lease and are re-processed
idempotently.

## Several installs in one scope

The default is one runner resource group per install, which keeps them apart. Every runner VM and
network interface carries `spotlane-install`, a hash of the control plane URL. The tick reaps a
machine it has no record of only when that tag is its own, so installs that share a runner resource
group leave each other's machines alone. Limits:

- **Upgrade every install that shares the scope.** A server older than this tag still reaps every
  `spotlane-managed` machine it does not know, whoever launched it.
- **Machines launched before the upgrade** have no install tag. Those in this install's records are
  finished and reaped as usual. The rest may belong to another install, so they are never deleted:
  the tick logs a warning with their IDs and counts them as `unclaimed` in its report. Once no
  install runs an older server and the jobs of that time are over, delete what is still listed:

  ```sh
  az vm list -g RUNNER_GROUP \
    --query '[?tags."spotlane-managed" && !(tags."spotlane-install")].[name,timeCreated]' -o tsv
  ```

- **Changing the control plane URL** changes the tag. Recorded machines are still reaped, but a
  machine whose launch was never recorded counts as another install's (`foreign` in the tick
  report) and stays. Let running jobs finish before the change, then look for leftovers with the
  old tag value. Never give two running installs the same URL.
- **OS and data disks** created with a VM get no tags from the server, so the install is also the
  last part of the resource name (`spotlane-<random>-<install>-osdisk`). Unattached disks and network
  interfaces named `spotlane-<random>-…` without it date from before the upgrade, and the warning
  lists them too.
- The tag separates the machines, not the permissions: the runner operator role of each install
  covers the whole resource group.

## Teardown

```bash
az group delete -n <prefix>-runners --yes          # VMs, NICs, disks, VNet (and NAT)
az group delete -n <prefix>-control-plane --yes
az group delete -n <prefix>-image-build --yes      # runnerImageBuild=true
az group delete -n <prefix>-images --yes           # gallery: delete image versions first if this fails
az keyvault purge -n <keyVaultName>                # soft-deleted for 7 days otherwise; the name stays reserved
az role assignment delete --assignee <serverIdentityPrincipalId> --scope /subscriptions/<id>
az role definition delete --name "Spotlane compute reader (<prefix>-control-plane)"
az role definition list --custom-role-only true --query "[?starts_with(roleName, 'Spotlane secret writer (<prefix>-control-plane')].name" -o tsv \
  | xargs -I{} az role definition delete --name {} --scope /subscriptions/<id>/resourceGroups/<prefix>-control-plane
az role definition delete --name "Spotlane runner operator (<prefix>-control-plane)" --scope /subscriptions/<id>/resourceGroups/<prefix>-runners
az role definition list --custom-role-only true --query "[?starts_with(roleName, 'Spotlane image build starter (<prefix>-control-plane')].name" -o tsv \
  | xargs -I{} az role definition delete --name {} --scope /subscriptions/<id>/resourceGroups/<prefix>-control-plane
```

Delete the runner group first, or make sure no CI jobs are running, so no VM is orphaned. Custom
role definitions and the subscription-level assignment are not removed with the resource groups.

## Validation done

- `bicep build main.bicep` and `bicep lint main.bicep` (Bicep CLI 0.49.2): no errors, no warnings.
  `bicep build-params example.bicepparam`: OK. `azuredeploy.json` is that build's output.
- `bash -n scripts/bootstrap-secrets.sh`: OK.
- Auth: same Bicep CLI 0.49.2 build and lint after adding the `auth` block, OIDC parameters and the
  secret-scope writer role; no errors, no warnings.
- Runner image build: same Bicep CLI 0.49.2 build and lint, `bicep build-params example.bicepparam`
  OK; the release pin rewrite of `runnerImageBuilder` was checked to change one line in each file and
  keep `azuredeploy.json` equal to a build of the pinned `main.bicep`.
- Metrics and alerts: same Bicep CLI 0.49.2 build and lint, no errors, no warnings.
  `deploy/scripts/azure_test.go` evaluates `azuredeploy.json` for each feature and each rejected
  input and runs `bootstrap-secrets.sh` against a fake `az`; `bicep snapshot` with every feature on,
  with none and with an invalid endpoint gave the same results.
- Not deployed, no what-if (no Azure credentials used).

## Open points

- Container Apps does not document which KEDA version it runs; `queueLengthStrategy: visibleonly`
  (count only visible messages, so delayed `watch` messages would not keep a replica up) is not used.
- The exact data action for Get Queue Metadata under Entra auth is not listed in the REST reference;
  Storage Queue Data Reader at queue scope is the documented read role and covers queue properties.
- The subscription custom role includes async-operation read actions by inference from the
  long-running-operation URLs; if launches fail with `AuthorizationFailed`, the documented fallback
  is built-in Virtual Machine Contributor + Network Contributor on the runner group.
- The control-plane URL is derived as `https://<app>.<environment defaultDomain>`; override with
  `controlPlaneUrl` for a custom domain.
- One runner region per deployment.
- Runner image build, not verified in a live subscription: the exact actions in Compute Gallery
  Artifacts Publisher used by Packer's gallery capture and by version deletion, Packer needing
  nothing outside the build group (marketplace image reads are not scoped), and RBAC propagation
  before the first execution (the start script retries for 5 minutes; Packer itself does not).
- The `fail()` guards for "no runner image" and for metrics and alerts rely on ARM evaluating only the chosen `if` branch.

## Sources

- [aca-scale] https://learn.microsoft.com/azure/container-apps/scale-app
- [aca-billing] https://learn.microsoft.com/azure/container-apps/billing
- [aca-jobs] https://learn.microsoft.com/azure/container-apps/jobs
- [gallery-roles] https://learn.microsoft.com/azure/role-based-access-control/built-in-roles/compute (Compute Gallery Artifacts Publisher)
- [packer-azure] https://developer.hashicorp.com/packer/integrations/hashicorp/azure/latest/components/builder/arm
- [aca-secrets] https://learn.microsoft.com/azure/container-apps/manage-secrets
- [aca-identity] https://learn.microsoft.com/azure/container-apps/managed-identity
- [keda-queue] https://keda.sh/docs/latest/scalers/azure-storage-queue/
- [get-queue-metadata] https://learn.microsoft.com/rest/api/storageservices/get-queue-metadata
- [get-messages] https://learn.microsoft.com/rest/api/storageservices/get-messages
- [cosmos-rbac] https://learn.microsoft.com/azure/cosmos-db/reference-data-plane-security
- [storage-roles] https://learn.microsoft.com/azure/role-based-access-control/built-in-roles/storage
- [security-roles] https://learn.microsoft.com/azure/role-based-access-control/built-in-roles/security
- [compute-perms] https://learn.microsoft.com/azure/role-based-access-control/permissions/compute
- [network-perms] https://learn.microsoft.com/azure/role-based-access-control/permissions/networking
- [shared-key] https://learn.microsoft.com/azure/storage/common/shared-key-authorization-prevent
- [default-outbound] https://learn.microsoft.com/azure/virtual-network/ip-services/default-outbound-access
- [bicep-functions-string] https://learn.microsoft.com/azure/azure-resource-manager/bicep/bicep-functions-string#newguid
- [guid-newguid] https://learn.microsoft.com/dotnet/api/system.guid.newguid
- [deployment-script] https://learn.microsoft.com/azure/azure-resource-manager/bicep/deployment-script-bicep
- [deploy-button] https://learn.microsoft.com/azure/azure-resource-manager/templates/deploy-to-azure-button
- Container Apps networking: https://learn.microsoft.com/azure/container-apps/networking
- Outbound SMTP: https://learn.microsoft.com/troubleshoot/azure/virtual-network/troubleshoot-outbound-smtp-connectivity
- [kv-rbac] https://learn.microsoft.com/azure/key-vault/general/rbac-guide (secret scope role assignment, scope recommendation)
- [kv-permissions] https://learn.microsoft.com/azure/role-based-access-control/permissions/security (`Microsoft.KeyVault/vaults/secrets/setSecret/action`, `getSecret/action`)
- [kv-set-secret] https://learn.microsoft.com/rest/api/keyvault/secrets/set-secret/set-secret ("If the named secret already exists, Azure Key Vault creates a new version")
- [role-definitions] https://learn.microsoft.com/azure/templates/microsoft.authorization/roledefinitions (custom role `dataActions`, `assignableScopes`)
- [role-assignment-scope] https://learn.microsoft.com/azure/role-based-access-control/role-assignments-template (resource-level `scope`)
- [azure-ca] https://learn.microsoft.com/azure/security/fundamentals/azure-ca-details
- [retail-prices] https://learn.microsoft.com/rest/api/cost-management/retail-prices/azure-retail-prices (queried `https://prices.azure.com/api/retail/prices`)
- [nat-pricing] https://azure.microsoft.com/pricing/details/azure-nat-gateway/
- Pricing pages: https://azure.microsoft.com/pricing/details/container-apps/ ,
  https://azure.microsoft.com/pricing/details/cosmos-db/serverless/ ,
  https://azure.microsoft.com/pricing/details/key-vault/ ,
  https://azure.microsoft.com/pricing/details/storage/queues/
