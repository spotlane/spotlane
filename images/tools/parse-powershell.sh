#!/usr/bin/env bash
set -euo pipefail

if ! command -v pwsh >/dev/null 2>&1; then
  if [ -n "${CI:-}" ]; then
    echo "pwsh is required in CI to parse the PowerShell scripts" >&2
    exit 1
  fi
  echo "pwsh not found: PowerShell scripts were not parsed" >&2
  exit 0
fi
exec pwsh -NoProfile -NonInteractive -File "$(dirname "${BASH_SOURCE[0]}")/parse-powershell.ps1" "$@"
