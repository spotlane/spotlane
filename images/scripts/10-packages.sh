#!/usr/bin/env bash
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive

apt_get() {
  apt-get -o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold "$@"
}

. /etc/os-release

case "${VERSION_CODENAME}" in
  noble) runner_deps=(libicu74 liblttng-ust1t64 libkrb5-3 zlib1g libssl3t64 libatomic1) ;;
  jammy) runner_deps=(libicu70 liblttng-ust1 libkrb5-3 zlib1g libssl3 libatomic1) ;;
  *)
    echo "unsupported Ubuntu release ${VERSION_CODENAME}" >&2
    exit 1
    ;;
esac

packages=(
  acl
  build-essential
  bzip2
  ca-certificates
  curl
  file
  git
  git-lfs
  gnupg
  gzip
  iproute2
  jq
  lsb-release
  openssh-client
  pkg-config
  python3
  python3-pip
  python3-venv
  rsync
  sudo
  tar
  unzip
  wget
  xz-utils
  zip
  zstd
)

apt_get update
apt_get install -y --no-install-recommends "${packages[@]}" "${runner_deps[@]}"

find /usr/share/doc -depth -type f ! -name copyright -delete
find /usr/share/doc -mindepth 1 -type d -empty -delete
rm -rf /usr/share/man/* /usr/share/info/* /usr/share/lintian/*

git lfs install --system --skip-repo
