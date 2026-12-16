param location string
param prefix string
param galleryName string
param images array
param serverPrincipalId string

var architectures = {
  'ubuntu24-full-x64': 'x64'
  'ubuntu24-full-arm64': 'Arm64'
  'ubuntu24-gpu-x64': 'x64'
  'windows25-full-x64': 'x64'
}

var roles = {
  galleryArtifactsPublisher: '85a2d0d9-2eba-4c9c-b355-11c2cc0788ab'
  reader: 'acdd72a7-3385-48ef-bd42-f606fba81ae7'
}

resource builderId 'Microsoft.ManagedIdentity/userAssignedIdentities@2023-01-31' = {
  name: '${prefix}-image-builder-id'
  location: location
}

resource gallery 'Microsoft.Compute/galleries@2023-07-03' = {
  name: galleryName
  location: location
  properties: {
    description: 'Spotlane runner images built in this subscription.'
  }
}

resource definitions 'Microsoft.Compute/galleries/images@2023-07-03' = [
  for img in images: {
    parent: gallery
    name: img
    location: location
    properties: {
      osType: startsWith(img, 'windows') ? 'Windows' : 'Linux'
      osState: 'Generalized'
      hyperVGeneration: 'V2'
      architecture: architectures[img]
      identifier: {
        publisher: 'spotlane'
        offer: 'spotlane-runner'
        sku: img
      }
      description: 'Spotlane runner image ${img}.'
    }
  }
]

resource builderPublisher 'Microsoft.Authorization/roleAssignments@2022-04-01' = {
  scope: gallery
  name: guid(gallery.id, builderId.id, roles.galleryArtifactsPublisher)
  properties: {
    roleDefinitionId: subscriptionResourceId('Microsoft.Authorization/roleDefinitions', roles.galleryArtifactsPublisher)
    principalId: builderId.properties.principalId
    principalType: 'ServicePrincipal'
  }
}

resource serverReader 'Microsoft.Authorization/roleAssignments@2022-04-01' = {
  scope: gallery
  name: guid(gallery.id, serverPrincipalId, roles.reader)
  properties: {
    roleDefinitionId: subscriptionResourceId('Microsoft.Authorization/roleDefinitions', roles.reader)
    principalId: serverPrincipalId
    principalType: 'ServicePrincipal'
  }
}

output builderIdentityId string = builderId.id
output builderClientId string = builderId.properties.clientId
output builderPrincipalId string = builderId.properties.principalId
output galleryName string = gallery.name
output imageIds object = toObject(images, img => img, img => resourceId('Microsoft.Compute/galleries/images', gallery.name, img))
