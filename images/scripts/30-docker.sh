#!/usr/bin/env bash
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive

apt_get() {
  apt-get -o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold "$@"
}

docker_key_fpr=9DC858229FC7DD38854AE2D88D81803C0EBFCD88

. /etc/os-release
suffix="~ubuntu.${VERSION_ID}~${VERSION_CODENAME}"

install -d -m 0755 /etc/apt/keyrings
curl -fsSL --retry 5 https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc
chmod 0644 /etc/apt/keyrings/docker.asc
got=$(GNUPGHOME=$(mktemp -d) gpg --show-keys --with-colons /etc/apt/keyrings/docker.asc | awk -F: '$1 == "pub" { getline; print $10; exit }')
if [ "$got" != "$docker_key_fpr" ]; then
  echo "docker apt key fingerprint $got, want $docker_key_fpr" >&2
  exit 1
fi

cat >/etc/apt/sources.list.d/docker.sources <<EOF
Types: deb
URIs: https://download.docker.com/linux/ubuntu
Suites: ${VERSION_CODENAME}
Components: stable
Architectures: $(dpkg --print-architecture)
Signed-By: /etc/apt/keyrings/docker.asc
EOF

apt_get update
apt_get install -y --no-install-recommends \
  "docker-ce=5:${DOCKER_VERSION}-1${suffix}" \
  "docker-ce-cli=5:${DOCKER_VERSION}-1${suffix}" \
  "containerd.io=${CONTAINERD_VERSION}${suffix}" \
  "docker-buildx-plugin=${BUILDX_VERSION}-1${suffix}" \
  "docker-compose-plugin=${COMPOSE_VERSION}-1${suffix}"

usermod -aG docker runner

if [ "${DOCKER_SOCKET_ACTIVATION}" = "true" ]; then
  systemctl disable docker.service containerd.service
  systemctl enable docker.socket
else
  systemctl enable docker.service containerd.service
fi

docker version
docker buildx version
docker compose version
