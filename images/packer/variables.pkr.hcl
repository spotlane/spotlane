variable "ubuntu_release" {
  type        = string
  default     = "24.04"
  description = "Ubuntu LTS release of the base image: 24.04 or 22.04."
  validation {
    condition     = contains(["24.04", "22.04"], var.ubuntu_release)
    error_message = "The ubuntu_release must be 24.04 or 22.04."
  }
}

variable "arch" {
  type        = string
  default     = "x64"
  description = "Spotlane architecture label: x64 or arm64."
  validation {
    condition     = contains(["x64", "arm64"], var.arch)
    error_message = "The arch must be x64 or arm64."
  }
}

variable "flavor" {
  type        = string
  default     = "full"
  description = "Image flavor, part of the builtin image name."
}

variable "image_version" {
  type        = string
  default     = ""
  description = "Version suffix of the image names. Empty means a UTC timestamp (YYYYMMDDhhmmss)."
}

variable "spotlane_binary" {
  type        = string
  description = "Path to the linux spotlane binary for var.arch (images/Makefile builds it)."
}

variable "spotlane_sha256" {
  type        = string
  description = "Expected SHA-256 of var.spotlane_binary, checked on the build VM before install."
  validation {
    condition     = can(regex("^[0-9a-f]{64}$", var.spotlane_sha256))
    error_message = "The spotlane_sha256 must be 64 lowercase hex characters."
  }
}

variable "manifest_path" {
  type    = string
  default = "build/manifest.json"
}

variable "apt_upgrade" {
  type        = bool
  default     = true
  description = "Apply pending Ubuntu updates and reboot before installing tools."
}

variable "purge_snapd" {
  type        = bool
  default     = true
  description = "Remove all snaps and snapd (includes the snap-packaged SSM agent on AWS)."
}

variable "runner_sudo" {
  type        = bool
  default     = true
  description = "Grant the runner user passwordless sudo, as GitHub-hosted runners do."
}

variable "docker_socket_activation" {
  type        = bool
  default     = true
  description = "Start dockerd on first use of /var/run/docker.sock instead of at boot."
}

variable "docker_version" {
  type    = string
  default = "29.10.1"
}

variable "containerd_version" {
  type        = string
  default     = "2.4.2-4"
  description = "containerd.io package version without the ~ubuntu suffix."
}

variable "buildx_version" {
  type    = string
  default = "0.39.1"
}

variable "compose_version" {
  type    = string
  default = "5.8.1"
}

variable "install_node" {
  type    = bool
  default = true
}

variable "node_version" {
  type    = string
  default = "26.14.0"
}

variable "node_sha256" {
  type        = map(string)
  description = "SHA-256 of node-v<version>-linux-<arch>.tar.xz from https://nodejs.org/dist/v<version>/SHASUMS256.txt."
  default = {
    x64   = "9d71dc178e15eb59247e7acfc863b1ad501d0c8feffbec81ff775d43cfb0e8f1"
    arm64 = "99064162db575e6a4cf77a6c34ea278b41d535808078766ec6ebd833915e872b"
  }
}

variable "gitlab_runner_version" {
  type    = string
  default = "19.6.2"
}

variable "gitlab_runner_sha256" {
  type        = map(string)
  description = "SHA-256 of binaries/gitlab-runner-linux-<arch> from the release.sha256 of the version."
  default = {
    x64   = "2288d49607e3593ca2494c2e790d13d5bdfe52da9f7be2526269e801d5691e4c"
    arm64 = "f5c16c4b965b87b0a1ca87f677c076cb76b2e98538597d2b0d5ff4c32582f91b"
  }
}

variable "buildkite_agent_version" {
  type        = string
  default     = "4.15.0-15661"
  description = "Exact buildkite-agent package version in the apt.buildkite.com stable channel."
}

variable "github_runner_prefetch" {
  type        = bool
  default     = true
  description = "Store the actions/runner tarball in /var/cache/spotlane/runner/<sha256> for the agent to reuse."
}

variable "github_runner_version" {
  type    = string
  default = "2.338.2"
}

variable "github_runner_sha256" {
  type        = map(string)
  description = "SHA-256 published in the actions/runner release notes for linux-x64 and linux-arm64."
  default = {
    x64   = "baebf204307bac6193480852732f0aba2ae97b6c5597c244f4d5558390147c40"
    arm64 = "670adb2f268fe21dcbb58b3db0e0aa9d5b3bddfe2c651481336e561ff86de945"
  }
}

variable "tags" {
  type        = map(string)
  default     = {}
  description = "Extra tags/labels on the images. GCP label keys and values must be lowercase."
}

variable "aws_region" {
  type    = string
  default = "us-east-1"
}

variable "aws_copy_regions" {
  type        = list(string)
  default     = []
  description = "Regions the AMI is copied to after the build (ami_regions)."
}

variable "aws_instance_type" {
  type = map(string)
  default = {
    x64   = "c7i.large"
    arm64 = "c7g.large"
  }
}

variable "aws_volume_size" {
  type        = number
  default     = 10
  description = "Root volume GiB of the AMI; runner disks must be at least this size."
}

variable "aws_ami_users" {
  type        = list(string)
  default     = []
  description = "Account IDs granted launch permission."
}

variable "aws_ami_groups" {
  type        = list(string)
  default     = []
  description = "Set to [\"all\"] to make the AMI public."
}

variable "aws_ami_org_arns" {
  type    = list(string)
  default = []
}

variable "aws_ami_ou_arns" {
  type    = list(string)
  default = []
}

variable "aws_remove_ssm_agent" {
  type        = bool
  default     = true
  description = "Remove the preinstalled snap amazon-ssm-agent (also removed when purge_snapd is true)."
}

variable "aws_subnet_id" {
  type    = string
  default = ""
}

variable "gcp_project_id" {
  type    = string
  default = ""
}

variable "gcp_zone" {
  type    = string
  default = "us-central1-a"
}

variable "gcp_machine_type" {
  type = map(string)
  default = {
    x64   = "e2-standard-2"
    arm64 = "t2a-standard-2"
  }
}

variable "gcp_disk_type" {
  type        = map(string)
  default     = {}
  description = "Boot disk type of the build VM per architecture. Unset: hyperdisk-balanced for Hyperdisk-only machine series (C4, C4A, C4D, N4, N4A), pd-balanced otherwise."
}

variable "gcp_disk_size" {
  type        = number
  default     = 10
  description = "Boot disk GB of the image; runner disks must be at least this size."
}

variable "gcp_image_storage_locations" {
  type        = list(string)
  default     = ["us"]
  description = "Multi-region or region where the image is stored."
}

variable "gcp_subnetwork" {
  type    = string
  default = ""
}

variable "azure_subscription_id" {
  type    = string
  default = env("ARM_SUBSCRIPTION_ID")
}

variable "azure_tenant_id" {
  type    = string
  default = env("ARM_TENANT_ID")
}

variable "azure_client_id" {
  type        = string
  default     = env("ARM_CLIENT_ID")
  description = "Service principal; leave empty to authenticate with the Azure CLI login."
}

variable "azure_client_secret" {
  type      = string
  default   = env("ARM_CLIENT_SECRET")
  sensitive = true
}

variable "azure_location" {
  type    = string
  default = "eastus"
}

variable "azure_build_resource_group" {
  type        = string
  default     = ""
  description = "Existing resource group for the build VM (must be in azure_location). Empty means Packer creates a temporary one."
}

variable "azure_vm_size" {
  type = map(string)
  default = {
    x64   = "Standard_D2s_v5"
    arm64 = "Standard_D2ps_v5"
  }
}

variable "azure_gallery_resource_group" {
  type    = string
  default = "spotlane-images"
}

variable "azure_gallery_name" {
  type    = string
  default = "spotlane"
}

variable "azure_gallery_image_name" {
  type        = string
  default     = ""
  description = "Existing image definition in the gallery. Empty means the builtin image name."
}

variable "azure_image_version" {
  type        = string
  default     = ""
  description = "Gallery image version (major.minor.patch). Empty means YYYY.MMDD.hhmm from the build time."
}

variable "azure_replication_regions" {
  type    = list(string)
  default = []
}

variable "azure_storage_account_type" {
  type    = string
  default = "Standard_LRS"
}

variable "gcp_network_project_id" {
  type        = string
  default     = ""
  description = "Shared VPC host project of gcp_subnetwork; empty means gcp_project_id."
}

variable "gcp_omit_external_ip" {
  type        = bool
  default     = false
  description = "Build VM without an external IP (constraints/compute.vmExternalIpAccess); needs Cloud NAT or IAP to reach it."
}

variable "gcp_use_iap" {
  type        = bool
  default     = false
  description = "Connect to the build VM through an IAP TCP tunnel; needs a firewall rule from 35.235.240.0/20 on tcp:22."
}

variable "gcp_use_os_login" {
  type        = bool
  default     = false
  description = "Use OS Login instead of metadata SSH keys (constraints/compute.requireOsLogin)."
}

variable "gcp_service_account_email" {
  type        = string
  default     = ""
  description = "Service account attached to the build VM; empty uses the Compute Engine default."
}

variable "gcp_shielded_vm" {
  type        = bool
  default     = false
  description = "Build on a Shielded VM with Secure Boot, vTPM and integrity monitoring (constraints/compute.requireShieldedVm)."
}
