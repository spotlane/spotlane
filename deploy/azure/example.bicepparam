using 'main.bicep'

param location = 'eastus'
param prefix = 'spotlane'
param serverImage = 'registry.example.com/spotlane/spotlane-server:1.0.0'
param registryServer = 'registry.example.com'
param registryUsername = 'acme'
param registryPassword = readEnvironmentVariable('SPOTLANE_REGISTRY_PASSWORD', '')
param githubAppId = 123456
param githubPrivateKey = readEnvironmentVariable('SPOTLANE_GITHUB_PRIVATE_KEY', '')
param githubWebhookSecret = readEnvironmentVariable('SPOTLANE_GITHUB_WEBHOOK_SECRET', '')
param defaultOrg = 'acme'
param runnerSshPublicKey = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleKeyOnlyDoNotUse octocat@example.com'
param runnerImageBuilder = 'registry.example.com/spotlane/spotlane-image-builder:1.0.0'
param runnerImageBuild = true
param runnerImageBuildOnDeploy = true
param runnerImageBuildSchedule = '0 3 * * 0'
param runnerImageKeep = 3
