Set-StrictMode -Version 2.0
$ErrorActionPreference = 'Stop'
$culture = [Globalization.CultureInfo]::InvariantCulture
$utc = [Globalization.DateTimeStyles]'AssumeUniversal, AdjustToUniversal'
$local = [Globalization.DateTimeStyles]'AssumeLocal, AdjustToUniversal'
$events = New-Object System.Collections.Generic.List[object]

function Add-Event {
    param([datetime]$Time, [string]$Source, [string]$What)
    $events.Add([pscustomobject]@{ Time = $Time.ToUniversalTime(); Source = $Source; What = $What })
}

$imds = 'http://169.254.169.254/latest'
$token = Invoke-RestMethod -Method Put -Uri "$imds/api/token" -Headers @{ 'X-aws-ec2-metadata-token-ttl-seconds' = '300' }
$raw = (Invoke-WebRequest -UseBasicParsing -Uri "$imds/dynamic/instance-identity/document" -Headers @{ 'X-aws-ec2-metadata-token' = $token }).Content
if ($raw -is [byte[]]) { $raw = [Text.Encoding]::UTF8.GetString($raw) }
$launched = [datetime]::Parse([regex]::Match($raw, '"pendingTime"\s*:\s*"([^"]+)"').Groups[1].Value, $culture, $utc)
Add-Event $launched 'ec2' 'instance launched (pendingTime)'

Get-WinEvent -FilterHashtable @{ LogName = 'System'; ProviderName = 'Microsoft-Windows-Kernel-General'; Id = 12, 13 } -ErrorAction SilentlyContinue | ForEach-Object {
    $what = if ($_.Id -eq 12) { 'Windows kernel started' } else { 'Windows shut down' }
    Add-Event $_.TimeCreated 'kernel' $what
}

foreach ($log in 'C:\Windows\Panther\setupact.log', 'C:\Windows\Panther\UnattendGC\setupact.log') {
    if (-not (Test-Path -LiteralPath $log)) { continue }
    $times = @(Select-String -LiteralPath $log -Pattern '^(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d),' | ForEach-Object { $_.Matches[0].Groups[1].Value })
    if ($times.Count -eq 0) { continue }
    Add-Event ([datetime]::ParseExact($times[0], 'yyyy-MM-dd HH:mm:ss', $culture, $local)) 'setup' "first line of $log"
    Add-Event ([datetime]::ParseExact($times[-1], 'yyyy-MM-dd HH:mm:ss', $culture, $local)) 'setup' "last line of $log"
}

$agentLog = 'C:\ProgramData\Amazon\EC2Launch\log\agent.log'
if (Test-Path -LiteralPath $agentLog) {
    Select-String -LiteralPath $agentLog -Pattern '^(\d{4}-\d\d-\d\d[ T]\d\d:\d\d:\d\d)\S*\s+(.*(?:[Ss]tage|[Tt]ask|ready).*)$' | ForEach-Object {
        $at = [datetime]::Parse($_.Matches[0].Groups[1].Value, $culture, $local)
        Add-Event $at 'ec2launch' $_.Matches[0].Groups[2].Value
    }
}

$started = Get-Item -LiteralPath 'C:\ProgramData\spotlane\started' -ErrorAction SilentlyContinue
if ($started) { Add-Event $started.CreationTimeUtc 'spotlane' 'user data started' }
Get-Process -Name spotlane -ErrorAction SilentlyContinue | Sort-Object StartTime | Select-Object -First 1 | ForEach-Object {
    Add-Event $_.StartTime 'spotlane' 'agent started'
}
Add-Event (Get-Date) 'report' 'this report ran'

$events | Where-Object { $_.Time -ge $launched } | Sort-Object Time | ForEach-Object {
    '{0,7:n0}s  {1}  {2,-9}  {3}' -f ($_.Time - $launched).TotalSeconds, $_.Time.ToString('HH:mm:ss', $culture), $_.Source, $_.What
}

$disk = Get-CimInstance -ClassName Win32_PerfRawData_PerfDisk_PhysicalDisk -Filter "Name='_Total'"
'disk reads since the last boot: {0:n0} MiB in {1:n0} reads, {2:n0}s of summed read time' -f ($disk.DiskReadBytesPersec / 1MB), $disk.DiskReadsPersec, ($disk.PercentDiskReadTime / 1e7)
"computer name: $env:COMPUTERNAME"
