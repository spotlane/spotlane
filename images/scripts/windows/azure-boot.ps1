$ErrorActionPreference = 'Stop'
$data = Join-Path $env:SystemDrive 'AzureData\CustomData.bin'
$marker = '# spotlane-user-data-end'
$state = 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Setup\State'
$deadline = (Get-Date).AddMinutes(20)
while ($true) {
    $image = (Get-ItemProperty -Path $state -Name ImageState -ErrorAction SilentlyContinue).ImageState
    if ($image -eq 'IMAGE_STATE_COMPLETE' -and (Test-Path -LiteralPath $data)) {
        $script = [IO.File]::ReadAllText($data)
        if ($script.TrimEnd().EndsWith($marker)) { break }
    }
    if ((Get-Date) -gt $deadline) { throw 'no Spotlane user data arrived' }
    Start-Sleep -Seconds 1
}
& ([ScriptBlock]::Create($script))
