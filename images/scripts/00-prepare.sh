#!/usr/bin/env bash
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive

apt_get() {
  apt-get -o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold "$@"
}

rc=0
cloud-init status --wait >/dev/null || rc=$?
if [ "$rc" -ne 0 ] && [ "$rc" -ne 2 ]; then
  cloud-init status --long || true
  exit "$rc"
fi

boot_units=(
  apt-daily.timer
  apt-daily-upgrade.timer
  apt-daily.service
  apt-daily-upgrade.service
  unattended-upgrades.service
  motd-news.timer
  man-db.timer
  update-notifier-download.timer
  update-notifier-motd.timer
  ua-timer.timer
  esm-cache.service
  apt-news.service
  e2scrub_all.timer
  e2scrub_reap.service
  fstrim.timer
  dpkg-db-backup.timer
)
for u in "${boot_units[@]}"; do
  systemctl disable --now "$u" >/dev/null 2>&1 || true
  systemctl mask "$u" >/dev/null 2>&1 || true
done
systemd-run --property="After=apt-daily.service apt-daily-upgrade.service" --wait /bin/true

cat >/etc/apt/apt.conf.d/20auto-upgrades <<'EOF'
APT::Periodic::Update-Package-Lists "0";
APT::Periodic::Download-Upgradeable-Packages "0";
APT::Periodic::AutocleanInterval "0";
APT::Periodic::Unattended-Upgrade "0";
EOF

cat >/etc/dpkg/dpkg.cfg.d/01-spotlane-nodoc <<'EOF'
path-exclude /usr/share/doc/*
path-include /usr/share/doc/*/copyright
path-exclude /usr/share/man/*
path-exclude /usr/share/info/*
path-exclude /usr/share/lintian/*
EOF

apt_get purge -y unattended-upgrades

if [ "${PURGE_SNAPD}" = "true" ] && command -v snap >/dev/null 2>&1; then
  for _ in 1 2 3 4 5; do
    snaps=$(snap list 2>/dev/null | awk 'NR > 1 { r = ($1 == "snapd") ? 2 : ($1 ~ /^(core[0-9]*|bare)$/) ? 1 : 0; print r, $1 }' | sort -k1,1n -k2 | awk '{ print $2 }' || true)
    [ -z "$snaps" ] && break
    for s in $snaps; do
      snap remove --purge "$s" || true
    done
  done
  apt_get purge -y snapd
  rm -rf /snap /var/snap /var/lib/snapd /var/cache/snapd /root/snap /home/*/snap
elif [ "${SPOTLANE_CLOUD}" = "aws" ] && [ "${AWS_REMOVE_SSM_AGENT}" = "true" ] && command -v snap >/dev/null 2>&1; then
  if snap list amazon-ssm-agent >/dev/null 2>&1; then
    snap remove --purge amazon-ssm-agent
  fi
fi
if [ "${SPOTLANE_CLOUD}" = "aws" ] && [ "${AWS_REMOVE_SSM_AGENT}" = "true" ] && dpkg -s amazon-ssm-agent >/dev/null 2>&1; then
  apt_get purge -y amazon-ssm-agent
fi

apt_get update
if [ "${APT_UPGRADE}" = "true" ]; then
  apt_get dist-upgrade -y
fi
