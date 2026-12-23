param location string
@minLength(3)
param prefix string
param suffix string
param serverImage string
param registryServer string
param registryUsername string
@secure()
param registryPassword string
param controlPlaneUrl string
param oidcIssuer string
param oidcClientId string
param oidcConfidentialClient bool
@secure()
param oidcClientSecret string
param oidcAllowedEmails array
param oidcAllowedDomains array
param oidcAllowedGroups array
param defaultOrg string
param githubAppId int
param githubClientId string
param gitlabBaseUrl string
param buildkiteEnabled bool
@secure()
param githubPrivateKey string
@secure()
param githubWebhookSecret string
@secure()
param gitlabApiToken string
@secure()
param gitlabWebhookSecret string
@secure()
param buildkiteWebhookSecret string
@secure()
param buildkiteAgentToken string
@secure()
param buildkiteApiToken string
param monitoringConfig object
@secure()
param otlpHeaders string
@secure()
param alertsSlackWebhookUrl string
@secure()
param alertsWebhookSigningSecret string
@secure()
param alertsSmtpPassword string
param keyMode string
@secure()
param tokenKey string
@secure()
param internalKey string
@secure()
param adminToken string
@secure()
param sessionKey string
param scriptRunTag string
param adminPrincipalId string
param adminPrincipalType string
param runnerLocation string
param runnerResourceGroupName string
param runnerSubnetId string
param runnerSshPublicKey string
param runnerImageX64 string
param runnerImageArm64 string
param runnerExtraImages object
param runnerOsDiskType string
param azureCaPem string
param maxReplicas int
param queueLengthPerReplica int
param enableTickJob bool
param enableLogs bool
param objectStorageCache bool
param cacheRetentionDays int

var names = {
  serverIdentity: '${prefix}-server-id'
  bootstrapIdentity: '${prefix}-bootstrap-id'
  logs: '${prefix}-logs-${suffix}'
  environment: '${prefix}-env'
  app: '${prefix}-server'
  tickJob: '${prefix}-tick'
  cosmos: '${prefix}-db-${suffix}'
  storage: 'st${uniqueString(resourceGroup().id, prefix)}'
  keyVault: take('${prefix}-kv-${suffix}', 24)
  database: 'spotlane'
  queue: 'spotlane'
  blobContainer: 'spotlane'
  cacheContainer: 'cache'
}

var roles = {
  keyVaultSecretsUser: '4633458b-17de-408a-b874-0445c86b69e6'
  keyVaultSecretsOfficer: 'b86a8fe4-44ce-4948-aee5-eccb2c155cd7'
  queueMessageSender: 'c6a89b2d-59bc-44d0-9896-0f6e12d7b80a'
  queueMessageProcessor: '8a0f0c08-91a1-4084-bc3d-661d67233fed'
  queueDataReader: '19e7f393-937e-4f77-808e-94535e297925'
  blobDataContributor: 'ba92f5b4-2d11-453d-a403-e96b0029c9fe'
  blobDelegator: 'db58b8e5-c6ad-4a2a-8342-4190687cbf4a'
}

var githubEnabled = githubAppId > 0
var cacheEnabled = githubEnabled && objectStorageCache
var gitlabEnabled = !empty(gitlabBaseUrl)
var oidcEnabled = !empty(oidcIssuer)
var hasOidcClientSecret = oidcEnabled && oidcConfidentialClient
var otlpHeadersEnabled = monitoringConfig.?telemetry.otlp.?headersSecret != null
var alertsSlackEnabled = monitoringConfig.?alerts.?slack != null
var alertsWebhookEnabled = monitoringConfig.?alerts.?webhook != null
var alertsSmtpAuthEnabled = monitoringConfig.?alerts.?email.?passwordSecret != null

var secretNames = {
  adminToken: 'auth-2fadmin-2dtoken'
  sessionKeys: 'auth-2fsession-2dkeys'
  oidcClientSecret: 'auth-2foidc-2dclient-2dsecret'
}

var ciSecretNames = concat(
  githubEnabled ? ['github-2fprivate-2dkey', 'github-2fwebhook-2dsecret'] : [],
  gitlabEnabled ? ['gitlab-2fapi-2dtoken', 'gitlab-2fwebhook-2dsecret'] : [],
  buildkiteEnabled ? ['buildkite-2fwebhook-2dsecret', 'buildkite-2fagent-2dtoken', 'buildkite-2fapi-2dtoken'] : []
)

var monitoringSecretNames = concat(
  otlpHeadersEnabled ? ['telemetry-2fotlp-2dheaders'] : [],
  alertsSlackEnabled ? ['alerts-2fslack-2dwebhook-2durl'] : [],
  alertsWebhookEnabled ? ['alerts-2fwebhook-2dsigning-2dsecret'] : [],
  alertsSmtpAuthEnabled ? ['alerts-2fsmtp-2dpassword'] : []
)
var providedMonitoringSecretNames = concat(
  otlpHeadersEnabled && !empty(otlpHeaders) ? ['telemetry-2fotlp-2dheaders'] : [],
  alertsSlackEnabled && !empty(alertsSlackWebhookUrl) ? ['alerts-2fslack-2dwebhook-2durl'] : [],
  alertsWebhookEnabled && !empty(alertsWebhookSigningSecret) ? ['alerts-2fwebhook-2dsigning-2dsecret'] : [],
  alertsSmtpAuthEnabled && !empty(alertsSmtpPassword) ? ['alerts-2fsmtp-2dpassword'] : []
)

var writableSecretNames = keyMode == 'script'
  ? concat([secretNames.sessionKeys], ciSecretNames, monitoringSecretNames)
  : concat(empty(sessionKey) ? [] : [secretNames.sessionKeys], providedMonitoringSecretNames)
var useRegistry = !empty(registryServer)
var useCa = !empty(azureCaPem)

resource serverId 'Microsoft.ManagedIdentity/userAssignedIdentities@2023-01-31' = {
  name: names.serverIdentity
  location: location
}

resource bootstrapId 'Microsoft.ManagedIdentity/userAssignedIdentities@2023-01-31' = if (keyMode == 'script') {
  name: names.bootstrapIdentity
  location: location
}

resource logs 'Microsoft.OperationalInsights/workspaces@2023-09-01' = if (enableLogs) {
  name: names.logs
  location: location
  properties: {
    sku: {
      name: 'PerGB2018'
    }
    retentionInDays: 30
  }
}

resource cosmos 'Microsoft.DocumentDB/databaseAccounts@2024-11-15' = {
  name: names.cosmos
  location: location
  kind: 'GlobalDocumentDB'
  properties: {
    databaseAccountOfferType: 'Standard'
    capabilities: [
      {
        name: 'EnableServerless'
      }
    ]
    consistencyPolicy: {
      defaultConsistencyLevel: 'Session'
    }
    locations: [
      {
        locationName: location
        failoverPriority: 0
        isZoneRedundant: false
      }
    ]
    disableLocalAuth: true
    minimalTlsVersion: 'Tls12'
    publicNetworkAccess: 'Enabled'
  }
}

resource database 'Microsoft.DocumentDB/databaseAccounts/sqlDatabases@2024-11-15' = {
  parent: cosmos
  name: names.database
  properties: {
    resource: {
      id: names.database
    }
  }
}

resource containers 'Microsoft.DocumentDB/databaseAccounts/sqlDatabases/containers@2024-11-15' = [
  for c in [
    'jobs'
    'instances'
    'settings'
  ]: {
    parent: database
    name: c
    properties: {
      resource: {
        id: c
        defaultTtl: -1
        partitionKey: {
          kind: 'Hash'
          paths: [
            '/pk'
          ]
          version: 2
        }
        indexingPolicy: {
          automatic: true
          indexingMode: 'consistent'
          includedPaths: [
            {
              path: '/orgId/?'
            }
            {
              path: '/state/?'
            }
            {
              path: '/ord/?'
            }
            {
              path: '/hist/?'
            }
          ]
          excludedPaths: [
            {
              path: '/*'
            }
          ]
          compositeIndexes: [
            [
              {
                path: '/hist'
                order: 'ascending'
              }
              {
                path: '/ord'
                order: 'descending'
              }
            ]
          ]
        }
      }
    }
  }
]

resource cosmosRole 'Microsoft.DocumentDB/databaseAccounts/sqlRoleDefinitions@2024-11-15' = {
  parent: cosmos
  name: guid(cosmos.id, 'spotlane-server-data')
  properties: {
    roleName: 'Spotlane server data access'
    type: 'CustomRole'
    assignableScopes: [
      cosmos.id
    ]
    permissions: [
      {
        dataActions: [
          'Microsoft.DocumentDB/databaseAccounts/readMetadata'
          'Microsoft.DocumentDB/databaseAccounts/sqlDatabases/containers/items/create'
          'Microsoft.DocumentDB/databaseAccounts/sqlDatabases/containers/items/read'
          'Microsoft.DocumentDB/databaseAccounts/sqlDatabases/containers/items/replace'
          'Microsoft.DocumentDB/databaseAccounts/sqlDatabases/containers/executeQuery'
          'Microsoft.DocumentDB/databaseAccounts/sqlDatabases/containers/readChangeFeed'
        ]
      }
    ]
  }
}

resource cosmosRoleAssignment 'Microsoft.DocumentDB/databaseAccounts/sqlRoleAssignments@2024-11-15' = {
  parent: cosmos
  name: guid(cosmos.id, cosmosRole.id, serverId.id)
  properties: {
    roleDefinitionId: cosmosRole.id
    principalId: serverId.properties.principalId
    scope: cosmos.id
  }
}

resource storage 'Microsoft.Storage/storageAccounts@2024-01-01' = {
  name: names.storage
  location: location
  kind: 'StorageV2'
  sku: {
    name: 'Standard_LRS'
  }
  properties: {
    accessTier: 'Hot'
    allowSharedKeyAccess: false
    defaultToOAuthAuthentication: true
    allowBlobPublicAccess: false
    minimumTlsVersion: 'TLS1_2'
    supportsHttpsTrafficOnly: true
    publicNetworkAccess: 'Enabled'
  }
}

resource queueService 'Microsoft.Storage/storageAccounts/queueServices@2024-01-01' = {
  parent: storage
  name: 'default'
}

resource queue 'Microsoft.Storage/storageAccounts/queueServices/queues@2024-01-01' = {
  parent: queueService
  name: names.queue
}

resource blobService 'Microsoft.Storage/storageAccounts/blobServices@2024-01-01' = {
  parent: storage
  name: 'default'
}

resource blobContainer 'Microsoft.Storage/storageAccounts/blobServices/containers@2024-01-01' = {
  parent: blobService
  name: names.blobContainer
  properties: {
    publicAccess: 'None'
  }
}

resource vault 'Microsoft.KeyVault/vaults@2024-11-01' = {
  name: names.keyVault
  location: location
  properties: {
    tenantId: subscription().tenantId
    sku: {
      family: 'A'
      name: 'standard'
    }
    enableRbacAuthorization: true
    enableSoftDelete: true
    softDeleteRetentionInDays: 7
    publicNetworkAccess: 'Enabled'
  }
}

resource providedTokenKey 'Microsoft.KeyVault/vaults/secrets@2024-11-01' = if (keyMode == 'provided') {
  parent: vault
  name: 'token-2dkey'
  properties: {
    value: tokenKey
    contentType: 'text/plain; charset=utf-8'
  }
}

resource providedInternalKey 'Microsoft.KeyVault/vaults/secrets@2024-11-01' = if (keyMode == 'provided') {
  parent: vault
  name: 'internal-2dkey'
  properties: {
    value: internalKey
    contentType: 'text/plain; charset=utf-8'
  }
}

resource providedAdminToken 'Microsoft.KeyVault/vaults/secrets@2024-11-01' = if (keyMode == 'provided' && !empty(adminToken)) {
  parent: vault
  name: secretNames.adminToken
  properties: {
    value: adminToken
    contentType: 'text/plain; charset=utf-8'
  }
}

resource providedSessionKeys 'Microsoft.KeyVault/vaults/secrets@2024-11-01' = if (keyMode == 'provided' && !empty(sessionKey)) {
  parent: vault
  name: secretNames.sessionKeys
  properties: {
    value: sessionKey
    contentType: 'text/plain; charset=utf-8'
  }
}

resource providedOidcClientSecret 'Microsoft.KeyVault/vaults/secrets@2024-11-01' = if (keyMode == 'provided' && hasOidcClientSecret && !empty(oidcClientSecret)) {
  parent: vault
  name: secretNames.oidcClientSecret
  properties: {
    value: oidcClientSecret
    contentType: 'text/plain; charset=utf-8'
  }
}

resource providedOtlpHeaders 'Microsoft.KeyVault/vaults/secrets@2024-11-01' = if (keyMode == 'provided' && otlpHeadersEnabled && !empty(otlpHeaders)) {
  parent: vault
  name: 'telemetry-2fotlp-2dheaders'
  properties: {
    value: otlpHeaders
    contentType: 'text/plain; charset=utf-8'
  }
}

resource providedAlertsSlackWebhookUrl 'Microsoft.KeyVault/vaults/secrets@2024-11-01' = if (keyMode == 'provided' && alertsSlackEnabled && !empty(alertsSlackWebhookUrl)) {
  parent: vault
  name: 'alerts-2fslack-2dwebhook-2durl'
  properties: {
    value: alertsSlackWebhookUrl
    contentType: 'text/plain; charset=utf-8'
  }
}

resource providedAlertsWebhookSigningSecret 'Microsoft.KeyVault/vaults/secrets@2024-11-01' = if (keyMode == 'provided' && alertsWebhookEnabled && !empty(alertsWebhookSigningSecret)) {
  parent: vault
  name: 'alerts-2fwebhook-2dsigning-2dsecret'
  properties: {
    value: alertsWebhookSigningSecret
    contentType: 'text/plain; charset=utf-8'
  }
}

resource providedAlertsSmtpPassword 'Microsoft.KeyVault/vaults/secrets@2024-11-01' = if (keyMode == 'provided' && alertsSmtpAuthEnabled && !empty(alertsSmtpPassword)) {
  parent: vault
  name: 'alerts-2fsmtp-2dpassword'
  properties: {
    value: alertsSmtpPassword
    contentType: 'text/plain; charset=utf-8'
  }
}

resource secretWriterRole 'Microsoft.Authorization/roleDefinitions@2022-04-01' = {
  name: guid(resourceGroup().id, 'spotlane-secret-writer')
  properties: {
    roleName: 'Spotlane secret writer (${resourceGroup().name}-${suffix})'
    description: 'Sets new versions of the Key Vault secrets the Spotlane server rotates or writes from the setup wizard.'
    type: 'CustomRole'
    assignableScopes: [
      resourceGroup().id
    ]
    permissions: [
      {
        actions: []
        notActions: []
        dataActions: [
          'Microsoft.KeyVault/vaults/secrets/setSecret/action'
        ]
        notDataActions: []
      }
    ]
  }
}

resource writableSecrets 'Microsoft.KeyVault/vaults/secrets@2024-11-01' existing = [
  for n in writableSecretNames: {
    parent: vault
    name: n
  }
]

resource serverSecretWriter 'Microsoft.Authorization/roleAssignments@2022-04-01' = [
  for (n, i) in writableSecretNames: {
    scope: writableSecrets[i]
    name: guid(vault.id, n, serverId.id, secretWriterRole.id)
    properties: {
      roleDefinitionId: secretWriterRole.id
      principalId: serverId.properties.principalId
      principalType: 'ServicePrincipal'
    }
    dependsOn: [
      bootstrapSecrets
      providedSessionKeys
      providedOtlpHeaders
      providedAlertsSlackWebhookUrl
      providedAlertsWebhookSigningSecret
      providedAlertsSmtpPassword
    ]
  }
]

resource serverSecretsUser 'Microsoft.Authorization/roleAssignments@2022-04-01' = {
  scope: vault
  name: guid(vault.id, serverId.id, roles.keyVaultSecretsUser)
  properties: {
    roleDefinitionId: subscriptionResourceId('Microsoft.Authorization/roleDefinitions', roles.keyVaultSecretsUser)
    principalId: serverId.properties.principalId
    principalType: 'ServicePrincipal'
  }
}

resource bootstrapSecretsOfficer 'Microsoft.Authorization/roleAssignments@2022-04-01' = if (keyMode == 'script') {
  scope: vault
  name: guid(vault.id, names.bootstrapIdentity, roles.keyVaultSecretsOfficer)
  properties: {
    roleDefinitionId: subscriptionResourceId('Microsoft.Authorization/roleDefinitions', roles.keyVaultSecretsOfficer)
    principalId: bootstrapId!.properties.principalId
    principalType: 'ServicePrincipal'
  }
}

resource adminSecretsOfficer 'Microsoft.Authorization/roleAssignments@2022-04-01' = if (!empty(adminPrincipalId)) {
  scope: vault
  name: guid(vault.id, adminPrincipalId, roles.keyVaultSecretsOfficer)
  properties: {
    roleDefinitionId: subscriptionResourceId('Microsoft.Authorization/roleDefinitions', roles.keyVaultSecretsOfficer)
    principalId: adminPrincipalId
    principalType: adminPrincipalType
  }
}

resource queueRoles 'Microsoft.Authorization/roleAssignments@2022-04-01' = [
  for r in [
    roles.queueMessageSender
    roles.queueMessageProcessor
    roles.queueDataReader
  ]: {
    scope: queue
    name: guid(queue.id, serverId.id, r)
    properties: {
      roleDefinitionId: subscriptionResourceId('Microsoft.Authorization/roleDefinitions', r)
      principalId: serverId.properties.principalId
      principalType: 'ServicePrincipal'
    }
  }
]

resource blobContributor 'Microsoft.Authorization/roleAssignments@2022-04-01' = {
  scope: blobContainer
  name: guid(blobContainer.id, serverId.id, roles.blobDataContributor)
  properties: {
    roleDefinitionId: subscriptionResourceId('Microsoft.Authorization/roleDefinitions', roles.blobDataContributor)
    principalId: serverId.properties.principalId
    principalType: 'ServicePrincipal'
  }
}

resource cacheContainer 'Microsoft.Storage/storageAccounts/blobServices/containers@2024-01-01' = if (cacheEnabled) {
  parent: blobService
  name: names.cacheContainer
  properties: {
    publicAccess: 'None'
  }
}

resource cacheLifecycle 'Microsoft.Storage/storageAccounts/managementPolicies@2024-01-01' = if (cacheEnabled) {
  parent: storage
  name: 'default'
  properties: {
    policy: {
      rules: [
        {
          name: 'expire-cache'
          enabled: true
          type: 'Lifecycle'
          definition: {
            filters: {
              blobTypes: [
                'blockBlob'
              ]
              prefixMatch: [
                '${names.cacheContainer}/cache/'
              ]
            }
            actions: {
              baseBlob: {
                delete: {
                  daysAfterCreationGreaterThan: cacheRetentionDays
                }
              }
            }
          }
        }
      ]
    }
  }
  dependsOn: [
    blobService
  ]
}

resource cacheContributor 'Microsoft.Authorization/roleAssignments@2022-04-01' = if (cacheEnabled) {
  scope: cacheContainer
  name: guid(cacheContainer.id, serverId.id, roles.blobDataContributor)
  properties: {
    roleDefinitionId: subscriptionResourceId('Microsoft.Authorization/roleDefinitions', roles.blobDataContributor)
    principalId: serverId.properties.principalId
    principalType: 'ServicePrincipal'
  }
}

resource blobDelegator 'Microsoft.Authorization/roleAssignments@2022-04-01' = {
  scope: storage
  name: guid(storage.id, serverId.id, roles.blobDelegator)
  properties: {
    roleDefinitionId: subscriptionResourceId('Microsoft.Authorization/roleDefinitions', roles.blobDelegator)
    principalId: serverId.properties.principalId
    principalType: 'ServicePrincipal'
  }
}

resource bootstrapSecrets 'Microsoft.Resources/deploymentScripts@2023-08-01' = if (keyMode == 'script') {
  name: '${prefix}-bootstrap-secrets'
  location: location
  kind: 'AzureCLI'
  identity: {
    type: 'UserAssigned'
    userAssignedIdentities: {
      '${bootstrapId.id}': {}
    }
  }
  properties: {
    azCliVersion: '2.89.1'
    forceUpdateTag: scriptRunTag
    retentionInterval: 'PT1H'
    cleanupPreference: 'OnSuccess'
    timeout: 'PT30M'
    scriptContent: loadTextContent('../scripts/bootstrap-secrets.sh')
    environmentVariables: concat(
      [
        {
          name: 'VAULT'
          value: vault.name
        }
        {
          name: 'GENERATE_KEYS'
          value: 'true'
        }
        {
          name: 'GITHUB_ENABLED'
          value: githubEnabled ? 'true' : 'false'
        }
        {
          name: 'GITLAB_ENABLED'
          value: gitlabEnabled ? 'true' : 'false'
        }
        {
          name: 'BUILDKITE_ENABLED'
          value: buildkiteEnabled ? 'true' : 'false'
        }
        {
          name: 'OIDC_CLIENT_SECRET_ENABLED'
          value: hasOidcClientSecret ? 'true' : 'false'
        }
        {
          name: 'OTLP_HEADERS_ENABLED'
          value: otlpHeadersEnabled ? 'true' : 'false'
        }
        {
          name: 'ALERTS_SLACK_WEBHOOK_URL_ENABLED'
          value: alertsSlackEnabled ? 'true' : 'false'
        }
        {
          name: 'ALERTS_WEBHOOK_SIGNING_SECRET_ENABLED'
          value: alertsWebhookEnabled ? 'true' : 'false'
        }
        {
          name: 'ALERTS_SMTP_PASSWORD_ENABLED'
          value: alertsSmtpAuthEnabled ? 'true' : 'false'
        }
      ],
      filter(
        [
          {
            name: 'GITHUB_PRIVATE_KEY'
            secureValue: githubPrivateKey
          }
          {
            name: 'GITHUB_WEBHOOK_SECRET'
            secureValue: githubWebhookSecret
          }
          {
            name: 'GITLAB_API_TOKEN'
            secureValue: gitlabApiToken
          }
          {
            name: 'GITLAB_WEBHOOK_SECRET'
            secureValue: gitlabWebhookSecret
          }
          {
            name: 'BUILDKITE_WEBHOOK_SECRET'
            secureValue: buildkiteWebhookSecret
          }
          {
            name: 'BUILDKITE_AGENT_TOKEN'
            secureValue: buildkiteAgentToken
          }
          {
            name: 'BUILDKITE_API_TOKEN'
            secureValue: buildkiteApiToken
          }
          {
            name: 'OIDC_CLIENT_SECRET'
            secureValue: oidcClientSecret
          }
          {
            name: 'OTLP_HEADERS'
            secureValue: otlpHeaders
          }
          {
            name: 'ALERTS_SLACK_WEBHOOK_URL'
            secureValue: alertsSlackWebhookUrl
          }
          {
            name: 'ALERTS_WEBHOOK_SIGNING_SECRET'
            secureValue: alertsWebhookSigningSecret
          }
          {
            name: 'ALERTS_SMTP_PASSWORD'
            secureValue: alertsSmtpPassword
          }
        ],
        e => !empty(e.secureValue)
      )
    )
  }
  dependsOn: [
    bootstrapSecretsOfficer
  ]
}

resource environment 'Microsoft.App/managedEnvironments@2025-01-01' = {
  name: names.environment
  location: location
  properties: {
    workloadProfiles: [
      {
        name: 'Consumption'
        workloadProfileType: 'Consumption'
      }
    ]
    appLogsConfiguration: enableLogs
      ? {
          destination: 'log-analytics'
          logAnalyticsConfiguration: {
            customerId: logs!.properties.customerId
            sharedKey: logs!.listKeys().primarySharedKey
          }
        }
      : {
          destination: null
        }
  }
}

var url = empty(controlPlaneUrl) ? 'https://${names.app}.${environment.properties.defaultDomain}' : controlPlaneUrl

var images = union(
  empty(runnerImageX64) ? {} : { 'ubuntu24-full-x64': { azure: runnerImageX64 } },
  empty(runnerImageArm64) ? {} : { 'ubuntu24-full-arm64': { azure: runnerImageArm64 } },
  runnerExtraImages
)

var ci = union(
  githubEnabled ? { github: union({ appID: githubAppId }, empty(githubClientId) ? {} : { clientID: githubClientId }) } : {},
  gitlabEnabled ? { gitlab: { baseURL: gitlabBaseUrl } } : {},
  buildkiteEnabled ? { buildkite: {} } : {}
)

var auth = union(
  {
    adminTokenSecretName: 'auth/admin-token'
    sessionKeySecretName: 'auth/session-keys'
  },
  oidcEnabled
    ? union(
        {
          issuer: oidcIssuer
          clientID: oidcClientId
        },
        hasOidcClientSecret ? { clientSecretName: 'auth/oidc-client-secret' } : {},
        empty(oidcAllowedEmails) ? {} : { allowedEmails: oidcAllowedEmails },
        empty(oidcAllowedDomains) ? {} : { allowedDomains: oidcAllowedDomains },
        empty(oidcAllowedGroups) ? {} : { allowedGroups: oidcAllowedGroups }
      )
    : {}
)

var cache = cacheEnabled
  ? {
      cache: {
        retentionDays: cacheRetentionDays
        azure: {
          blobServiceURL: storage.properties.primaryEndpoints.blob
          container: names.cacheContainer
        }
      }
    }
  : {}

var serverConfig = union(cache, monitoringConfig, {
  controlPlaneURL: url
  platform: {
    kind: 'azure'
    azure: {
      cosmosEndpoint: cosmos.properties.documentEndpoint
      cosmosDatabase: names.database
      queueServiceURL: storage.properties.primaryEndpoints.queue
      queueName: names.queue
      keyVaultURL: vault.properties.vaultUri
      blobServiceURL: storage.properties.primaryEndpoints.blob
      blobContainer: names.blobContainer
    }
  }
  clouds: {
    azure: {
      regions: [
        runnerLocation
      ]
      subscriptionID: subscription().subscriptionId
      resourceGroup: runnerResourceGroupName
      networks: {
        '${runnerLocation}': {
          subnetID: runnerSubnetId
        }
      }
      sshPublicKey: runnerSshPublicKey
      osDiskType: runnerOsDiskType
    }
  }
  ci: ci
  identity: union(
    {
      azureSubscriptions: [
        subscription().subscriptionId
      ]
    },
    useCa ? { azureCAFile: '/etc/spotlane/azure-ca.pem' } : {}
  )
  auth: auth
  images: images
  scheduler: {
    defaultOrg: defaultOrg
  }
})

var secrets = concat(
  [
    {
      name: 'server-config'
      value: string(serverConfig)
    }
  ],
  useCa
    ? [
        {
          name: 'azure-ca'
          value: azureCaPem
        }
      ]
    : [],
  useRegistry
    ? [
        {
          name: 'registry-password'
          value: registryPassword
        }
      ]
    : []
)

var configVolume = {
  name: 'config'
  storageType: 'Secret'
  secrets: concat(
    [
      {
        secretRef: 'server-config'
        path: 'server.yaml'
      }
    ],
    useCa
      ? [
          {
            secretRef: 'azure-ca'
            path: 'azure-ca.pem'
          }
        ]
      : []
  )
}

var registries = useRegistry
  ? [
      {
        server: registryServer
        username: registryUsername
        passwordSecretRef: 'registry-password'
      }
    ]
  : []

var serverEnv = [
  {
    name: 'AZURE_CLIENT_ID'
    value: serverId.properties.clientId
  }
  {
    name: 'SPOTLANE_SERVER_CONFIG'
    value: '/etc/spotlane/server.yaml'
  }
]

var appEnv = concat(
  serverEnv,
  empty(monitoringConfig)
    ? []
    : [
        {
          name: 'SPOTLANE_CONFIG_REVISION'
          value: uniqueString(string(monitoringConfig))
        }
      ]
)

resource app 'Microsoft.App/containerApps@2025-01-01' = {
  name: names.app
  location: location
  identity: {
    type: 'UserAssigned'
    userAssignedIdentities: {
      '${serverId.id}': {}
    }
  }
  properties: {
    environmentId: environment.id
    workloadProfileName: 'Consumption'
    configuration: {
      activeRevisionsMode: 'Single'
      ingress: {
        external: true
        targetPort: 8080
        transport: 'auto'
        allowInsecure: false
      }
      secrets: secrets
      registries: registries
    }
    template: {
      terminationGracePeriodSeconds: 60
      containers: [
        {
          name: 'server'
          image: serverImage
          env: appEnv
          resources: {
            cpu: json('0.25')
            memory: '0.5Gi'
          }
          volumeMounts: [
            {
              volumeName: 'config'
              mountPath: '/etc/spotlane'
            }
          ]
          probes: [
            {
              type: 'Readiness'
              httpGet: {
                path: '/healthz'
                port: 8080
              }
              periodSeconds: 10
            }
          ]
        }
      ]
      volumes: [
        configVolume
      ]
      scale: {
        minReplicas: 0
        maxReplicas: maxReplicas
        rules: [
          {
            name: 'http'
            http: {
              metadata: {
                concurrentRequests: '50'
              }
            }
          }
          {
            name: 'queue'
            custom: {
              type: 'azure-queue'
              metadata: {
                accountName: storage.name
                queueName: names.queue
                queueLength: string(queueLengthPerReplica)
              }
              identity: serverId.id
            }
          }
        ]
      }
    }
  }
  dependsOn: [
    serverSecretsUser
    queueRoles
    blobContributor
    cacheContributor
    blobDelegator
    cosmosRoleAssignment
    bootstrapSecrets
    providedTokenKey
    providedInternalKey
    providedAdminToken
    providedSessionKeys
    providedOidcClientSecret
    providedOtlpHeaders
    providedAlertsSlackWebhookUrl
    providedAlertsWebhookSigningSecret
    providedAlertsSmtpPassword
    serverSecretWriter
  ]
}

resource tick 'Microsoft.App/jobs@2025-01-01' = if (enableTickJob) {
  name: names.tickJob
  location: location
  identity: {
    type: 'UserAssigned'
    userAssignedIdentities: {
      '${serverId.id}': {}
    }
  }
  properties: {
    environmentId: environment.id
    workloadProfileName: 'Consumption'
    configuration: {
      triggerType: 'Schedule'
      scheduleTriggerConfig: {
        cronExpression: '* * * * *'
        parallelism: 1
        replicaCompletionCount: 1
      }
      replicaTimeout: 55
      replicaRetryLimit: 0
      secrets: secrets
      registries: registries
    }
    template: {
      containers: [
        {
          name: 'tick'
          image: serverImage
          args: [
            'tick'
            '-config'
            '/etc/spotlane/server.yaml'
            '-timeout'
            '50s'
          ]
          env: serverEnv
          resources: {
            cpu: json('0.25')
            memory: '0.5Gi'
          }
          volumeMounts: [
            {
              volumeName: 'config'
              mountPath: '/etc/spotlane'
            }
          ]
        }
      ]
      volumes: [
        configVolume
      ]
    }
  }
  dependsOn: [
    app
  ]
}

output serverPrincipalId string = serverId.properties.principalId
output controlPlaneUrl string = url
output keyVaultName string = vault.name
output adminTokenSecretName string = secretNames.adminToken
output oidcRedirectUri string = '${url}/auth/callback'
output containerAppName string = app.name
output environmentId string = environment.id
