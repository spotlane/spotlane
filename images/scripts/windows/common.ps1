Set-StrictMode -Version 2.0
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$BuildDir = 'C:\spotlane-build'

function Get-VerifiedFile {
    param(
        [Parameter(Mandatory = $true)][string]$Url,
        [Parameter(Mandatory = $true)][string]$Sha256,
        [Parameter(Mandatory = $true)][string]$Name
    )
    $path = Join-Path $BuildDir $Name
    for ($try = 1; ; $try++) {
        try {
            Invoke-WebRequest -Uri $Url -OutFile $path -UseBasicParsing
            break
        } catch {
            if ($try -ge 5) { throw }
            Start-Sleep -Seconds (5 * $try)
        }
    }
    $got = (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash
    if ($got -ne $Sha256) {
        Remove-Item -LiteralPath $path -Force
        throw "$Name has SHA-256 $got, want $Sha256"
    }
    return $path
}

function Invoke-Checked {
    param(
        [Parameter(Mandatory = $true)][string]$File,
        [string[]]$Arguments = @(),
        [int[]]$Allowed = @(0)
    )
    if ($Arguments.Count -gt 0) {
        $p = Start-Process -FilePath $File -ArgumentList $Arguments -Wait -PassThru -NoNewWindow
    } else {
        $p = Start-Process -FilePath $File -Wait -PassThru -NoNewWindow
    }
    if ($Allowed -notcontains $p.ExitCode) {
        throw "$File exited with $($p.ExitCode)"
    }
}

function Add-MachinePath {
    param([Parameter(Mandatory = $true)][string]$Directory)
    $current = [Environment]::GetEnvironmentVariable('Path', 'Machine')
    if (($current -split ';') -notcontains $Directory) {
        [Environment]::SetEnvironmentVariable('Path', "$($current.TrimEnd(';'));$Directory", 'Machine')
    }
    if (($env:Path -split ';') -notcontains $Directory) {
        $env:Path = "$($env:Path.TrimEnd(';'));$Directory"
    }
}

function Get-ToolVersion {
    param([Parameter(Mandatory = $true)][string]$Command, [string[]]$Arguments = @('--version'))
    if (-not (Get-Command $Command -ErrorAction SilentlyContinue)) { return '' }
    return [string](& $Command @Arguments | Select-Object -First 1)
}
