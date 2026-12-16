. C:\spotlane-build\common.ps1

$os = Get-CimInstance -ClassName Win32_OperatingSystem
if ($os.Caption -notlike "*Windows Server $env:WINDOWS_RELEASE*") {
    throw "base image is '$($os.Caption)', want Windows Server $env:WINDOWS_RELEASE"
}

$policy = 'HKLM:\SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate\AU'
New-Item -Path $policy -Force | Out-Null
New-ItemProperty -Path $policy -Name NoAutoUpdate -Value 1 -PropertyType DWord -Force | Out-Null

New-ItemProperty -Path 'HKLM:\SYSTEM\CurrentControlSet\Control\FileSystem' -Name LongPathsEnabled -Value 1 -PropertyType DWord -Force | Out-Null

Get-ScheduledTask -TaskPath '\Microsoft\Windows\Server Manager\' -TaskName ServerManager -ErrorAction SilentlyContinue | Disable-ScheduledTask | Out-Null

$feature = Install-WindowsFeature -Name Containers
if (-not $feature.Success) { throw 'the Containers feature was not installed' }
