# images

Packer templates for the builtin runner images (`pkg/config` `builtinImages`):

| Image | Base | Clouds |
|---|---|---|
| `ubuntu24-full-x64` | Ubuntu 24.04 LTS server, amd64 | AWS, GCP, Azure |
| `ubuntu24-full-arm64` | Ubuntu 24.04 LTS server, arm64 | AWS, GCP, Azure |
| `ubuntu22-full-x64` | Ubuntu 22.04 LTS server, amd64 | AWS, GCP, Azure |
| `ubuntu22-full-arm64` | Ubuntu 22.04 LTS server, arm64 | AWS, GCP, Azure |
| `ubuntu24-gpu-x64` | Ubuntu 24.04 LTS server, amd64, NVIDIA driver | AWS, GCP, Azure |
| `windows25-full-x64` | Windows Server 2025 Datacenter, amd64 | AWS, GCP, Azure |

One definition (`packer/`) builds all three clouds. The variant is chosen by
`vars/<image>.pkrvars.hcl` (`ubuntu_release` or `windows_release`, `arch`, `flavor`). The GPU and
Windows images are opt-in everywhere because they need a more expensive build VM; see
[GPU image](#gpu-image) and [Windows image](#windows-image).

On boot the cloud runs the Spotlane user data (cloud-init on AWS and Azure, the GCP guest
environment's `startup-script` on GCP). It writes the job token and execs
`/usr/local/bin/spotlane agent` (see `pkg/agent/README.md`).

## Layout

```
packer/plugins.pkr.hcl     pinned plugins (amazon 1.8.4, googlecompute 1.2.9, azure 2.6.5)
packer/variables.pkr.hcl   all knobs, tool versions and checksums
packer/locals.pkr.hcl      base image selection per release/arch/cloud, names, tags
packer/sources.pkr.hcl     amazon-ebs, googlecompute, azure-arm
packer/gpu.pkr.hcl         GPU flavor: build VM types, driver versions, verification switch
packer/windows.pkr.hcl     Windows: variables, the three sources, provisioning order
packer/build.pkr.hcl       Linux provisioning order, Azure deprovision, manifest post-processor
scripts/*.sh               Linux provisioning, run as root in order
scripts/windows/*.ps1      Windows provisioning, run as administrator in order
tools/parse-powershell.sh  parses the PowerShell scripts (needs pwsh; required in CI)
tools/manifest2images.py   Packer manifest -> server.yaml images: map
vars/                      per-image var files, cloud.example.pkrvars.hcl
```

## Build

Requirements: Packer >= 1.11, Go (same as the repo), Python 3 (stdlib only), shellcheck for
`make lint`.

```sh
cd images
cp vars/cloud.example.pkrvars.hcl vars/cloud.pkrvars.hcl   # edit: project, regions, gallery
make init
make check                                                  # fmt -check, validate -syntax-only, shellcheck
make build IMAGE=ubuntu24-full-x64 CLOUD=aws                # CLOUD=aws|gcp|azure|all|aws,gcp
make build-all IMAGES="ubuntu24-full-x64 ubuntu24-full-arm64" CLOUD=all
make build IMAGE=ubuntu24-gpu-x64 CLOUD=gcp                 # needs GPU quota
make build IMAGE=windows25-full-x64 CLOUD=aws
make images-yaml                                            # prints the images: map
```

`make build` first runs the root `make cross-<amd64|arm64>` (static
`CGO_ENABLED=0 GOOS=linux`, `-trimpath`, same ldflags as `make build`; `make cross` builds both
into `bin/spotlane-linux-<arch>`), copies the binary to `build/spotlane-linux-<arch>` and writes
its SHA-256. Packer uploads the binary and
`20-spotlane.sh` refuses to install it unless the checksum matches. Every downloaded artifact is
checked the same way (pinned SHA-256 or pinned signing-key fingerprint).

`vars/cloud.pkrvars.hcl` is used automatically if present (`CLOUD_VARS=` to change). Credentials
come from the standard environment of each plugin: AWS SDK chain, Google ADC, Azure service
principal (`ARM_CLIENT_ID`, `ARM_CLIENT_SECRET`, `ARM_TENANT_ID`, `ARM_SUBSCRIPTION_ID`) or the
Azure CLI login when `ARM_CLIENT_ID` is empty.

Build sequence (`packer/build.pkr.hcl`):

1. `00-prepare.sh`: wait for cloud-init, disable/mask apt and maintenance timers, purge
   `unattended-upgrades`, remove snaps and snapd, `apt-get dist-upgrade`.
2. Reboot if `/var/run/reboot-required` (new kernel), so `autoremove` later drops the old one.
   The binary is uploaded to `/tmp/spotlane` only after this step, because `/tmp` is cleared at boot.
3. `10-packages.sh` toolchain and actions/runner .NET dependencies.
4. `20-spotlane.sh` binary, `runner` user, directories, sshd and journald drop-ins.
5. `30-docker.sh`, `35-nvidia.sh` (does nothing unless `flavor = "gpu"`), `40-node.sh`,
   `50-ci-runners.sh`.
6. `60-cloud.sh` per-cloud checks.
7. `90-cleanup.sh` writes `/etc/spotlane/image.json`, cleans apt, logs, cloud-init state,
   machine-id, SSH host keys and authorized keys.
8. Azure only: `waagent -force -deprovision+user` (generalize).
9. `manifest` post-processor appends to `build/manifest.json`.

## In-account builds

Installers build these images in the operator's own account; Spotlane hosts no runner images.
Each release publishes `ghcr.io/spotlane/spotlane-image-builder` (linux/amd64): Packer 1.16.3
with the pinned plugins, these templates, the release's linux and windows/amd64 `spotlane` binaries, the AWS CLI
and the Azure CLI. `deploy/scripts/pin-release.sh` pins its digest into every installer, next
to the server image.

| Cloud | Runs in | Starts on install/upgrade | Weekly rebuild | Reference the server uses |
|---|---|---|---|---|
| GCP | Cloud Run job | `start_execution_token` from the builder digest | Cloud Scheduler | image family `projects/P/global/images/family/spotlane-<image>` |
| AWS | CodeBuild project | custom resource calling `StartBuild` | EventBridge Scheduler | SSM parameter `<prefix>images/<image>` |
| Azure | Container Apps job | deployment script running `az containerapp job start` | job cron trigger | gallery image definition id (latest version) |

`builder/run.sh` is the entry point. It builds every image in `SPOTLANE_IMAGES` in parallel,
publishes the AWS SSM parameters, and prunes older images it built itself (label/tag
`spotlane-builder=installer`), keeping `SPOTLANE_KEEP` (default 3) per image. Inputs:

| Variable | Meaning |
|---|---|
| `SPOTLANE_CLOUD` | `aws`, `gcp` or `azure` |
| `SPOTLANE_IMAGES` | space-separated image names, default `ubuntu24-full-x64 ubuntu24-full-arm64`; add `ubuntu24-gpu-x64` or `windows25-full-x64` to opt in |
| `SPOTLANE_KEEP` | images kept per name |
| `SPOTLANE_AWS_PARAMETER_PREFIX` | SSM path for the AMI parameters, default `/spotlane/images` |
| `PKR_VAR_<name>` | any Packer variable from `packer/variables.pkr.hcl` |

Packer's azure-arm managed identity support only talks to the VM metadata endpoint, which
Container Apps does not provide (hashicorp/packer-plugin-azure#411). On Azure the script signs
the Azure CLI in with the job's identity (`az login --identity`) and Packer uses CLI auth.

## Base images

| Cloud | Reference | Source |
|---|---|---|
| AWS | owner `099720109477` (Canonical), name `ubuntu/images/hvm-ssd-gp3/ubuntu-noble-24.04-<amd64\|arm64>-server-*` (22.04: `hvm-ssd/ubuntu-jammy-22.04-…`), newest by creation date | https://documentation.ubuntu.com/aws/aws-how-to/instances/find-ubuntu-images/ |
| GCP | project `ubuntu-os-cloud`, family `ubuntu-2404-lts-amd64`, `ubuntu-2404-lts-arm64`, `ubuntu-2204-lts`, `ubuntu-2204-lts-arm64` | https://cloud.google.com/compute/docs/images/os-details |
| Azure | `Canonical:ubuntu-24_04-lts:server` / `server-arm64` (Gen2), 22.04 `Canonical:ubuntu-22_04-lts:server` / `server-arm64` | https://documentation.ubuntu.com/azure/azure-how-to/instances/find-ubuntu-images/ |

The 22.04 AMI name uses `hvm-ssd`; Canonical's page lists both `ssd-gp3` and `ssd` volume
prefixes without saying which releases have which, so check `describe-images` once before the
first 22.04 build and change `aws_volume_path` in `locals.pkr.hcl` if gp3 AMIs exist for jammy.

## Toolchain ("full")

Chosen to cover what most workflows on GitHub-hosted Ubuntu runners actually call without a
`setup-*` action (https://github.com/actions/runner-images/blob/main/images/ubuntu/Ubuntu2404-Readme.md),
while leaving out the multi-GB SDK set (Java, .NET, Go, Ruby, PHP, Android, browsers, cloud
CLIs). Those are fetched per job by `actions/setup-*` into the runner tool cache.

| Component | Version (variable) | Source | Approx. size added |
|---|---|---|---|
| git, git-lfs, build-essential, pkg-config, jq, curl, wget, unzip, zip, xz, zstd, rsync, python3 + pip + venv, openssh-client, acl, sudo | Ubuntu archive at build time | apt, `--no-install-recommends` | ~300 MB (estimate) |
| actions/runner deps: libicu, liblttng-ust, libkrb5-3, zlib1g, libssl3, libatomic1 | Ubuntu archive | apt (https://github.com/actions/runner/blob/main/docs/start/envlinux.md) | ~40 MB (estimate) |
| Docker Engine, containerd, buildx, compose | `docker_version` 29.10.1, `containerd_version` 2.4.2-4, `buildx_version` 0.39.1, `compose_version` 5.8.1 | download.docker.com apt repo, key fingerprint `9DC8 5822 9FC7 DD38 854A E2D8 8D81 803C 0EBF CD88` (https://docs.docker.com/engine/install/ubuntu/) | 343 MB (sum of `Installed-Size`, noble amd64) |
| Node.js LTS | `node_version` 26.14.0, `node_sha256` | nodejs.org official linux tarball, SHA-256 from `SHASUMS256.txt` | ~35 MB download, ~190 MB unpacked (estimate) |
| gitlab-runner (binary only, not registered, no service) | `gitlab_runner_version` 19.6.2, `gitlab_runner_sha256` | official binary from `gitlab-runner-downloads` (https://docs.gitlab.com/runner/install/linux-manually/) | 145 MB |
| buildkite-agent (no token, service disabled, config for the `runner` user) | `buildkite_agent_version` 4.15.0-15661 | apt.buildkite.com stable, key `32A37959C2FA5C3C99EFBC32A79206696452D198` (https://buildkite.com/docs/agent/ubuntu) | 72 MB |
| actions/runner tarball cache | `github_runner_version` 2.338.2, `github_runner_sha256` | github.com/actions/runner releases | 228 MB x64, 140 MB arm64 |

Removed: all snaps and snapd, `unattended-upgrades`, man pages, info pages and `/usr/share/doc`
(except copyright files, enforced for later installs by `/etc/dpkg/dpkg.cfg.d/01-spotlane-nodoc`),
apt lists and caches (`apt-get update` is needed before `apt-get install` in a job, as with any
fresh VM).

Why these choices:

- Docker Engine from Docker's repo rather than Ubuntu's `docker.io`: buildx and the compose
  plugin are only packaged there, and versions match what workflows expect from GitHub-hosted
  runners. `docker-ce-rootless-extras` (a recommend) is skipped.
- gitlab-runner as the official binary instead of the apt package: the `gitlab-runner` deb
  hard-depends on `gitlab-runner-helper-images` (≈538 MB installed), and GitLab Runner downloads
  a missing helper image on demand
  (https://docs.gitlab.com/runner/install/linux-repository/, "Helper images package"). The deb's
  post-install also creates a `gitlab-runner` user and service that would start at every boot.
  The server runs `gitlab-runner run-single`, which only needs the binary. As a non-root user
  with the shell executor it builds in `<cwd>/builds`, i.e. `/var/lib/spotlane/work/builds`.
- buildkite-agent's packaged `/etc/buildkite-agent/buildkite-agent.cfg` is `0600
  buildkite-agent` with `build-path=/var/lib/buildkite-agent/builds`, so `buildkite-agent start`
  run by the agent as `runner` exits with "loading config file: … permission denied". It is
  replaced by a `0644 root` file without a token (the server passes `BUILDKITE_AGENT_TOKEN`)
  that puts `build-path` and `plugins-path` under `/var/lib/spotlane/work/buildkite`, which the
  agent chowns to `runner` before the job (https://buildkite.com/docs/agent/v3/configuration).
- Node from the official tarball rather than NodeSource or Ubuntu: one pinned, checksummed
  artifact per arch, no extra apt repo. The runner ships its own Node for JavaScript actions;
  the system Node is for user build steps.
- Versions are pinned so a rebuild is reproducible and an upgrade is a reviewed diff. To bump:
  update the variable and the matching SHA-256 from the vendor's published checksums
  (Node `SHASUMS256.txt`, GitLab `release.sha256`, actions/runner release notes).

Size: the Ubuntu cloud images use about 2–2.5 GB of their disk; this image adds roughly
1.3 GB (x64) before the cleanup savings. Default disks: AWS 10 GiB gp3, GCP 10 GB pd-balanced,
Azure inherits the Canonical 30 GiB OS disk. Runner pools must request at least that size.
Measure with `df -h /` on a test VM after the first build; the numbers above are estimates
except where the package metadata gives them.

## Users, directories, boot

- `runner` user: home `/home/runner`, password locked, `DenyUsers runner` for sshd, member of
  `docker`, passwordless sudo when `runner_sudo = true` (default, as on GitHub-hosted runners).
  `/home/runner/.bash_logout` from `/etc/skel` is removed: its `clear_console` fails without a
  terminal and makes every GitLab shell-executor job fail in "prepare environment"
  (https://docs.gitlab.com/runner/shells/#shell-profile-loading).
- `/var/lib/spotlane/work` (agent default work dir), owned by `runner`.
- `/var/cache/spotlane/runner/<sha256>`: prefetched actions/runner tarball.
- `/etc/spotlane/image.json`: image name, version, cloud, kernel and tool versions.
- sshd: no root login, no password or keyboard-interactive auth.
- journald: `Storage=volatile`, `RuntimeMaxUse=64M` (no journal writes to disk on a VM that
  lives for one job).
- Disabled and masked: `apt-daily{,-upgrade}.{timer,service}`, `unattended-upgrades`,
  `motd-news`, `man-db`, `update-notifier-*`, `ua-timer`, `esm-cache`, `apt-news`, `e2scrub_*`,
  `fstrim.timer`, `dpkg-db-backup`. The apt timers can start `apt-get update` and unattended
  upgrades shortly after boot and hold the dpkg lock that job steps need
  (https://documentation.ubuntu.com/server/how-to/software/automatic-updates/). Updates are
  applied at image build time instead; rebuild the images regularly (weekly is a reasonable
  default) to pick up security fixes.
- Docker is socket-activated (`docker_socket_activation = true`): `docker.service` and
  `containerd.service` are disabled, `docker.socket` is enabled, so dockerd starts on the first
  Docker API call instead of during every boot
  (https://docs.docker.com/engine/install/linux-postinstall/ covers enabling and disabling
  these units). Jobs that never use Docker never pay for it.
- cloud-init is kept, including the cloud-specific datasource configuration of the Canonical
  image. `cloud-init clean --logs --seed --machine-id` resets it so the next boot is a first
  boot (https://docs.cloud-init.io/en/latest/reference/cli.html).

## GPU image

`ubuntu24-gpu-x64` is the full image plus the NVIDIA driver and the NVIDIA Container Toolkit. The
server uses it by default for `gpu=N` jobs on Linux x64. There is no CUDA toolkit: the driver
carries the CUDA driver API, and frameworks and CUDA containers bring their own runtime, so the
several GB of toolkit would serve only jobs that compile CUDA code on the host.

| Component | Version | Source |
|---|---|---|
| Driver, open kernel modules (DKMS), compute packages only | branch 580, `nvidia_driver_version` 580.196.11 | NVIDIA CUDA apt repository, key `EB693B3035CD5710E231E123A4B469963BF863CC`, version held by `nvidia-driver-pinning-<version>` (https://docs.nvidia.com/datacenter/tesla/driver-installation-guide/ubuntu.html) |
| Fabric Manager | same as the driver | same repository; starts only when the VM has NVSwitch devices |
| Container Toolkit | `nvidia_container_toolkit_version` 1.20.3-1 | `nvidia.github.io/libnvidia-container`, key `C95B321B61E88C1809C4F759DDCAE044F796ECB0` (https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html) |

The `nvidia` runtime is registered in Docker but is not the default: use `docker run --gpus all`.

Open kernel modules need a Turing or newer GPU. T4, A10G, L4, A100, H100 and the newer ones are
covered. K80, M60, P4, P100 and V100 are not, and the server does not offer them to this image.

Azure has two drivers (https://learn.microsoft.com/en-us/azure/virtual-machines/linux/n-series-driver-setup).
`azure_gpu_driver` picks one per image and must match `clouds.azure.gpuDriver` on the server:

| Value | Driver | Sizes |
|---|---|---|
| `cuda` (default) | the one above | NCasT4_v3, NC_A100_v4, NCads_H100_v5 |
| `grid` | GRID 580.178.04, redistributed by Microsoft, pinned by SHA-256 | NCasT4_v3, NVadsA10_v5, NCv6 |

AWS G6f and Gr6f (fractional GPUs) need a GRID driver and G4ad has AMD GPUs, so neither is offered
(https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/install-nvidia-driver.html).

Verification: the build VM has a T4 (`g4dn.xlarge`, `n1-standard-4` with `nvidia-tesla-t4`,
`Standard_NC4as_T4_v3`). `35-nvidia.sh` checks that DKMS built the module for the running kernel,
loads it, runs `nvidia-smi`, compares the version, and runs `nvidia-smi` in a container with
`--gpus all`. Any failure fails the build, and so does a build VM without a GPU.
`gpu_verify = false` allows a build VM without a GPU; then only the DKMS build is checked.

The modules are not signed for Secure Boot. GPU builds ignore `gcp_shielded_vm`, and GPU runners
cannot use Secure Boot. The GCP root disk is 40 GB, the documented minimum with attached GPUs
(https://docs.cloud.google.com/compute/docs/gpus/create-gpu-vm-general-purpose).

Quota for the build: AWS "Running On-Demand G and VT instances" (4 vCPU), GCP `NVIDIA_T4_GPUS` in
the region and `GPUS_ALL_REGIONS`, Azure "Standard NCASv3_T4 Family" (4 vCPU). `gcp_zone` must
offer T4.

## Windows image

`windows25-full-x64` holds Docker Engine (Windows containers), Git with Git LFS and bash,
PowerShell 7, Python, Node.js, 7-Zip, jq, gitlab-runner, buildkite-agent, the prefetched GitHub
runner and the agent. Downloads are pinned by SHA-256 in `packer/windows.pkr.hcl`. Visual Studio
Build Tools, SDKs and container base images are not included: they add tens of GB, and
`actions/setup-*` or a job step can install them.

| Cloud | Base image | Connection | Generalized with |
|---|---|---|---|
| AWS | owner `amazon`, `Windows_Server-2025-English-Full-Base-*` | WinRM over HTTPS, enabled by user data | not generalized: `EC2Launch.exe reset --clean`, or `sysprep --clean` with `aws_windows_generalize=true` (https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/ec2launch-v2-settings.html) |
| GCP | `windows-cloud`, family `windows-2025` | WinRM over HTTPS, password reset through the guest agent | `GCESysprep -NoShutdown` (https://docs.cloud.google.com/compute/docs/instances/windows/creating-windows-os-image) |
| Azure | `MicrosoftWindowsServer:WindowsServer:2025-datacenter-g2` (`azure_windows_sku`) | WinRM over HTTPS, enabled by a custom script | `Sysprep /oobe /generalize /mode:vm` (https://learn.microsoft.com/en-us/azure/virtual-machines/windows/prepare-for-upload-vhd-image) |

- The WinRM listener uses a throwaway self-signed certificate, so Packer skips certificate
  validation. Open `tcp:5986` only from the build host.
- Packer uploads the agent in about 2,000 WinRM operations, and Windows counts finished operations
  against `MaxConcurrentOperationsPerUser` (1500) for a while. From a host close to the VM, such as
  the in-account builder, the upload failed with `Couldn't create shell` at about three quarters, so
  the first step of the build lifts that quota.
- `C:\Program Files\Spotlane\spotlane.exe` is the agent, `C:\spotlane\work` the work directory,
  `C:\spotlane\cache\runner` the runner cache and `C:\spotlane\image.json` the image description.
- Windows Update is off. Updates arrive with the next image build from a newer base image.
- AWS: the image skips sysprep, so the first boot has no specialize and OOBE phases. All VMs of one
  image then share a machine SID and computer name and cannot authenticate to each other over
  Windows protocols. See [docs/WINDOWS_BOOT.md](../docs/WINDOWS_BOOT.md) for the reasons, the costs
  and the measurements; `tools/boot-report.ps1` prints the boot phases of a VM.
- GCP: Packer connects as the local administrator `packer_user`. Deleting the account during the
  build could cut Packer's own session, so `99-generalize.ps1` puts the deletion first in the `SetupComplete.cmd` that
  `GCESysprep` writes. Windows runs it as SYSTEM on first boot, before any startup script.
- AWS: EC2Launch sets a random Administrator password on first boot (`setAdminAccount: random`),
  and the SSM Agent is disabled.
- Azure stores custom data in `C:\AzureData\CustomData.bin` and does not run it
  (https://learn.microsoft.com/en-us/azure/virtual-machines/custom-data). The scheduled task
  "Spotlane user data" runs as SYSTEM at startup, waits until setup is complete and the file ends
  with `# spotlane-user-data-end`, then runs it. A Custom Script Extension would have put a second
  long-running operation and another copy of the token into every launch.
- Disks: 60 GB on AWS and GCP, 127 GiB on Azure (the marketplace disk). The server asks for at
  least 128 GiB for every Windows job.
- The Windows licence is part of the VM price on all three clouds, for build VMs too.
- Microsoft's terms apply to images of Windows Server; keep them in your own account.

Extra permissions for a Windows build: AWS `ec2:GetPasswordData`, GCP
`compute.instances.getSerialPortOutput` (Packer reads the generated password from the serial
port). Azure needs nothing more, because the build uses no Key Vault.

Not tested without a live build: see [Validation](#validation).

## Per-cloud decisions

### AWS

- IMDSv2 required on the build instance and on instances launched from the AMI
  (`imds_support = "v2.0"`); the agent only uses IMDSv2.
- ENA and NVMe drivers: present in the Ubuntu AWS kernel; `60-cloud.sh` fails the build if the
  running kernel has no `ena` or `nvme` driver
  (https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/enhanced-networking-ena.html,
  https://docs.aws.amazon.com/ebs/latest/userguide/nvme-ebs-volumes.html). `ena_support = true`
  is set on the AMI.
- SSM Agent: preinstalled on Ubuntu Server AMIs
  (https://docs.aws.amazon.com/systems-manager/latest/userguide/ami-preinstalled-agent.html).
  Removed by default (`aws_remove_ssm_agent`, and also by `purge_snapd`): runner VMs live for a
  single job, Spotlane does not use SSM, and an unused agent still starts at boot, polls the
  SSM endpoints and is one more privileged service. Set both variables to `false` to keep it.
- Snapshot restore is lazy: blocks of a volume created from an AMI snapshot are fetched from S3
  on first read (https://docs.aws.amazon.com/ebs/latest/userguide/ebs-initialize.html). Keeping
  the image small also keeps first-read latency down; fast snapshot restore removes it but is
  billed per snapshot per AZ-hour, so it is not enabled.

### GCP

- Guest environment (`google-guest-agent`) is part of the Ubuntu GCE image and is required:
  Spotlane passes user data as the `startup-script` metadata key, which the guest environment
  runs (https://cloud.google.com/compute/docs/images/guest-environment,
  https://cloud.google.com/compute/docs/instances/startup-scripts/linux). `60-cloud.sh` checks
  the package and keeps its units enabled.
- gVNIC (`gve`) and virtio-net drivers are checked
  (https://cloud.google.com/compute/docs/networking/using-gvnic).
- `block-project-ssh-keys` is set on the build VM so project-wide keys are not added to the
  image. The `packer` user created by the guest agent stays (without authorized keys).
- Arm64 builds use `t2a-standard-2` in `us-central1-a`; change `gcp_zone` if T2A is not offered
  in your zone. Where it is not (e.g. `us-west1`), set `gcp_machine_type` to an Axion type such as
  `{ x64 = "e2-standard-2", arm64 = "c4a-standard-4" }`. C4, C4A, C4D, N4 and N4A take only
  Hyperdisk, so their build VMs boot from `hyperdisk-balanced`; `gcp_disk_type` overrides the
  disk type per architecture.
- Locked-down organizations: the build VM is an ordinary VM, so folder or organization policies
  apply to it. Options, all off by default:

  | Policy | Variables |
  |---|---|
  | `constraints/compute.requireOsLogin` | `gcp_use_os_login = true`: Packer connects with OS Login instead of a metadata SSH key; the build identity needs `roles/compute.osAdminLogin` |
  | `constraints/compute.vmExternalIpAccess` | `gcp_omit_external_ip = true` (sets `use_internal_ip`, which Packer requires with it); Packer then needs a route to the VM: `gcp_use_iap = true` (IAP TCP forwarding, firewall rule from `35.235.240.0/20` on `tcp:22`, `roles/iap.tunnelResourceAccessor`) or a build host inside the VPC. The VM needs Cloud NAT to download packages |
  | `compute.skipDefaultNetworkCreation`, Shared VPC | `gcp_subnetwork` plus `gcp_network_project_id` (host project) |
  | `constraints/compute.requireShieldedVm` | `gcp_shielded_vm = true`: Secure Boot, vTPM and integrity monitoring on the build VM |
  | `gcp.resourceLocations` | `gcp_image_storage_locations = ["<region>"]` (the default `us` is a multi-region) |
  | `iam.disableServiceAccountKeyCreation` | authenticate Packer with Application Default Credentials from workload identity federation or an attached service account, never a key file; `gcp_service_account_email` picks the VM's identity |
  | `constraints/compute.trustedImageProjects` | allow `ubuntu-os-cloud` (source image) for the build project and the image project for runner projects |

  The runner VMs Spotlane starts never use SSH or metadata SSH keys: the agent starts from the
  `startup-script` metadata key, so `enable-oslogin=TRUE` does not affect them.

### Azure

- Provisioning on Canonical images is done by cloud-init, which also processes `customData`
  (https://learn.microsoft.com/en-us/azure/virtual-machines/linux/using-cloud-init). The Azure
  Linux agent (`walinuxagent`) stays installed and enabled for extension handling and fabric
  communication (https://learn.microsoft.com/en-us/azure/virtual-machines/extensions/agent-linux);
  `60-cloud.sh` prints its `Provisioning.*` settings. `hv_netvsc` and `hv_storvsc` are checked.
- The image is generalized with `waagent -force -deprovision+user`, as Packer's azure-arm docs
  show and https://learn.microsoft.com/en-us/azure/virtual-machines/generalize describes. That
  step also removes SSH host keys and the build user, so `90-cleanup.sh` skips those on Azure.
- Output goes to an Azure Compute Gallery image version (`shared_image_gallery_destination`),
  which is required for Arm64 and for cross-subscription sharing. Packer does not create the
  gallery or the image definition. Create them once per image name:

  ```sh
  az sig create -g spotlane-images -r spotlane
  az sig image-definition create -g spotlane-images -r spotlane -i ubuntu24-full-x64 \
    --publisher example --offer spotlane-runner --sku ubuntu24-full-x64 \
    --os-type Linux --os-state Generalized --hyper-v-generation V2 --architecture x64
  az sig image-definition create -g spotlane-images -r spotlane -i ubuntu24-full-arm64 \
    --publisher example --offer spotlane-runner --sku ubuntu24-full-arm64 \
    --os-type Linux --os-state Generalized --hyper-v-generation V2 --architecture Arm64
  ```

  (https://learn.microsoft.com/en-us/cli/azure/sig/image-definition,
  https://learn.microsoft.com/en-us/azure/virtual-machines/image-version)
- Image versions are `YYYY.MMDD.hhmm` (UTC build time) unless `azure_image_version` is set.

## Required permissions

| Cloud | Permissions | Docs |
|---|---|---|
| AWS | The EC2 actions in the Packer amazon plugin's minimal IAM policy (run/terminate instances, temporary key pair and security group, create/copy/register/modify AMIs and snapshots, tags). | https://developer.hashicorp.com/packer/integrations/hashicorp/amazon |
| GCP | `roles/compute.instanceAdmin.v1` and `roles/iam.serviceAccountUser` on the build project (plus `roles/compute.networkUser` on a Shared VPC host). | https://github.com/hashicorp/packer-plugin-googlecompute/blob/main/docs/README.md |
| Azure | Contributor on the subscription (Packer creates a temporary resource group), or Contributor on `azure_build_resource_group` plus write on the gallery's resource group. | https://developer.hashicorp.com/packer/integrations/hashicorp/azure/latest/components/builder/arm |

Use dedicated build identities, not personal credentials.

## Cost

Building: one small on-demand VM (2 vCPU) for the build, typically 10–20 minutes per image per
cloud, plus its temporary disk and public IP. Downloads during the build are ingress.

Storing (multiply by the current list price on each pricing page):

- AWS: EBS snapshots in the Standard tier are billed for the blocks stored, per GB-month, in
  every region the AMI is copied to (https://aws.amazon.com/ebs/pricing/). Each AMI here stores
  roughly 3–4 GB.
- GCP: custom image storage per GB-month, by storage location
  (https://cloud.google.com/compute/disks-image-pricing). One image serves all regions; a
  multi-region storage location (`us`, `eu`, `asia`) is the usual choice.
- Azure: the gallery is free; each replica is billed as a snapshot of the occupied size, per
  region and replica (https://learn.microsoft.com/en-us/azure/virtual-machines/azure-compute-gallery,
  Billing). Keep one replica per region.

With weekly rebuilds, deregister old AMIs and delete their snapshots, delete old GCP images
(the family keeps pointing at the newest) and old gallery versions; otherwise storage grows
linearly.

Run-time cost effects: socket-activated Docker and the disabled timers shorten boot. The
runner tarball cache avoids a ~140–230 MB download per GitHub job; in private subnets behind a
NAT gateway that download is billed as NAT data processing on every job.

## Sharing images with customer accounts

- AWS: grant launch permission to accounts, organizations or OUs (`aws_ami_users`,
  `aws_ami_org_arns`, `aws_ami_ou_arns`), or make the AMI public with `aws_ami_groups = ["all"]`
  (requires block public access for AMIs to be disabled in the account and region; encrypted
  AMIs cannot be public). Copy to every region customers use with `aws_copy_regions`
  (https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/sharing-amis.html,
  https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/sharingamis-intro.html,
  https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/block-public-access-to-amis.html,
  https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/CopyingAMIs.html). Launch permissions
  are per region and per AMI, so every rebuild needs the same sharing; Packer applies it to
  copies as well.
- GCP: grant `roles/compute.imageUser` on the image or on the image project to customer
  principals, or to `allAuthenticatedUsers` to make it public
  (https://cloud.google.com/compute/docs/images/managing-access-custom-images). Customers then
  reference `projects/<project>/global/images/<name>` or
  `projects/<project>/global/images/family/spotlane-<image>`.
- Azure: share the gallery with specific subscriptions or tenants (direct shared gallery,
  reference `/sharedGalleries/<unique name>/…`) or publish it as a community gallery visible to
  all Azure customers (reference `/communityGalleries/<public name>/…`)
  (https://learn.microsoft.com/en-us/azure/virtual-machines/share-gallery-direct,
  https://learn.microsoft.com/en-us/azure/virtual-machines/share-gallery-community). RBAC on the
  gallery works within the same tenant. Replicate versions to every region customers use
  (`azure_replication_regions`).

## server.yaml

`make images-yaml` (or `python3 -I tools/manifest2images.py build/manifest.json`) prints the
`images:` map that `ImageResolver` reads: per image, `aws/<region>` keys for every AMI copy, a
`gcp` key and an `azure` key. The newest build per image and cloud wins.

```yaml
images:
  ubuntu24-full-x64:
    "aws/us-east-1": "ami-0123456789abcdef0"
    "aws/eu-west-1": "ami-0fedcba9876543210"
    "azure": "/subscriptions/<sub>/resourceGroups/spotlane-images/providers/Microsoft.Compute/galleries/spotlane/images/ubuntu24-full-x64/versions/2026.1203.1500"
    "gcp": "projects/example-images/global/images/spotlane-ubuntu24-full-x64-20261203150000"
```

Options: `--last-run` (only the latest Packer run), `--gcp-family` (reference the image family),
`--azure-community-gallery <public name>` or `--azure-shared-gallery <unique name>` (reference
the shared form instead of the resource ID), `--json`. Several manifest files can be merged.

## Validation

`make check` runs `packer fmt -check`, `packer validate -syntax-only` for every var file,
shellcheck, a PowerShell parse (skipped without `pwsh`, except in CI) and a Python syntax check,
without plugins or credentials. A full
`packer validate` needs `make init` and resolves no cloud resources, but loads the plugins.

Only a live build shows that the base image names resolve, that Packer connects over WinRM, that
the installers accept their silent options, that the NVIDIA module loads, and that a VM created
from the Windows image runs its user data. Run one job per cloud and image after the first
build.

## Agent integration

- Runner cache: before downloading `runnerUrl` the agent checks
  `/var/cache/spotlane/runner/<lowercase runnerSha256>` (`SPOTLANE_RUNNER_CACHE`). A regular file
  with a matching SHA-256 is extracted with no download; a missing or corrupted entry falls back
  to the download, which is not written back. The server always asks for the latest
  actions/runner release, so the cache hits until the next runner release after the image build.
- Runner user: actions/runner's `run.sh` refuses to run as root unless `RUNNER_ALLOW_RUNASROOT`
  is set. The user data runs the agent as root; the agent runs the CI command as `runner`
  (default `SPOTLANE_RUN_AS`) with its supplementary groups (`docker`), `HOME=/home/runner`, and
  first chowns the work dir and the extracted runner to `runner`. Without a `runner` user the job
  fails unless `SPOTLANE_RUN_AS=root` is set (see `pkg/agent/README.md`, "Runner user").
