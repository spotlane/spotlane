param location string
param prefix string
param suffix string
param jobName string
param environmentId string
param builderImage string
param builderIdentityId string
param builderClientId string
param images array
param keep int
param schedule string
param buildLocation string
param buildResourceGroupName string
param galleryResourceGroupName string
param galleryName string
param startOnDeploy bool

var startScript = '''
set -euo pipefail
az config set extension.use_dynamic_install=yes_without_prompt --only-show-errors
for attempt in 1 2 3 4 5 6 7 8 9 10; do
  if az containerapp job start --name "$JOB_NAME" --resource-group "$JOB_RESOURCE_GROUP" --only-show-errors --output none; then
    echo "started $JOB_NAME with $BUILDER_IMAGE for $SPOTLANE_IMAGES"
    exit 0
  fi
  echo "start of $JOB_NAME failed (attempt $attempt), retrying in 30s" >&2
  sleep 30
done
echo "could not start $JOB_NAME; run: az containerapp job start -n $JOB_NAME -g $JOB_RESOURCE_GROUP" >&2
exit 1
'''

resource job 'Microsoft.App/jobs@2025-01-01' = {
  name: jobName
  location: location
  identity: {
    type: 'UserAssigned'
    userAssignedIdentities: {
      '${builderIdentityId}': {}
    }
  }
  properties: {
    environmentId: environmentId
    workloadProfileName: 'Consumption'
    configuration: {
      triggerType: 'Schedule'
      scheduleTriggerConfig: {
        cronExpression: schedule
        parallelism: 1
        replicaCompletionCount: 1
      }
      replicaTimeout: 14400
      replicaRetryLimit: 0
    }
    template: {
      containers: [
        {
          name: 'image-builder'
          image: builderImage
          env: [
            {
              name: 'SPOTLANE_CLOUD'
              value: 'azure'
            }
            {
              name: 'SPOTLANE_IMAGES'
              value: join(images, ' ')
            }
            {
              name: 'SPOTLANE_KEEP'
              value: string(keep)
            }
            {
              name: 'AZURE_CLIENT_ID'
              value: builderClientId
            }
            {
              name: 'PKR_VAR_azure_subscription_id'
              value: subscription().subscriptionId
            }
            {
              name: 'PKR_VAR_azure_location'
              value: buildLocation
            }
            {
              name: 'PKR_VAR_azure_build_resource_group'
              value: buildResourceGroupName
            }
            {
              name: 'PKR_VAR_azure_gallery_resource_group'
              value: galleryResourceGroupName
            }
            {
              name: 'PKR_VAR_azure_gallery_name'
              value: galleryName
            }
          ]
          resources: {
            cpu: json('1.0')
            memory: '2Gi'
          }
        }
      ]
    }
  }
}

resource starterId 'Microsoft.ManagedIdentity/userAssignedIdentities@2023-01-31' = if (startOnDeploy) {
  name: '${prefix}-image-start-id'
  location: location
}

resource starterRole 'Microsoft.Authorization/roleDefinitions@2022-04-01' = if (startOnDeploy) {
  name: guid(resourceGroup().id, 'spotlane-image-build-starter')
  properties: {
    roleName: 'Spotlane image build starter (${resourceGroup().name}-${suffix})'
    description: 'Reads and starts the Spotlane runner image build job.'
    type: 'CustomRole'
    assignableScopes: [
      resourceGroup().id
    ]
    permissions: [
      {
        actions: [
          'Microsoft.App/jobs/read'
          'Microsoft.App/jobs/start/action'
        ]
        notActions: []
        dataActions: []
        notDataActions: []
      }
    ]
  }
}

resource starterAssignment 'Microsoft.Authorization/roleAssignments@2022-04-01' = if (startOnDeploy) {
  scope: job
  name: guid(job.id, '${prefix}-image-start-id', 'spotlane-image-build-starter')
  properties: {
    roleDefinitionId: starterRole.id
    principalId: starterId!.properties.principalId
    principalType: 'ServicePrincipal'
  }
}

resource startBuild 'Microsoft.Resources/deploymentScripts@2023-08-01' = if (startOnDeploy) {
  name: '${prefix}-image-build-start'
  location: location
  kind: 'AzureCLI'
  identity: {
    type: 'UserAssigned'
    userAssignedIdentities: {
      '${starterId.id}': {}
    }
  }
  properties: {
    azCliVersion: '2.89.1'
    forceUpdateTag: builderImage
    retentionInterval: 'P26D'
    cleanupPreference: 'OnSuccess'
    timeout: 'PT15M'
    scriptContent: startScript
    environmentVariables: [
      {
        name: 'JOB_NAME'
        value: job.name
      }
      {
        name: 'JOB_RESOURCE_GROUP'
        value: resourceGroup().name
      }
      {
        name: 'BUILDER_IMAGE'
        value: builderImage
      }
      {
        name: 'SPOTLANE_IMAGES'
        value: join(images, ' ')
      }
    ]
  }
  dependsOn: [
    starterAssignment
  ]
}

output jobName string = job.name
