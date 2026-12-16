. C:\spotlane-build\common.ps1
Remove-Item -LiteralPath $BuildDir -Recurse -Force

switch ($env:SPOTLANE_CLOUD) {
    'aws' {
        Invoke-Checked -File 'C:\Program Files\Amazon\EC2Launch\EC2Launch.exe' -Arguments 'sysprep', '--clean'
    }
    'gcp' {
        GCESysprep -NoShutdown
    }
    'azure' {
        Enable-ScheduledTask -TaskName 'Spotlane user data' | Out-Null
        Remove-Item -LiteralPath 'C:\AzureData' -Recurse -Force -ErrorAction SilentlyContinue
        $unattend = "$env:SystemRoot\System32\Sysprep\unattend.xml"
        if (Test-Path -LiteralPath $unattend) { Remove-Item -LiteralPath $unattend -Force }
        Invoke-Checked -File "$env:SystemRoot\System32\Sysprep\Sysprep.exe" -Arguments '/oobe', '/generalize', '/quiet', '/quit', '/mode:vm'
    }
}

$state = 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Setup\State'
$deadline = (Get-Date).AddMinutes(20)
while ((Get-ItemProperty -Path $state).ImageState -ne 'IMAGE_STATE_GENERALIZE_RESEAL_TO_OOBE') {
    if ((Get-Date) -gt $deadline) { throw "sysprep left the image in state $((Get-ItemProperty -Path $state).ImageState)" }
    Start-Sleep -Seconds 5
}
