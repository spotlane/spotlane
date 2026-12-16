#!/usr/bin/env bash
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive

apt_get() {
  apt-get -o DPkg::Lock::Timeout=600 "$@"
}

. /etc/os-release

version_of() {
  "$@" 2>/dev/null | head -n1 || true
}

jq -n \
  --arg name "${SPOTLANE_IMAGE_NAME}" \
  --arg version "${SPOTLANE_IMAGE_VERSION}" \
  --arg cloud "${SPOTLANE_CLOUD}" \
  --arg arch "${SPOTLANE_ARCH}" \
  --arg ubuntu "${VERSION_ID}" \
  --arg kernel "$(find /lib/modules -mindepth 1 -maxdepth 1 -printf "%f\n" | sort -V | tail -n1)" \
  --arg built "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --arg spotlane "$(version_of /usr/local/bin/spotlane version)" \
  --arg docker "$(version_of docker --version)" \
  --arg buildx "$(version_of docker buildx version)" \
  --arg compose "$(version_of docker compose version)" \
  --arg node "$(version_of node --version)" \
  --arg python "$(version_of python3 --version)" \
  --arg git "$(version_of git --version)" \
  --arg gitlabRunner "$(version_of gitlab-runner --version)" \
  --arg buildkiteAgent "$(version_of buildkite-agent --version)" \
  --arg gpuDriver "$(if [ "${GPU_FLAVOR}" = "true" ]; then modinfo -k "$(uname -r)" -F version nvidia 2>/dev/null || true; fi)" \
  --arg containerToolkit "$(if [ "${GPU_FLAVOR}" = "true" ]; then version_of nvidia-ctk --version; fi)" \
  --arg githubRunner "${GITHUB_RUNNER_VERSION}" \
  --arg githubRunnerCached "${GITHUB_RUNNER_PREFETCH}" \
  '{name: $name, version: $version, cloud: $cloud, arch: $arch, ubuntu: $ubuntu, kernel: $kernel, built: $built,
    tools: {spotlane: $spotlane, docker: $docker, buildx: $buildx, compose: $compose, node: $node, python: $python,
            git: $git, gitlabRunner: $gitlabRunner, buildkiteAgent: $buildkiteAgent,
            githubRunner: (if $githubRunnerCached == "true" then $githubRunner else "" end)}}
    + (if $gpuDriver == "" then {} else {gpuDriver: $gpuDriver, containerToolkit: $containerToolkit} end)' \
  >/etc/spotlane/image.json
chmod 0644 /etc/spotlane/image.json
cat /etc/spotlane/image.json

systemctl stop docker.service docker.socket containerd.service >/dev/null 2>&1 || true

apt_get autoremove --purge -y
apt_get clean
rm -rf /var/lib/apt/lists/*

find /tmp /var/tmp -mindepth 1 -maxdepth 1 ! -name 'script_*.sh' -exec rm -rf {} +
rm -rf /root/.cache /home/*/.cache /root/.npm /home/*/.npm

if cloud-init clean --help 2>/dev/null | grep -q -- '--machine-id'; then
  cloud-init clean --logs --seed --machine-id
else
  cloud-init clean --logs --seed
  printf 'uninitialized\n' >/etc/machine-id
fi
rm -f /var/lib/dbus/machine-id
ln -sf /etc/machine-id /var/lib/dbus/machine-id
rm -f /var/lib/systemd/random-seed /var/lib/systemd/credential.secret

rm -rf /var/lib/dhcp/* 2>/dev/null || true

if [ "${SPOTLANE_CLOUD}" != "azure" ]; then
  rm -f /etc/ssh/ssh_host_*
  rm -f /root/.ssh/authorized_keys /home/*/.ssh/authorized_keys
fi

journalctl --rotate >/dev/null 2>&1 || true
journalctl --vacuum-time=1s >/dev/null 2>&1 || true
rm -rf /var/log/journal/*
find /var/log -type f \( -name '*.gz' -o -name '*.[0-9]' -o -name '*.old' \) -delete
find /var/log -type f -exec truncate -s 0 {} +

rm -f /root/.bash_history /home/*/.bash_history
fstrim -av >/dev/null 2>&1 || true
sync
