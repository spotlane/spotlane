. C:\spotlane-build\common.ps1

switch ($env:SPOTLANE_CLOUD) {
    'aws' {
        $launch = 'C:\Program Files\Amazon\EC2Launch\EC2Launch.exe'
        if (-not (Test-Path -LiteralPath $launch)) { throw 'the base AMI has no EC2Launch v2' }
        $config = @'
version: 1.0
config:
- stage: boot
  tasks:
  - task: extendRootPartition
- stage: preReady
  tasks:
  - task: activateWindows
    inputs:
      activation:
        type: amazon
  - task: setAdminAccount
    inputs:
      password:
        type: doNothing
'@
        [IO.File]::WriteAllText('C:\ProgramData\Amazon\EC2Launch\config\agent-config.yml', $config)
        Invoke-Checked -File $launch -Arguments 'validate'
        Get-Service -Name AmazonSSMAgent -ErrorAction SilentlyContinue | Set-Service -StartupType Disabled
    }
    'gcp' {
        Get-Service -Name GCEAgent | Out-Null
        if (-not (Get-Command GCESysprep -ErrorAction SilentlyContinue)) { throw 'the base image has no GCESysprep' }
    }
    'azure' {
        Get-Service -Name WindowsAzureGuestAgent | Out-Null
        $script = 'C:\Program Files\Spotlane\azure-boot.ps1'
        Copy-Item -LiteralPath (Join-Path $BuildDir 'azure-boot.ps1') -Destination $script -Force
        $action = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument "-NoProfile -NonInteractive -ExecutionPolicy Bypass -File `"$script`""
        $trigger = New-ScheduledTaskTrigger -AtStartup
        $principal = New-ScheduledTaskPrincipal -UserId 'S-1-5-18' -LogonType ServiceAccount -RunLevel Highest
        $settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -MultipleInstances IgnoreNew
        Register-ScheduledTask -TaskName 'Spotlane user data' -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Force | Out-Null
        Disable-ScheduledTask -TaskName 'Spotlane user data' | Out-Null
    }
    default { throw "unknown SPOTLANE_CLOUD '$env:SPOTLANE_CLOUD'" }
}
