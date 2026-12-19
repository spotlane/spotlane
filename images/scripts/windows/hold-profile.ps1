Set-StrictMode -Version 2.0
$ErrorActionPreference = 'Stop'

$name = 'Spotlane build profile'
$user = [Security.Principal.WindowsIdentity]::GetCurrent().Name
$action = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument '-NoProfile -NonInteractive -Command "Start-Sleep -Seconds 86400"'
$trigger = New-ScheduledTaskTrigger -AtStartup
$principal = New-ScheduledTaskPrincipal -UserId $user -LogonType S4U -RunLevel Highest
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -MultipleInstances IgnoreNew
Register-ScheduledTask -TaskName $name -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Force | Out-Null
Start-ScheduledTask -TaskName $name

$deadline = (Get-Date).AddMinutes(1)
while ((Get-ScheduledTask -TaskName $name).State -ne 'Running') {
    if ((Get-Date) -gt $deadline) { throw "the task '$name' did not start" }
    Start-Sleep -Seconds 1
}
