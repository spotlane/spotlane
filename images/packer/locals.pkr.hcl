locals {
  build_time    = timestamp()
  version       = var.image_version != "" ? var.image_version : formatdate("YYYYMMDDhhmmss", local.build_time)
  release_short = replace(var.ubuntu_release, ".", "")
  image_name    = "ubuntu${substr(local.release_short, 0, 2)}-${var.flavor}-${var.arch}"
  artifact_name = "spotlane-${local.image_name}-${replace(local.version, ".", "-")}"

  codename = lookup({ "24.04" = "noble", "22.04" = "jammy" }, var.ubuntu_release, "")
  deb_arch = lookup({ x64 = "amd64", arm64 = "arm64" }, var.arch, "")

  aws_arch            = lookup({ x64 = "x86_64", arm64 = "arm64" }, var.arch, "")
  aws_volume_path     = lookup({ "24.04" = "hvm-ssd-gp3", "22.04" = "hvm-ssd" }, var.ubuntu_release, "")
  aws_source_ami_name = "ubuntu/images/${local.aws_volume_path}/ubuntu-${local.codename}-${var.ubuntu_release}-${local.deb_arch}-server-*"

  gcp_source_family = lookup({
    "24.04-x64"   = "ubuntu-2404-lts-amd64"
    "24.04-arm64" = "ubuntu-2404-lts-arm64"
    "22.04-x64"   = "ubuntu-2204-lts"
    "22.04-arm64" = "ubuntu-2204-lts-arm64"
  }, "${var.ubuntu_release}-${var.arch}", "")
  gcp_machine_type = lookup(var.gcp_machine_type, var.arch, "")
  gcp_disk_type    = lookup(var.gcp_disk_type, var.arch, can(regex("^(c4|c4a|c4d|n4|n4a)-", local.gcp_machine_type)) ? "hyperdisk-balanced" : "pd-balanced")

  azure_offer         = "ubuntu-${replace(var.ubuntu_release, ".", "_")}-lts"
  azure_sku           = var.arch == "x64" ? "server" : "server-arm64"
  azure_image_def     = var.azure_gallery_image_name != "" ? var.azure_gallery_image_name : local.image_name
  azure_image_version = var.azure_image_version != "" ? var.azure_image_version : "${formatdate("YYYY", local.build_time)}.${parseint(formatdate("MMDD", local.build_time), 10)}.${parseint(formatdate("hhmm", local.build_time), 10)}"

  cloud_by_source = {
    "amazon-ebs"    = "aws"
    "googlecompute" = "gcp"
    "azure-arm"     = "azure"
  }

  tags = merge({
    "spotlane-image"   = local.image_name
    "spotlane-version" = replace(local.version, ".", "-")
    "ubuntu-release"   = local.release_short
    "arch"             = var.arch
  }, var.tags)

  provision_env = {
    SPOTLANE_IMAGE_NAME      = local.image_name
    SPOTLANE_IMAGE_VERSION   = local.version
    SPOTLANE_ARCH            = var.arch
    SPOTLANE_DEB_ARCH        = local.deb_arch
    SPOTLANE_SHA256          = var.spotlane_sha256
    APT_UPGRADE              = "${var.apt_upgrade}"
    PURGE_SNAPD              = "${var.purge_snapd}"
    RUNNER_SUDO              = "${var.runner_sudo}"
    DOCKER_SOCKET_ACTIVATION = "${var.docker_socket_activation}"
    DOCKER_VERSION           = var.docker_version
    CONTAINERD_VERSION       = var.containerd_version
    BUILDX_VERSION           = var.buildx_version
    COMPOSE_VERSION          = var.compose_version
    INSTALL_NODE             = "${var.install_node}"
    NODE_VERSION             = var.node_version
    NODE_SHA256              = lookup(var.node_sha256, var.arch, "")
    GITLAB_RUNNER_VERSION    = var.gitlab_runner_version
    GITLAB_RUNNER_SHA256     = lookup(var.gitlab_runner_sha256, var.arch, "")
    BUILDKITE_AGENT_VERSION  = var.buildkite_agent_version
    GITHUB_RUNNER_PREFETCH   = "${var.github_runner_prefetch}"
    GITHUB_RUNNER_VERSION    = var.github_runner_version
    GITHUB_RUNNER_SHA256     = lookup(var.github_runner_sha256, var.arch, "")
    AWS_REMOVE_SSM_AGENT     = "${var.aws_remove_ssm_agent}"
  }
}
