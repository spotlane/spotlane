#!/usr/bin/env bash
set -euo pipefail

kernel=$(uname -r)

has_module() {
  modinfo -k "$kernel" "$1" >/dev/null 2>&1 ||
    grep -q "/$1\.ko" "/lib/modules/$kernel/modules.builtin" 2>/dev/null
}

require_module() {
  if ! has_module "$1"; then
    echo "kernel $kernel has no $1 driver" >&2
    exit 1
  fi
}

require_unit() {
  if ! systemctl cat "$1" >/dev/null 2>&1; then
    echo "missing systemd unit $1" >&2
    exit 1
  fi
}

require_unit cloud-final.service

case "${SPOTLANE_CLOUD}" in
  aws)
    require_module ena
    require_module nvme
    ;;
  gcp)
    require_module gve
    require_module virtio_net
    dpkg -s google-guest-agent >/dev/null
    require_unit google-guest-agent.service
    systemctl enable google-guest-agent.service
    if systemctl cat google-startup-scripts.service >/dev/null 2>&1; then
      systemctl enable google-startup-scripts.service
    fi
    ;;
  azure)
    require_module hv_netvsc
    require_module hv_storvsc
    dpkg -s walinuxagent >/dev/null
    require_unit walinuxagent.service
    systemctl enable walinuxagent.service
    grep -E '^Provisioning\.(Agent|Enabled)=' /etc/waagent.conf || true
    ;;
  *)
    echo "unknown SPOTLANE_CLOUD '${SPOTLANE_CLOUD}'" >&2
    exit 1
    ;;
esac
