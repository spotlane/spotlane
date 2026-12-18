variable "windows_release" {
  type        = string
  default     = "2025"
  description = "Windows Server release of the base image."
  validation {
    condition     = var.windows_release == "2025"
    error_message = "The windows_release must be 2025."
  }
}

variable "windows_disk_size" {
  type        = number
  default     = 60
  description = "Root disk GB of the Windows build VM on AWS and GCP (GCP Windows images need at least 50). Azure keeps the 127 GiB marketplace disk."
}

variable "aws_windows_instance_type" {
  type    = string
  default = "m7i.xlarge"
}

variable "aws_windows_generalize" {
  type        = bool
  default     = false
  description = "Run sysprep on the AWS image. Each VM then gets its own SID and computer name, and its first boot repeats the specialize and OOBE phases."
}

variable "gcp_windows_machine_type" {
  type    = string
  default = "e2-standard-4"
}

variable "azure_windows_vm_size" {
  type    = string
  default = "Standard_D4s_v5"
}

variable "azure_windows_sku" {
  type        = string
  default     = "2025-datacenter-g2"
  description = "Generation 2 SKU of MicrosoftWindowsServer:WindowsServer. List them with az vm image list-skus."
}

variable "windows_git_version" {
  type        = string
  default     = "2.56.1.windows.2"
  description = "Git for Windows release tag without the leading v."
}

variable "windows_git_installer" {
  type    = string
  default = "Git-2.56.1.2-64-bit.exe"
}

variable "windows_git_sha256" {
  type    = string
  default = "4666c08263a3d9e2b2631cc27a4b4b4fac67ce9815470b8fe10219dc09bd8b1f"
}

variable "windows_powershell_version" {
  type    = string
  default = "7.7.1"
}

variable "windows_powershell_sha256" {
  type    = string
  default = "8f4c3878c8da9a5a599c23294fd585ab3c4269a4ec140cf18b7904cdca132a48"
}

variable "windows_python_version" {
  type    = string
  default = "3.14.11"
}

variable "windows_python_sha256" {
  type    = string
  default = "6151191bc5710e215e92edd214056313415330105e563c8028b78054539dabae"
}

variable "windows_7zip_version" {
  type    = string
  default = "26.06"
}

variable "windows_7zip_sha256" {
  type    = string
  default = "6dc822569e777d9a3ecd5ffcbc22b55600af87e6c5d9810a64e8566cf5a4af9f"
}

variable "windows_jq_version" {
  type    = string
  default = "1.8.2"
}

variable "windows_jq_sha256" {
  type    = string
  default = "a6fc67fedaf9128a3309a1e2ebb8b986aeccf70122ee46d2cb4849e423f0c627"
}

variable "windows_node_sha256" {
  type        = string
  default     = "3a86e25cddbf8d669289f91130c59ba6b0d4a0f4726a5a1d85f26ea50806920c"
  description = "SHA-256 of node-v<node_version>-win-x64.zip."
}

variable "windows_docker_sha256" {
  type        = string
  default     = "cda7ca0c5d7f7373ffbeec50d811de64c22efc43d2cbd10a2e4c95fdea3f4a09"
  description = "SHA-256 of docker-<docker_version>.zip from download.docker.com/win/static/stable/x86_64."
}

variable "windows_gitlab_runner_sha256" {
  type    = string
  default = "be8195e5d8b7ea64420c244e63cdfebdb4ec48f4a125d8ddc336b45c9d4bd991"
}

variable "windows_buildkite_agent_version" {
  type    = string
  default = "4.15.0"
}

variable "windows_buildkite_agent_sha256" {
  type    = string
  default = "1886863e4da0674a2b381452be34241bafe60a7b03904f9b769fc428d1ce432b"
}

variable "windows_github_runner_sha256" {
  type        = string
  default     = "a1f17aa987fc8158bc7521d284912267a0d01b7c2c4684b33c86783b5e8221cc"
  description = "SHA-256 of actions-runner-win-x64-<github_runner_version>.zip."
}

locals {
  windows_image_name    = "windows${substr(var.windows_release, 2, 2)}-${var.flavor}-${var.arch}"
  windows_artifact_name = "spotlane-${local.windows_image_name}-${replace(local.version, ".", "-")}"
  windows_azure_image   = var.azure_gallery_image_name != "" ? var.azure_gallery_image_name : local.windows_image_name
  windows_build_dir     = "C:/spotlane-build"

  windows_tags = merge({
    "spotlane-image"   = local.windows_image_name
    "spotlane-version" = replace(local.version, ".", "-")
    "windows-release"  = var.windows_release
    "arch"             = var.arch
  }, var.tags)

  windows_env = {
    SPOTLANE_IMAGE_NAME     = local.windows_image_name
    SPOTLANE_IMAGE_VERSION  = local.version
    SPOTLANE_ARCH           = var.arch
    SPOTLANE_SHA256         = var.spotlane_sha256
    WINDOWS_RELEASE         = var.windows_release
    GIT_VERSION             = var.windows_git_version
    GIT_INSTALLER           = var.windows_git_installer
    GIT_SHA256              = var.windows_git_sha256
    POWERSHELL_VERSION      = var.windows_powershell_version
    POWERSHELL_SHA256       = var.windows_powershell_sha256
    PYTHON_VERSION          = var.windows_python_version
    PYTHON_SHA256           = var.windows_python_sha256
    SEVENZIP_VERSION        = var.windows_7zip_version
    SEVENZIP_SHA256         = var.windows_7zip_sha256
    JQ_VERSION              = var.windows_jq_version
    JQ_SHA256               = var.windows_jq_sha256
    INSTALL_NODE            = "${var.install_node}"
    NODE_VERSION            = var.node_version
    NODE_SHA256             = var.windows_node_sha256
    DOCKER_VERSION          = var.docker_version
    DOCKER_SHA256           = var.windows_docker_sha256
    GITLAB_RUNNER_VERSION   = var.gitlab_runner_version
    GITLAB_RUNNER_SHA256    = var.windows_gitlab_runner_sha256
    BUILDKITE_AGENT_VERSION = var.windows_buildkite_agent_version
    BUILDKITE_AGENT_SHA256  = var.windows_buildkite_agent_sha256
    GITHUB_RUNNER_PREFETCH  = "${var.github_runner_prefetch}"
    GITHUB_RUNNER_VERSION   = var.github_runner_version
    GITHUB_RUNNER_SHA256    = var.windows_github_runner_sha256
  }
}

source "amazon-ebs" "windows" {
  region          = var.aws_region
  ami_name        = local.windows_artifact_name
  ami_description = "Spotlane runner image ${local.windows_image_name} ${local.version} (Windows Server ${var.windows_release})"
  instance_type   = var.aws_windows_instance_type
  subnet_id       = var.aws_subnet_id != "" ? var.aws_subnet_id : null

  source_ami_filter {
    owners      = ["amazon"]
    most_recent = true
    filters = {
      name                = "Windows_Server-${var.windows_release}-English-Full-Base-*"
      architecture        = "x86_64"
      virtualization-type = "hvm"
      root-device-type    = "ebs"
    }
  }

  launch_block_device_mappings {
    device_name           = "/dev/sda1"
    volume_size           = var.windows_disk_size
    volume_type           = "gp3"
    delete_on_termination = true
  }

  metadata_options {
    http_endpoint               = "enabled"
    http_tokens                 = "required"
    http_put_response_hop_limit = 1
  }
  imds_support = "v2.0"
  ena_support  = true

  ami_regions     = var.aws_copy_regions
  ami_users       = var.aws_ami_users
  ami_groups      = var.aws_ami_groups
  ami_org_arns    = var.aws_ami_org_arns
  ami_ou_arns     = var.aws_ami_ou_arns
  tags            = merge(local.windows_tags, { Name = local.windows_artifact_name })
  snapshot_tags   = merge(local.windows_tags, { Name = local.windows_artifact_name })
  run_tags        = merge(local.windows_tags, { Name = "packer-${local.windows_artifact_name}" })
  run_volume_tags = merge(local.windows_tags, { Name = "packer-${local.windows_artifact_name}" })

  user_data_file                            = "${path.root}/../scripts/windows/winrm-aws.ps1"
  communicator                              = "winrm"
  winrm_username                            = "Administrator"
  winrm_port                                = 5986
  winrm_use_ssl                             = true
  winrm_insecure                            = true
  winrm_use_ntlm                            = true
  winrm_timeout                             = "30m"
  temporary_key_pair_type                   = "rsa"
  temporary_security_group_source_public_ip = true
}

source "googlecompute" "windows" {
  project_id              = var.gcp_project_id
  zone                    = var.gcp_zone
  subnetwork              = var.gcp_subnetwork != "" ? var.gcp_subnetwork : null
  machine_type            = var.gcp_windows_machine_type
  source_image_family     = "windows-${var.windows_release}"
  source_image_project_id = ["windows-cloud"]
  disk_size               = var.windows_disk_size
  disk_type               = "pd-balanced"

  image_name              = local.windows_artifact_name
  image_family            = "spotlane-${local.windows_image_name}"
  image_description       = "Spotlane runner image ${local.windows_image_name} ${local.version} (Windows Server ${var.windows_release})"
  image_labels            = local.windows_tags
  image_storage_locations = var.gcp_image_storage_locations
  labels                  = local.windows_tags

  network_project_id          = var.gcp_network_project_id != "" ? var.gcp_network_project_id : null
  omit_external_ip            = var.gcp_omit_external_ip
  use_internal_ip             = var.gcp_omit_external_ip || var.gcp_use_iap
  use_iap                     = var.gcp_use_iap
  service_account_email       = var.gcp_service_account_email != "" ? var.gcp_service_account_email : null
  enable_secure_boot          = var.gcp_shielded_vm
  enable_vtpm                 = var.gcp_shielded_vm
  enable_integrity_monitoring = var.gcp_shielded_vm

  communicator             = "winrm"
  winrm_username           = "packer_user"
  winrm_port               = 5986
  winrm_use_ssl            = true
  winrm_insecure           = true
  winrm_use_ntlm           = true
  winrm_timeout            = "30m"
  windows_password_timeout = "15m"
}

source "azure-arm" "windows" {
  subscription_id    = var.azure_subscription_id
  tenant_id          = var.azure_tenant_id != "" ? var.azure_tenant_id : null
  client_id          = var.azure_client_id != "" ? var.azure_client_id : null
  client_secret      = var.azure_client_secret != "" ? var.azure_client_secret : null
  use_azure_cli_auth = var.azure_client_id == ""

  os_type                   = "Windows"
  image_publisher           = "MicrosoftWindowsServer"
  image_offer               = "WindowsServer"
  image_sku                 = var.azure_windows_sku
  location                  = var.azure_build_resource_group == "" ? var.azure_location : null
  build_resource_group_name = var.azure_build_resource_group != "" ? var.azure_build_resource_group : null
  vm_size                   = var.azure_windows_vm_size

  skip_create_build_key_vault = true
  user_data_file              = "${path.root}/../scripts/windows/winrm-azure.ps1"
  custom_script               = "powershell -ExecutionPolicy Unrestricted -NoProfile -NonInteractive -Command \"$userData = (Invoke-RestMethod -H @{'Metadata'='True'} -Method GET -Uri 'http://169.254.169.254/metadata/instance/compute/userData?api-version=2021-01-01&format=text'); $contents = [System.Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($userData)); set-content -path c:\\Windows\\Temp\\userdata.ps1 -value $contents; . c:\\Windows\\Temp\\userdata.ps1;\""

  communicator   = "winrm"
  winrm_username = "packer"
  winrm_use_ssl  = true
  winrm_insecure = true
  winrm_timeout  = "30m"

  shared_image_gallery_destination {
    subscription         = var.azure_subscription_id
    resource_group       = var.azure_gallery_resource_group
    gallery_name         = var.azure_gallery_name
    image_name           = local.windows_azure_image
    image_version        = local.azure_image_version
    storage_account_type = var.azure_storage_account_type

    dynamic "target_region" {
      for_each = distinct(concat([var.azure_location], var.azure_replication_regions))
      content {
        name = target_region.value
      }
    }
  }

  azure_tags = local.windows_tags
}

build {
  name = "spotlane"

  sources = [
    "source.amazon-ebs.windows",
    "source.googlecompute.windows",
    "source.azure-arm.windows",
  ]

  provisioner "powershell" {
    inline = [
      "$ErrorActionPreference = 'Stop'",
      "New-Item -ItemType Directory -Force -Path '${local.windows_build_dir}' | Out-Null",
      "Set-Item -Path WSMan:\\localhost\\Service\\MaxConcurrentOperationsPerUser -Value 4294967295 -WarningAction SilentlyContinue",
    ]
  }

  provisioner "file" {
    source      = "${path.root}/../scripts/windows/common.ps1"
    destination = "${local.windows_build_dir}/common.ps1"
  }

  provisioner "file" {
    source      = "${path.root}/../scripts/windows/azure-boot.ps1"
    destination = "${local.windows_build_dir}/azure-boot.ps1"
  }

  provisioner "file" {
    source      = var.spotlane_binary
    destination = "${local.windows_build_dir}/spotlane.exe"
  }

  provisioner "powershell" {
    env     = merge(local.windows_env, { SPOTLANE_CLOUD = lookup(local.cloud_by_source, source.type, "") })
    scripts = ["${path.root}/../scripts/windows/00-prepare.ps1"]
  }

  provisioner "windows-restart" {
    restart_timeout = "30m"
  }

  provisioner "powershell" {
    env = merge(local.windows_env, { SPOTLANE_CLOUD = lookup(local.cloud_by_source, source.type, "") })
    scripts = [
      "${path.root}/../scripts/windows/10-tools.ps1",
      "${path.root}/../scripts/windows/20-spotlane.ps1",
      "${path.root}/../scripts/windows/30-docker.ps1",
      "${path.root}/../scripts/windows/50-ci-runners.ps1",
      "${path.root}/../scripts/windows/60-cloud.ps1",
      "${path.root}/../scripts/windows/80-servicing.ps1",
    ]
  }

  provisioner "windows-restart" {
    restart_timeout = "30m"
  }

  provisioner "powershell" {
    env     = merge(local.windows_env, { SPOTLANE_CLOUD = lookup(local.cloud_by_source, source.type, "") })
    scripts = ["${path.root}/../scripts/windows/90-cleanup.ps1"]
    timeout = "45m"
  }

  provisioner "powershell" {
    env = {
      SPOTLANE_CLOUD      = lookup(local.cloud_by_source, source.type, "")
      SPOTLANE_GENERALIZE = "${var.aws_windows_generalize}"
    }
    scripts    = ["${path.root}/../scripts/windows/99-generalize.ps1"]
    skip_clean = true
    timeout    = "45m"
  }

  post-processor "manifest" {
    output     = var.manifest_path
    strip_path = true
    custom_data = {
      image                = local.windows_image_name
      version              = local.version
      arch                 = var.arch
      windows_release      = var.windows_release
      gcp_project          = var.gcp_project_id
      azure_subscription   = var.azure_subscription_id
      azure_resource_group = var.azure_gallery_resource_group
      azure_gallery        = var.azure_gallery_name
      azure_image          = local.windows_azure_image
      azure_image_version  = local.azure_image_version
    }
  }
}
