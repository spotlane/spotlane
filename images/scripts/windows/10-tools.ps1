. C:\spotlane-build\common.ps1

$git = Get-VerifiedFile -Url "https://github.com/git-for-windows/git/releases/download/v$env:GIT_VERSION/$env:GIT_INSTALLER" -Sha256 $env:GIT_SHA256 -Name 'git.exe'
Invoke-Checked -File $git -Arguments '/VERYSILENT', '/NORESTART', '/NOCANCEL', '/SP-', '/SUPPRESSMSGBOXES', '/o:PathOption=CmdTools', '/o:BashTerminalOption=ConHost', '/o:EnableSymlinks=Enabled', '/COMPONENTS=gitlfs'
Add-MachinePath 'C:\Program Files\Git\cmd'
Add-MachinePath 'C:\Program Files\Git\bin'
Add-MachinePath 'C:\Program Files\Git\usr\bin'
Invoke-Checked -File 'C:\Program Files\Git\cmd\git.exe' -Arguments 'config', '--system', 'core.longpaths', 'true'
Invoke-Checked -File 'C:\Program Files\Git\cmd\git.exe' -Arguments 'lfs', 'install', '--system', '--skip-repo'

$pwshDir = 'C:\Program Files\PowerShell\7'
$zip = Get-VerifiedFile -Url "https://github.com/PowerShell/PowerShell/releases/download/v$env:POWERSHELL_VERSION/PowerShell-$env:POWERSHELL_VERSION-win-x64.zip" -Sha256 $env:POWERSHELL_SHA256 -Name 'pwsh.zip'
Expand-Archive -LiteralPath $zip -DestinationPath $pwshDir -Force
Add-MachinePath $pwshDir

$python = Get-VerifiedFile -Url "https://www.python.org/ftp/python/$env:PYTHON_VERSION/python-$env:PYTHON_VERSION-amd64.exe" -Sha256 $env:PYTHON_SHA256 -Name 'python.exe'
Invoke-Checked -File $python -Arguments '/quiet', 'InstallAllUsers=1', 'PrependPath=1', 'Include_test=0', 'Include_doc=0', 'TargetDir=C:\Python' -Allowed 0, 3010
Add-MachinePath 'C:\Python'
Add-MachinePath 'C:\Python\Scripts'

$sevenZip = Get-VerifiedFile -Url "https://github.com/ip7z/7zip/releases/download/$env:SEVENZIP_VERSION/7z$($env:SEVENZIP_VERSION.Replace('.', ''))-x64.msi" -Sha256 $env:SEVENZIP_SHA256 -Name '7zip.msi'
Invoke-Checked -File 'msiexec.exe' -Arguments '/i', $sevenZip, '/qn', '/norestart' -Allowed 0, 3010
Add-MachinePath 'C:\Program Files\7-Zip'

$bin = 'C:\Program Files\Spotlane\bin'
New-Item -ItemType Directory -Force -Path $bin | Out-Null
Add-MachinePath $bin
$jq = Get-VerifiedFile -Url "https://github.com/jqlang/jq/releases/download/jq-$env:JQ_VERSION/jq-windows-amd64.exe" -Sha256 $env:JQ_SHA256 -Name 'jq.exe'
Copy-Item -LiteralPath $jq -Destination (Join-Path $bin 'jq.exe') -Force

if ($env:INSTALL_NODE -eq 'true') {
    $name = "node-v$env:NODE_VERSION-win-x64"
    $zip = Get-VerifiedFile -Url "https://nodejs.org/dist/v$env:NODE_VERSION/$name.zip" -Sha256 $env:NODE_SHA256 -Name 'node.zip'
    Expand-Archive -LiteralPath $zip -DestinationPath $BuildDir -Force
    Move-Item -LiteralPath (Join-Path $BuildDir $name) -Destination 'C:\Program Files\nodejs'
    Add-MachinePath 'C:\Program Files\nodejs'
    node --version
    if ($LASTEXITCODE -ne 0) { throw 'node does not run' }
}

foreach ($tool in 'git', 'bash', 'pwsh', 'python', '7z', 'jq') {
    if (-not (Get-Command $tool -ErrorAction SilentlyContinue)) { throw "$tool is not on PATH" }
}
git --version
pwsh --version
python --version
jq --version
