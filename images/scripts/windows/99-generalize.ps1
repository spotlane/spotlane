. C:\spotlane-build\common.ps1
Remove-Item -LiteralPath $BuildDir -Recurse -Force
Unregister-ScheduledTask -TaskName 'Spotlane build profile' -Confirm:$false

switch ($env:SPOTLANE_CLOUD) {
    'aws' {
        $launch = 'C:\Program Files\Amazon\EC2Launch\EC2Launch.exe'
        if ($env:SPOTLANE_GENERALIZE -ne 'true') {
            Invoke-Checked -File $launch -Arguments 'reset', '--clean'
            if (Test-Path -LiteralPath 'C:\ProgramData\Amazon\EC2Launch\state\.run-once') { throw 'EC2Launch kept its run-once state' }
            exit 0
        }
        Invoke-Checked -File $launch -Arguments 'sysprep', '--clean'
    }
    'gcp' {
        GCESysprep -NoShutdown
        $user = $env:USERNAME
        if (-not (Get-LocalUser -Name $user -ErrorAction SilentlyContinue)) { throw "the build does not run as a local account: '$user'" }
        $setup = "$env:SystemRoot\Setup\Scripts\SetupComplete.cmd"
        $firstBoot = [IO.File]::ReadAllText($setup)
        if ($firstBoot -notmatch 'instance_setup\.ps1') { throw "$setup does not start the GCE instance setup" }
        [IO.File]::WriteAllText($setup, "net user `"$user`" /delete`r`nrd /s /q `"$env:SystemDrive\Users\$user`"`r`n$firstBoot")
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
