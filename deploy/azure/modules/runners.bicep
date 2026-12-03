param location string
param prefix string

@allowed([
  'default'
  'natGateway'
])
param outbound string

param vnetAddressPrefix string
param subnetAddressPrefix string

var useNat = outbound == 'natGateway'

resource nsg 'Microsoft.Network/networkSecurityGroups@2024-05-01' = {
  name: '${prefix}-runners-nsg'
  location: location
  properties: {
    securityRules: []
  }
}

resource natIp 'Microsoft.Network/publicIPAddresses@2024-05-01' = if (useNat) {
  name: '${prefix}-runners-nat-ip'
  location: location
  sku: {
    name: 'Standard'
  }
  properties: {
    publicIPAllocationMethod: 'Static'
    publicIPAddressVersion: 'IPv4'
  }
}

resource nat 'Microsoft.Network/natGateways@2024-05-01' = if (useNat) {
  name: '${prefix}-runners-nat'
  location: location
  sku: {
    name: 'Standard'
  }
  properties: {
    idleTimeoutInMinutes: 4
    publicIpAddresses: [
      {
        id: natIp.id
      }
    ]
  }
}

resource vnet 'Microsoft.Network/virtualNetworks@2024-05-01' = {
  name: '${prefix}-runners-vnet'
  location: location
  properties: {
    addressSpace: {
      addressPrefixes: [
        vnetAddressPrefix
      ]
    }
    subnets: [
      {
        name: 'runners'
        properties: {
          addressPrefix: subnetAddressPrefix
          defaultOutboundAccess: !useNat
          networkSecurityGroup: {
            id: nsg.id
          }
          natGateway: useNat ? { id: nat.id } : null
        }
      }
    ]
  }
}

output subnetId string = vnet.properties.subnets[0].id
output vnetId string = vnet.id
