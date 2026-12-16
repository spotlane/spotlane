. C:\spotlane-build\common.ps1

Invoke-Checked -File 'Dism.exe' -Arguments '/Online', '/Cleanup-Image', '/StartComponentCleanup', '/Quiet' -Allowed 0, 3010
