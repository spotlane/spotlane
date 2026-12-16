. C:\spotlane-build\common.ps1

$zip = Get-VerifiedFile -Url "https://download.docker.com/win/static/stable/x86_64/docker-$env:DOCKER_VERSION.zip" -Sha256 $env:DOCKER_SHA256 -Name 'docker.zip'
Expand-Archive -LiteralPath $zip -DestinationPath $env:ProgramFiles -Force
$dir = Join-Path $env:ProgramFiles 'Docker'
Add-MachinePath $dir
Invoke-Checked -File (Join-Path $dir 'dockerd.exe') -Arguments '--register-service'
Set-Service -Name docker -StartupType Automatic
Start-Service -Name docker
docker version
if ($LASTEXITCODE -ne 0) { throw 'docker does not answer' }
$mode = docker info --format '{{.OSType}}'
if ($mode -ne 'windows') { throw "docker runs '$mode' containers, want windows" }
