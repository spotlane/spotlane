targetScope = 'subscription'

@description('Region for the control plane (Container Apps, Cosmos DB, Storage, Key Vault).')
param location string = deployment().location

@description('Region runner VMs are launched in. Must match the runner VNet created here.')
param runnerLocation string = location

@minLength(3)
@maxLength(11)
@description('Short lowercase prefix for resource names.')
param prefix string = 'spotlane'

@description('Resource group for the control plane.')
param controlPlaneResourceGroupName string = '${prefix}-control-plane'

@description('Resource group runner VMs, NICs and disks are created in.')
param runnerResourceGroupName string = '${prefix}-runners'

@description('spotlane-server container image, e.g. registry.example.com/spotlane/spotlane-server:1.2.3 (pin a digest in production).')
param serverImage string

@description('Registry login server for a private image. Empty for anonymous pulls.')
param registryServer string = ''

@description('Registry username (with registryPassword). Ignored when registryServer is empty.')
param registryUsername string = ''

@secure()
@description('Registry password or token. Ignored when registryServer is empty.')
param registryPassword string = ''

@description('Public origin of the control plane (https://host, no path, no trailing slash). Empty = the Container App default FQDN.')
param controlPlaneUrl string = ''

@description('OpenID Connect issuer URL for web sign-in, exactly as the provider\'s discovery document states it. Empty = admin token only.')
param oidcIssuer string = ''

@description('OIDC client id. Required with oidcIssuer.')
param oidcClientId string = ''

@description('true: confidential client, the server reads auth/oidc-client-secret. false: public client (PKCE only).')
param oidcConfidentialClient bool = false

@secure()
@description('OIDC client secret (confidential clients). Empty keeps the stored value (placeholder on first deploy with keyMode=script).')
param oidcClientSecret string = ''

@description('Email addresses allowed to sign in with OIDC.')
param oidcAllowedEmails array = []

@description('Email domains allowed to sign in with OIDC (exact match).')
param oidcAllowedDomains array = []

@description('Values of the groups claim allowed to sign in with OIDC.')
param oidcAllowedGroups array = []

@description('Default org id used by the scheduler (scheduler.defaultOrg).')
param defaultOrg string = 'default'

@description('GitHub App id. 0 disables GitHub.')
param githubAppId int = 0

@description('GitHub App client id (optional).')
param githubClientId string = ''

@description('GitLab base URL, e.g. https://gitlab.example.com. Empty disables GitLab.')
param gitlabBaseUrl string = ''

@description('Enable Buildkite.')
param buildkiteEnabled bool = false

@secure()
@description('GitHub App private key PEM. Empty keeps the stored value (placeholder on first deploy).')
param githubPrivateKey string = ''

@secure()
@description('GitHub webhook secret. Empty keeps the stored value.')
param githubWebhookSecret string = ''

@secure()
@description('GitLab API token. Empty keeps the stored value.')
param gitlabApiToken string = ''

@secure()
@description('GitLab webhook secret or signing token (whsec_...). Empty keeps the stored value.')
param gitlabWebhookSecret string = ''

@secure()
@description('Buildkite webhook token. Empty keeps the stored value.')
param buildkiteWebhookSecret string = ''

@secure()
@description('Buildkite agent token. Empty keeps the stored value.')
param buildkiteAgentToken string = ''

@secure()
@description('Optional Buildkite REST API token: read_build_logs to read job logs for failure triage, read_builds and write_builds to rerun jobs whose machine was lost. Empty keeps the stored value.')
param buildkiteApiToken string = ''

@description('OTLP/HTTP endpoint that receives metrics (base URL, no credentials, query or fragment). Empty sends no metrics.')
param otlpEndpoint string = ''

@allowed([
  'cumulative'
  'delta'
])
@description('Metric temporality the OTLP receiver expects.')
param otlpTemporality string = 'cumulative'

@description('true: the server reads telemetry/otlp-headers for the receiver\'s authentication headers. Needs an https otlpEndpoint.')
param otlpHeadersEnabled bool = false

@secure()
@description('Authentication headers of the OTLP receiver (with otlpHeadersEnabled). Empty keeps the stored value (placeholder on first deploy with keyMode=script).')
param otlpHeaders string = ''

@description('Extra resource attributes on every metric, with string values, e.g. {"deployment.environment.name": "prod"}. Needs otlpEndpoint.')
param otlpResourceAttributes object = {}

@description('Send alerts to a Slack incoming webhook.')
param alertsSlackEnabled bool = false

@secure()
@description('Slack incoming webhook URL (with alertsSlackEnabled). Empty keeps the stored value.')
param alertsSlackWebhookUrl string = ''

@description('https URL that receives alerts as signed POST requests. Stored in plain text in server.yaml, so keep tokens out of it. Empty disables it.')
param alertsWebhookUrl string = ''

@secure()
@description('Key that signs alert webhook requests (with alertsWebhookUrl). Empty keeps the stored value.')
param alertsWebhookSigningSecret string = ''

@description('SMTP host name for alert email, without scheme or port. Empty sends no email.')
param alertsEmailHost string = ''

@minValue(1)
@maxValue(65535)
@description('SMTP port. Azure does not support outbound port 25 from Container Apps.')
param alertsEmailPort int = 587

@description('Sender address, such as ci@example.com or Spotlane <ci@example.com>. Required with alertsEmailHost.')
param alertsEmailFrom string = ''

@description('Recipient addresses, one per entry. At least one with alertsEmailHost.')
param alertsEmailTo array = []

@description('SMTP user name. Empty sends without authentication.')
param alertsEmailUsername string = ''

@secure()
@description('SMTP password (with alertsEmailUsername). Empty keeps the stored value.')
param alertsSmtpPassword string = ''

@allowed([
  'script'
  'provided'
])
@description('script: a deployment script creates token-key and internal-key from /dev/urandom only if absent. provided: pass tokenKey and internalKey.')
param keyMode string = 'script'

@secure()
@description('keyMode=provided only: token-key, at least 32 bytes (e.g. openssl rand -base64 48).')
param tokenKey string = ''

@secure()
@description('keyMode=provided only: internal-key, at least 32 bytes.')
param internalKey string = ''

@secure()
@description('keyMode=provided only: admin token, 32 to 512 characters (e.g. openssl rand -base64 48). Empty keeps the stored value; required on the first deployment.')
param adminToken string = ''

@secure()
@description('keyMode=provided only: session key, base64 of at least 32 bytes (e.g. openssl rand -base64 48). Empty keeps the stored value; required on the first deployment.')
param sessionKey string = ''

@description('Changes on every deployment so the key/placeholder script re-runs (it is idempotent).')
param scriptRunTag string = utcNow()

@description('Object id of a user or group granted Key Vault Secrets Officer to set CI secrets. Empty = none.')
param adminPrincipalId string = ''

@allowed([
  'User'
  'Group'
  'ServicePrincipal'
])
param adminPrincipalType string = 'User'

@description('SSH public key for the runner admin account (password auth is disabled; runners have no inbound access).')
param runnerSshPublicKey string

@description('Runner image reference for x64 jobs (Publisher:Offer:Sku:Version or a gallery image id). Must contain /usr/local/bin/spotlane. Empty with runnerImageBuild = the built gallery image.')
param runnerImageX64 string = ''

@description('Runner image reference for arm64 jobs. Empty with runnerImageBuild = the built gallery image.')
param runnerImageArm64 string = ''

@description('spotlane-image-builder container image that builds the runner images, e.g. ghcr.io/spotlane/spotlane-image-builder@sha256:<digest>.')
param runnerImageBuilder string

@description('Build runner images in this subscription (Compute Gallery + scheduled Container Apps job). false: set runnerImageX64 and/or runnerImageArm64.')
param runnerImageBuild bool = true

@description('Start the image build job during deployment when runnerImageBuilder or the image list changes (deployment script, needs Microsoft.ContainerInstance). false: start it manually.')
param runnerImageBuildOnDeploy bool = true

@description('Cron expression (UTC) for the scheduled rebuild.')
param runnerImageBuildSchedule string = '0 3 * * 0'

@minValue(1)
@maxValue(20)
@description('Gallery image versions kept per image; older ones are deleted after each build.')
param runnerImageKeep int = 3

@minLength(1)
@allowed([
  'ubuntu24-full-x64'
  'ubuntu24-full-arm64'
  'ubuntu24-gpu-x64'
  'windows25-full-x64'
])
@description('Runner images to build. ubuntu24-gpu-x64 (needs NCASv3_T4 quota) and windows25-full-x64 cost more to build and are opt-in.')
param runnerImageBuildImages array = [
  'ubuntu24-full-x64'
  'ubuntu24-full-arm64'
]

@description('Resource group of the Compute Gallery with the built runner images.')
param runnerImageResourceGroupName string = '${prefix}-images'

@description('Resource group the image builder creates its temporary build VMs in. Use it for nothing else: the builder is Contributor on it.')
param runnerImageBuildResourceGroupName string = '${prefix}-image-build'

@allowed([
  'StandardSSD_LRS'
  'Standard_LRS'
  'Premium_LRS'
])
param runnerOsDiskType string = 'StandardSSD_LRS'

@allowed([
  'default'
  'natGateway'
])
@description('default: subnet keeps default outbound access ($0, implicit, Microsoft-owned IP). natGateway: explicit NAT gateway (hourly + per-GB charges).')
param runnerOutbound string = 'default'

param runnerVnetAddressPrefix string = '10.80.0.0/16'

param runnerSubnetAddressPrefix string = '10.80.0.0/20'

@description('PEM bundle of the Azure intermediate CAs used to verify IMDS attested data (identity.azureCAFile). Empty = not configured.')
param azureCaPem string = ''

@minValue(1)
@maxValue(30)
param maxReplicas int = 5

@description('Messages per replica for the azure-queue scale rule.')
param queueLengthPerReplica int = 20

@description('Deploy the per-minute tick job. Requires a server image that implements `spotlane-server tick` (see README).')
param enableTickJob bool = true

@description('Send container logs to a Log Analytics workspace.')
param enableLogs bool = true

@description('Create the blob container used by GitHub Actions jobs with the label extras=s3-cache. It costs nothing until a job uses it. Ignored without githubAppId.')
param objectStorageCache bool = true

@description('Days before a cache entry expires, counted from when it was saved.')
@minValue(1)
@maxValue(365)
param cacheRetentionDays int = 10

var suffix = take(uniqueString(subscription().id, controlPlaneResourceGroupName), 8)

var galleryName = '${replace(prefix, '-', '_')}_images'
var imageBuildJobName = '${prefix}-image-build'
var builtImages = runnerImageBuild ? runnerImageBuildImages : []
var galleryImageIds = toObject(
  builtImages,
  img => img,
  img =>
    '${subscription().id}/resourceGroups/${runnerImageResourceGroupName}/providers/Microsoft.Compute/galleries/${galleryName}/images/${img}'
)
var optInImages = toObject(
  filter(builtImages, img => img == 'ubuntu24-gpu-x64' || img == 'windows25-full-x64'),
  img => img,
  img => {
    azure: galleryImageIds[img]
  }
)
var runnerImageX64Ref = empty(runnerImageX64) ? (galleryImageIds[?'ubuntu24-full-x64'] ?? '') : runnerImageX64
var runnerImageArm64Ref = empty(runnerImageArm64) ? (galleryImageIds[?'ubuntu24-full-arm64'] ?? '') : runnerImageArm64
var runnerImageRefs = empty(runnerImageX64Ref) && empty(runnerImageArm64Ref)
  ? fail('No runner image: set runnerImageX64 and/or runnerImageArm64, or set runnerImageBuild=true.')
  : {
      x64: runnerImageX64Ref
      arm64: runnerImageArm64Ref
    }

var digits = '0123456789'
var hexDigits = '${digits}abcdefABCDEF'
var domainCharacters = '${digits}abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ-.'
var monitoringUrls = map([otlpEndpoint, alertsWebhookUrl], u => {
  url: u
  authority: split(split(split('${u}//', '//')[1], '/')[0], '?')[0]
})
var malformedUrls = map(
  filter(
    monitoringUrls,
    u =>
      empty(split(u.authority, ':')[0]) || length(split(u.authority, ':')) > 2 || !empty(filter(
        range(0, length(split(u.authority, ':')[0])),
        i => !contains('${domainCharacters}_', substring(u.authority, i, 1))
      )) || (contains(u.authority, ':') && (endsWith(u.authority, ':') || length(last(split(u.authority, ':'))) > 5 || !empty(filter(
        range(0, length(last(split(u.authority, ':')))),
        i => !contains(digits, substring(last(split(u.authority, ':')), i, 1))
      )))) || !empty(filter(
        skip(split(u.url, '%'), 1),
        e => !contains(hexDigits, substring('${e}zz', 0, 1)) || !contains(hexDigits, substring('${e}zz', 1, 1))
      )) || !empty(filter(['#', ' ', '\t', '\n', '\r'], c => contains(u.url, c)))
  ),
  u => u.url
)

var otlpIsHttps = startsWith(otlpEndpoint, 'https://')
var otlpEndpointValid = (otlpIsHttps || startsWith(otlpEndpoint, 'http://')) && !contains(malformedUrls, otlpEndpoint) && !contains(otlpEndpoint, '?')
var otlpNestedAttributes = filter(
  objectKeys(otlpResourceAttributes),
  k => startsWith(string([otlpResourceAttributes[k]]), '[{') || startsWith(string([otlpResourceAttributes[k]]), '[[')
)
var telemetryError = empty(otlpEndpoint)
  ? (otlpHeadersEnabled || !empty(otlpResourceAttributes) ? 'otlpHeadersEnabled and otlpResourceAttributes need otlpEndpoint.' : '')
  : !otlpEndpointValid
      ? 'otlpEndpoint must be an http or https URL with a host name and an optional numeric port, without credentials, query, fragment or invalid percent escapes.'
      : otlpHeadersEnabled && !otlpIsHttps
          ? 'otlpHeadersEnabled needs an https otlpEndpoint.'
          : !empty(filter(objectKeys(otlpResourceAttributes), k => empty(trim(k))))
              ? 'otlpResourceAttributes must not have an empty key.'
              : !empty(otlpNestedAttributes)
                  ? 'otlpResourceAttributes values must be strings, not objects or arrays.'
                  : ''
var telemetryConfig = !empty(telemetryError)
  ? fail(telemetryError)
  : empty(otlpEndpoint)
      ? {}
      : {
          telemetry: {
            otlp: union(
              {
                endpoint: otlpEndpoint
                temporality: otlpTemporality
              },
              otlpHeadersEnabled ? { headersSecret: 'telemetry/otlp-headers' } : {},
              empty(otlpResourceAttributes) ? {} : { resourceAttributes: otlpResourceAttributes }
            )
          }
        }

var alertsWebhookValid = startsWith(alertsWebhookUrl, 'https://') && !contains(malformedUrls, alertsWebhookUrl)
var alertsEmailHostValid = !contains(alertsEmailHost, ':') && !contains(alertsEmailHost, '/') && !contains(alertsEmailHost, ' ')
var alertsEmailAddresses = map(concat([alertsEmailFrom], alertsEmailTo), a => {
  name: contains(a, ' <') ? split(a, ' <')[0] : 'none'
  local: split(contains(a, ' <') ? join(skip(split(a, ' <'), 1), ' <') : a, '@')[0]
  domain: join(skip(split(contains(a, ' <') ? join(skip(split(a, ' <'), 1), ' <') : '${a}>', '@'), 1), '@')
})
var alertsEmailBadAddresses = filter(
  alertsEmailAddresses,
  a =>
    contains('.${a.local}.', '..') || contains('.${replace(a.domain, '>', '.')}', '..') || !endsWith(a.domain, '>') || contains(
      ' ${a.name} ',
      '  '
    ) || !empty(filter(
      range(0, length(a.name)),
      i => !contains('${replace(domainCharacters, '.', '')}_ ', substring(a.name, i, 1))
    )) || !empty(filter(
      range(0, length(a.local)),
      i => !contains('${domainCharacters}_%+\'', substring(a.local, i, 1))
    )) || !empty(filter(
      range(0, length(a.domain)),
      i => !contains(i == length(a.domain) - 1 ? '>' : domainCharacters, substring(a.domain, i, 1))
    ))
)
var alertsError = !empty(alertsWebhookUrl) && !alertsWebhookValid
  ? 'alertsWebhookUrl must be an https URL with a host name and an optional numeric port, without credentials, fragment or invalid percent escapes.'
  : empty(alertsEmailHost)
      ? (!empty(alertsEmailFrom) || !empty(alertsEmailTo) || !empty(alertsEmailUsername)
          ? 'alertsEmailFrom, alertsEmailTo and alertsEmailUsername need alertsEmailHost.'
          : '')
      : !alertsEmailHostValid
          ? 'alertsEmailHost must be a host name without scheme or port.'
          : empty(alertsEmailTo)
              ? 'alertsEmailTo needs at least one address.'
              : !empty(alertsEmailBadAddresses)
                  ? 'alertsEmailFrom and each entry of alertsEmailTo must be one address such as ci@example.com or Spotlane <ci@example.com>.'
                  : ''
var alertsDestinations = union(
  alertsSlackEnabled ? { slack: { urlSecret: 'alerts/slack-webhook-url' } } : {},
  empty(alertsWebhookUrl)
    ? {}
    : { webhook: { url: alertsWebhookUrl, signingSecret: 'alerts/webhook-signing-secret' } },
  empty(alertsEmailHost)
    ? {}
    : {
        email: union(
          {
            host: alertsEmailHost
            port: alertsEmailPort
            from: alertsEmailFrom
            to: alertsEmailTo
          },
          empty(alertsEmailUsername) ? {} : { username: alertsEmailUsername, passwordSecret: 'alerts/smtp-password' }
        )
      }
)
var alertsConfig = !empty(alertsError)
  ? fail(alertsError)
  : empty(alertsDestinations) ? {} : { alerts: alertsDestinations }

resource cpRg 'Microsoft.Resources/resourceGroups@2024-03-01' = {
  name: controlPlaneResourceGroupName
  location: location
}

resource runnerRg 'Microsoft.Resources/resourceGroups@2024-03-01' = {
  name: runnerResourceGroupName
  location: runnerLocation
}

resource imagesRg 'Microsoft.Resources/resourceGroups@2024-03-01' = if (runnerImageBuild) {
  name: runnerImageResourceGroupName
  location: runnerLocation
}

resource imageBuildRg 'Microsoft.Resources/resourceGroups@2024-03-01' = if (runnerImageBuild) {
  name: runnerImageBuildResourceGroupName
  location: runnerLocation
}

resource computeReaderRole 'Microsoft.Authorization/roleDefinitions@2022-04-01' = {
  name: guid(subscription().id, 'spotlane-compute-reader', controlPlaneResourceGroupName)
  properties: {
    roleName: 'Spotlane compute reader (${controlPlaneResourceGroupName})'
    description: 'Lists VM SKUs and polls Compute/Network async operations for Spotlane.'
    type: 'CustomRole'
    assignableScopes: [
      subscription().id
    ]
    permissions: [
      {
        actions: [
          'Microsoft.Compute/skus/read'
          'Microsoft.Compute/locations/operations/read'
          'Microsoft.Compute/locations/diskOperations/read'
          'Microsoft.Network/locations/operations/read'
          'Microsoft.Network/locations/operationResults/read'
        ]
        notActions: []
        dataActions: []
        notDataActions: []
      }
    ]
  }
}

module runners 'modules/runners.bicep' = {
  name: 'spotlane-runners'
  scope: runnerRg
  params: {
    location: runnerLocation
    prefix: prefix
    outbound: runnerOutbound
    vnetAddressPrefix: runnerVnetAddressPrefix
    subnetAddressPrefix: runnerSubnetAddressPrefix
  }
}

module controlPlane 'modules/controlplane.bicep' = {
  name: 'spotlane-control-plane'
  scope: cpRg
  params: {
    location: location
    prefix: prefix
    suffix: suffix
    serverImage: serverImage
    registryServer: registryServer
    registryUsername: registryUsername
    registryPassword: registryPassword
    controlPlaneUrl: controlPlaneUrl
    oidcIssuer: oidcIssuer
    oidcClientId: oidcClientId
    oidcConfidentialClient: oidcConfidentialClient
    oidcClientSecret: oidcClientSecret
    oidcAllowedEmails: oidcAllowedEmails
    oidcAllowedDomains: oidcAllowedDomains
    oidcAllowedGroups: oidcAllowedGroups
    defaultOrg: defaultOrg
    githubAppId: githubAppId
    githubClientId: githubClientId
    gitlabBaseUrl: gitlabBaseUrl
    buildkiteEnabled: buildkiteEnabled
    githubPrivateKey: githubPrivateKey
    githubWebhookSecret: githubWebhookSecret
    gitlabApiToken: gitlabApiToken
    gitlabWebhookSecret: gitlabWebhookSecret
    buildkiteWebhookSecret: buildkiteWebhookSecret
    buildkiteAgentToken: buildkiteAgentToken
    buildkiteApiToken: buildkiteApiToken
    monitoringConfig: union(telemetryConfig, alertsConfig)
    otlpHeaders: otlpHeaders
    alertsSlackWebhookUrl: alertsSlackWebhookUrl
    alertsWebhookSigningSecret: alertsWebhookSigningSecret
    alertsSmtpPassword: alertsSmtpPassword
    keyMode: keyMode
    tokenKey: tokenKey
    internalKey: internalKey
    adminToken: adminToken
    sessionKey: sessionKey
    scriptRunTag: scriptRunTag
    adminPrincipalId: adminPrincipalId
    adminPrincipalType: adminPrincipalType
    runnerLocation: runnerLocation
    runnerResourceGroupName: runnerRg.name
    runnerSubnetId: runners.outputs.subnetId
    runnerSshPublicKey: runnerSshPublicKey
    runnerImageX64: runnerImageRefs.x64
    runnerImageArm64: runnerImageRefs.arm64
    runnerExtraImages: optInImages
    runnerOsDiskType: runnerOsDiskType
    azureCaPem: azureCaPem
    maxReplicas: maxReplicas
    queueLengthPerReplica: queueLengthPerReplica
    enableTickJob: enableTickJob
    enableLogs: enableLogs
    objectStorageCache: objectStorageCache
    cacheRetentionDays: cacheRetentionDays
  }
}

module runnerRbac 'modules/runner-rbac.bicep' = {
  name: 'spotlane-runner-rbac'
  scope: runnerRg
  params: {
    principalId: controlPlane.outputs.serverPrincipalId
    roleNameSuffix: controlPlaneResourceGroupName
  }
}

module images 'modules/images.bicep' = if (runnerImageBuild) {
  name: 'spotlane-images'
  scope: imagesRg
  params: {
    location: runnerLocation
    prefix: prefix
    galleryName: galleryName
    images: builtImages
    serverPrincipalId: controlPlane.outputs.serverPrincipalId
  }
}

module imageBuildRbac 'modules/image-build-rbac.bicep' = if (runnerImageBuild) {
  name: 'spotlane-image-build-rbac'
  scope: imageBuildRg
  params: {
    principalId: images!.outputs.builderPrincipalId
  }
}

module imageBuilder 'modules/image-builder.bicep' = if (runnerImageBuild) {
  name: 'spotlane-image-builder'
  scope: cpRg
  params: {
    location: location
    prefix: prefix
    suffix: suffix
    jobName: imageBuildJobName
    environmentId: controlPlane.outputs.environmentId
    builderImage: runnerImageBuilder
    builderIdentityId: images!.outputs.builderIdentityId
    builderClientId: images!.outputs.builderClientId
    images: builtImages
    keep: runnerImageKeep
    schedule: runnerImageBuildSchedule
    buildLocation: runnerLocation
    buildResourceGroupName: imageBuildRg.name
    galleryResourceGroupName: imagesRg.name
    galleryName: images!.outputs.galleryName
    startOnDeploy: runnerImageBuildOnDeploy
  }
  dependsOn: [
    imageBuildRbac
  ]
}

resource computeReaderAssignment 'Microsoft.Authorization/roleAssignments@2022-04-01' = {
  name: guid(subscription().id, computeReaderRole.id, controlPlaneResourceGroupName)
  properties: {
    roleDefinitionId: computeReaderRole.id
    principalId: controlPlane.outputs.serverPrincipalId
    principalType: 'ServicePrincipal'
  }
}

output controlPlaneUrl string = controlPlane.outputs.controlPlaneUrl
output githubWebhookUrl string = '${controlPlane.outputs.controlPlaneUrl}/webhooks/github'
output keyVaultName string = controlPlane.outputs.keyVaultName
output adminTokenSecretName string = controlPlane.outputs.adminTokenSecretName
output oidcRedirectUri string = controlPlane.outputs.oidcRedirectUri
output containerAppName string = controlPlane.outputs.containerAppName
output controlPlaneResourceGroup string = cpRg.name
output runnerResourceGroup string = runnerRg.name
output serverIdentityPrincipalId string = controlPlane.outputs.serverPrincipalId
output runnerImageBuildJobName string = runnerImageBuild ? imageBuilder!.outputs.jobName : ''
output runnerImageBuildCommand string = runnerImageBuild ? 'az containerapp job start -n ${imageBuildJobName} -g ${cpRg.name}' : ''
output runnerImageGalleryImageIds object = galleryImageIds
output runnerImageResourceGroup string = runnerImageBuild ? runnerImageResourceGroupName : ''
