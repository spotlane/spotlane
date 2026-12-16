<powershell>
$ErrorActionPreference = 'Stop'
Get-ChildItem -Path WSMan:\localhost\Listener | Remove-Item -Recurse -Force
$cert = New-SelfSignedCertificate -CertStoreLocation Cert:\LocalMachine\My -DnsName 'packer' -NotAfter (Get-Date).AddDays(1)
New-Item -Path WSMan:\localhost\Listener -Transport HTTPS -Address * -CertificateThumbPrint $cert.Thumbprint -Force | Out-Null
New-NetFirewallRule -Name 'spotlane-build-winrm' -DisplayName 'Packer WinRM HTTPS' -Direction Inbound -Action Allow -Protocol TCP -LocalPort 5986 -Profile Any | Out-Null
Set-Service -Name WinRM -StartupType Automatic
Restart-Service -Name WinRM
</powershell>
