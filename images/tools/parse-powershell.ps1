$ErrorActionPreference = 'Stop'
$failed = $false
foreach ($file in $args) {
    $text = (Get-Content -Raw -LiteralPath $file) -replace '(?m)^</?powershell>\s*$', ''
    $errors = $null
    [void][System.Management.Automation.Language.Parser]::ParseInput($text, [ref]$null, [ref]$errors)
    foreach ($e in $errors) {
        $failed = $true
        [Console]::Error.WriteLine("${file}:$($e.Extent.StartLineNumber): $($e.Message)")
    }
}
if ($failed) { exit 1 }
