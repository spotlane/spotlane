#!/usr/bin/env bash
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive

if [ "${GPU_FLAVOR}" != "true" ]; then
  exit 0
fi

if [ "${SPOTLANE_ARCH}" != "x64" ]; then
  echo "the GPU flavor is x64 only" >&2
  exit 1
fi

apt_get() {
  apt-get -o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold "$@"
}

cuda_key_fpr=EB693B3035CD5710E231E123A4B469963BF863CC
toolkit_key_fpr=C95B321B61E88C1809C4F759DDCAE044F796ECB0

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

add_repo() {
  local name="$1" key_url="$2" want="$3" line="$4" got
  curl -fsSL --retry 5 "$key_url" -o "$tmp/$name.key"
  got=$(GNUPGHOME="$tmp" gpg --show-keys --with-colons "$tmp/$name.key" | awk -F: '$1 == "pub" { getline; print $10; exit }')
  if [ "$got" != "$want" ]; then
    echo "$name apt key fingerprint $got, want $want" >&2
    exit 1
  fi
  if head -c 64 "$tmp/$name.key" | grep -q 'BEGIN PGP'; then
    GNUPGHOME="$tmp" gpg --batch --yes --dearmor -o "/usr/share/keyrings/$name.gpg" "$tmp/$name.key"
  else
    install -o root -g root -m 0644 "$tmp/$name.key" "/usr/share/keyrings/$name.gpg"
  fi
  chmod 0644 "/usr/share/keyrings/$name.gpg"
  echo "deb [signed-by=/usr/share/keyrings/$name.gpg] $line" >"/etc/apt/sources.list.d/$name.list"
}

kernel=$(uname -r)
add_repo nvidia-container-toolkit https://nvidia.github.io/libnvidia-container/gpgkey "$toolkit_key_fpr" \
  "https://nvidia.github.io/libnvidia-container/stable/deb/${SPOTLANE_DEB_ARCH} /"

driver=repo
if [ "${SPOTLANE_CLOUD}" = "azure" ] && [ "${AZURE_GPU_DRIVER}" = "grid" ]; then
  driver=grid
fi

if [ "$driver" = "grid" ]; then
  apt_get update
  apt_get install -y --no-install-recommends "linux-headers-${kernel}" dkms build-essential
  curl -fsSL --retry 5 "${AZURE_GRID_DRIVER_URL}" -o "$tmp/grid.run"
  echo "${AZURE_GRID_DRIVER_SHA256}  $tmp/grid.run" | sha256sum --check --strict -
  sh "$tmp/grid.run" --silent --dkms --kernel-module-type=open
  install -o root -g root -m 0644 /etc/nvidia/gridd.conf.template /etc/nvidia/gridd.conf
  sed -i '/^FeatureType=0/d' /etc/nvidia/gridd.conf
  printf 'IgnoreSP=FALSE\nEnableUI=FALSE\n' >>/etc/nvidia/gridd.conf
else
  add_repo nvidia-cuda https://developer.download.nvidia.com/compute/cuda/repos/ubuntu2404/x86_64/cuda-archive-keyring.gpg \
    "$cuda_key_fpr" "https://developer.download.nvidia.com/compute/cuda/repos/ubuntu2404/x86_64/ /"
  apt_get update
  apt_get install -y --no-install-recommends "linux-headers-${kernel}" "nvidia-driver-pinning-${NVIDIA_DRIVER_VERSION}"
  apt_get install -y --no-install-recommends \
    "nvidia-dkms-${NVIDIA_DRIVER_BRANCH}-open" \
    "libnvidia-compute-${NVIDIA_DRIVER_BRANCH}" \
    nvidia-persistenced \
    nvidia-modprobe \
    "nvidia-fabricmanager=${NVIDIA_DRIVER_VERSION}-1ubuntu1"
  install -d -m 0755 /etc/systemd/system/nvidia-fabricmanager.service.d
  printf '[Unit]\nConditionPathExistsGlob=/proc/driver/nvidia-nvswitch/devices/*\n' \
    >/etc/systemd/system/nvidia-fabricmanager.service.d/60-spotlane.conf
  systemctl daemon-reload
  systemctl enable nvidia-fabricmanager.service
fi

if ! dkms status -k "$kernel" | grep -q '^nvidia.*installed'; then
  echo "the NVIDIA kernel module was not built for $kernel" >&2
  dkms status >&2
  exit 1
fi
command -v nvidia-smi >/dev/null

printf 'blacklist nouveau\noptions nouveau modeset=0\n' >/etc/modprobe.d/60-spotlane-nouveau.conf
update-initramfs -u -k "$kernel"

apt_get install -y --no-install-recommends \
  "nvidia-container-toolkit=${NVIDIA_CONTAINER_TOOLKIT_VERSION}" \
  "nvidia-container-toolkit-base=${NVIDIA_CONTAINER_TOOLKIT_VERSION}" \
  "libnvidia-container-tools=${NVIDIA_CONTAINER_TOOLKIT_VERSION}" \
  "libnvidia-container1=${NVIDIA_CONTAINER_TOOLKIT_VERSION}"
nvidia-ctk runtime configure --runtime=docker
jq -e '.runtimes.nvidia' /etc/docker/daemon.json >/dev/null

if [ "${GPU_VERIFY}" != "true" ]; then
  echo "GPU_VERIFY is off: the driver was built but never loaded" >&2
  exit 0
fi
if ! grep -qsi '^0x10de' /sys/bus/pci/devices/*/vendor; then
  echo "the build VM has no NVIDIA device; use a GPU machine type or set gpu_verify=false" >&2
  exit 1
fi
if [ -d /sys/module/nouveau ]; then
  rmmod nouveau
fi
modprobe nvidia
nvidia-smi
loaded=$(nvidia-smi --query-gpu=driver_version --format=csv,noheader | head -n1)
if [ "$driver" = "repo" ] && [ "$loaded" != "${NVIDIA_DRIVER_VERSION}" ]; then
  echo "driver $loaded is loaded, want ${NVIDIA_DRIVER_VERSION}" >&2
  exit 1
fi
systemctl restart docker.service
docker run --rm --gpus all "${GPU_VERIFY_IMAGE}" nvidia-smi
docker image rm "${GPU_VERIFY_IMAGE}" >/dev/null
