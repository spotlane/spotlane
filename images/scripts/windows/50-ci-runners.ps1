. C:\spotlane-build\common.ps1

$bin = 'C:\Program Files\Spotlane\bin'

$gitlab = Get-VerifiedFile -Url "https://s3.dualstack.us-east-1.amazonaws.com/gitlab-runner-downloads/v$env:GITLAB_RUNNER_VERSION/binaries/gitlab-runner-windows-amd64.exe" -Sha256 $env:GITLAB_RUNNER_SHA256 -Name 'gitlab-runner.exe'
Copy-Item -LiteralPath $gitlab -Destination (Join-Path $bin 'gitlab-runner.exe') -Force
gitlab-runner --version
if ($LASTEXITCODE -ne 0) { throw 'gitlab-runner does not run' }

$buildkite = Get-VerifiedFile -Url "https://github.com/buildkite/agent/releases/download/v$env:BUILDKITE_AGENT_VERSION/buildkite-agent-windows-amd64-$env:BUILDKITE_AGENT_VERSION.zip" -Sha256 $env:BUILDKITE_AGENT_SHA256 -Name 'buildkite.zip'
$unpacked = Join-Path $BuildDir 'buildkite'
Expand-Archive -LiteralPath $buildkite -DestinationPath $unpacked -Force
$agent = Get-ChildItem -Path $unpacked -Recurse -Filter 'buildkite-agent.exe' | Select-Object -First 1
if (-not $agent) { throw 'the buildkite archive has no buildkite-agent.exe' }
Copy-Item -LiteralPath $agent.FullName -Destination (Join-Path $bin 'buildkite-agent.exe') -Force
[Environment]::SetEnvironmentVariable('BUILDKITE_BUILD_PATH', 'C:\spotlane\work\buildkite\builds', 'Machine')
[Environment]::SetEnvironmentVariable('BUILDKITE_PLUGINS_PATH', 'C:\spotlane\work\buildkite\plugins', 'Machine')
buildkite-agent --version
if ($LASTEXITCODE -ne 0) { throw 'buildkite-agent does not run' }

if ($env:GITHUB_RUNNER_PREFETCH -eq 'true') {
    $runner = Get-VerifiedFile -Url "https://github.com/actions/runner/releases/download/v$env:GITHUB_RUNNER_VERSION/actions-runner-win-x64-$env:GITHUB_RUNNER_VERSION.zip" -Sha256 $env:GITHUB_RUNNER_SHA256 -Name 'runner.zip'
    Copy-Item -LiteralPath $runner -Destination (Join-Path 'C:\spotlane\cache\runner' $env:GITHUB_RUNNER_SHA256.ToLowerInvariant()) -Force
}
