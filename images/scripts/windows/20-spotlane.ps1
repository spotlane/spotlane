. C:\spotlane-build\common.ps1

$source = Join-Path $BuildDir 'spotlane.exe'
$got = (Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash
if ($got -ne $env:SPOTLANE_SHA256) { throw "spotlane.exe has SHA-256 $got, want $env:SPOTLANE_SHA256" }

$dir = 'C:\Program Files\Spotlane'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
Copy-Item -LiteralPath $source -Destination (Join-Path $dir 'spotlane.exe') -Force
& (Join-Path $dir 'spotlane.exe') version
if ($LASTEXITCODE -ne 0) { throw 'spotlane.exe does not run' }

$root = 'C:\spotlane'
New-Item -ItemType Directory -Force -Path $root, "$root\work", "$root\cache\runner" | Out-Null
Invoke-Checked -File 'icacls.exe' -Arguments $root, '/inheritance:r', '/grant:r', '*S-1-5-18:(OI)(CI)F', '*S-1-5-32-544:(OI)(CI)F', '*S-1-5-32-545:(OI)(CI)RX'
