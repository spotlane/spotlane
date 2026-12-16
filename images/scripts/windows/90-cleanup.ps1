. C:\spotlane-build\common.ps1

$os = Get-CimInstance -ClassName Win32_OperatingSystem
$runner = ''
if ($env:GITHUB_RUNNER_PREFETCH -eq 'true') { $runner = $env:GITHUB_RUNNER_VERSION }
$info = [ordered]@{
    name    = $env:SPOTLANE_IMAGE_NAME
    version = $env:SPOTLANE_IMAGE_VERSION
    cloud   = $env:SPOTLANE_CLOUD
    arch    = $env:SPOTLANE_ARCH
    windows = "Server $env:WINDOWS_RELEASE"
    kernel  = $os.Version
    built   = (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')
    tools   = [ordered]@{
        spotlane       = Get-ToolVersion 'C:\Program Files\Spotlane\spotlane.exe' @('version')
        docker         = Get-ToolVersion 'docker'
        git            = Get-ToolVersion 'git'
        powershell     = Get-ToolVersion 'pwsh'
        python         = Get-ToolVersion 'python'
        node           = Get-ToolVersion 'node'
        gitlabRunner   = Get-ToolVersion 'gitlab-runner'
        buildkiteAgent = Get-ToolVersion 'buildkite-agent'
        githubRunner   = $runner
    }
}
$json = $info | ConvertTo-Json -Depth 4
[IO.File]::WriteAllText('C:\spotlane\image.json', $json)
$json

Get-NetFirewallRule -Name 'spotlane-build-winrm' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
Remove-Item -Path 'C:\Windows\Temp\userdata.ps1', 'C:\Windows\Panther' -Recurse -Force -ErrorAction SilentlyContinue
Get-ChildItem -LiteralPath $BuildDir | Where-Object { $_.Name -ne 'common.ps1' } | Remove-Item -Recurse -Force
Invoke-Checked -File 'Dism.exe' -Arguments '/Online', '/Cleanup-Image', '/StartComponentCleanup', '/Quiet' -Allowed 0, 3010
Get-WinEvent -ListLog * -ErrorAction SilentlyContinue | Where-Object { $_.RecordCount -gt 0 } | ForEach-Object {
    try { [Diagnostics.Eventing.Reader.EventLogSession]::GlobalSession.ClearLog($_.LogName) } catch { Write-Output "kept event log $($_.Exception.Message)" }
}
Optimize-Volume -DriveLetter C -ReTrim -ErrorAction SilentlyContinue
