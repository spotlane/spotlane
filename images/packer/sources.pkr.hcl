source "amazon-ebs" "ubuntu" {
  region          = var.aws_region
  ami_name        = local.artifact_name
  ami_description = "Spotlane runner image ${local.image_name} ${local.version} (Ubuntu ${var.ubuntu_release})"
  instance_type   = local.aws_build_instance_type
  subnet_id       = var.aws_subnet_id != "" ? var.aws_subnet_id : null

  source_ami_filter {
    owners      = ["099720109477"]
    most_recent = true
    filters = {
      name                = local.aws_source_ami_name
      architecture        = local.aws_arch
      virtualization-type = "hvm"
      root-device-type    = "ebs"
    }
  }

  launch_block_device_mappings {
    device_name           = "/dev/sda1"
    volume_size           = local.aws_root_size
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
  tags            = merge(local.tags, { Name = local.artifact_name })
  snapshot_tags   = merge(local.tags, { Name = local.artifact_name })
  run_tags        = merge(local.tags, { Name = "packer-${local.artifact_name}" })
  run_volume_tags = merge(local.tags, { Name = "packer-${local.artifact_name}" })

  ssh_username                              = "ubuntu"
  temporary_security_group_source_public_ip = true
}

source "googlecompute" "ubuntu" {
  project_id              = var.gcp_project_id
  zone                    = var.gcp_zone
  subnetwork              = var.gcp_subnetwork != "" ? var.gcp_subnetwork : null
  machine_type            = local.gpu ? var.gcp_gpu_machine_type : local.gcp_machine_type
  source_image_family     = local.gcp_source_family
  source_image_project_id = ["ubuntu-os-cloud"]
  accelerator_type        = local.gpu ? "projects/${var.gcp_project_id}/zones/${var.gcp_zone}/acceleratorTypes/${var.gcp_gpu_accelerator}" : null
  accelerator_count       = local.gpu ? 1 : null
  on_host_maintenance     = local.gpu ? "TERMINATE" : null
  disk_size               = local.gcp_boot_size
  disk_type               = local.gpu ? "pd-balanced" : local.gcp_disk_type

  image_name              = local.artifact_name
  image_family            = "spotlane-${local.image_name}"
  image_description       = "Spotlane runner image ${local.image_name} ${local.version} (Ubuntu ${var.ubuntu_release})"
  image_labels            = local.tags
  image_storage_locations = var.gcp_image_storage_locations
  labels                  = local.tags

  network_project_id          = var.gcp_network_project_id != "" ? var.gcp_network_project_id : null
  omit_external_ip            = var.gcp_omit_external_ip
  use_internal_ip             = var.gcp_omit_external_ip || var.gcp_use_iap
  use_iap                     = var.gcp_use_iap
  use_os_login                = var.gcp_use_os_login
  service_account_email       = var.gcp_service_account_email != "" ? var.gcp_service_account_email : null
  enable_secure_boot          = var.gcp_shielded_vm && !local.gpu
  enable_vtpm                 = var.gcp_shielded_vm
  enable_integrity_monitoring = var.gcp_shielded_vm

  metadata = {
    block-project-ssh-keys = "true"
  }
  ssh_username = "packer"
}

source "azure-arm" "ubuntu" {
  subscription_id    = var.azure_subscription_id
  tenant_id          = var.azure_tenant_id != "" ? var.azure_tenant_id : null
  client_id          = var.azure_client_id != "" ? var.azure_client_id : null
  client_secret      = var.azure_client_secret != "" ? var.azure_client_secret : null
  use_azure_cli_auth = var.azure_client_id == ""

  os_type                   = "Linux"
  image_publisher           = "Canonical"
  image_offer               = local.azure_offer
  image_sku                 = local.azure_sku
  location                  = var.azure_build_resource_group == "" ? var.azure_location : null
  build_resource_group_name = var.azure_build_resource_group != "" ? var.azure_build_resource_group : null
  vm_size                   = local.azure_build_vm_size

  shared_image_gallery_destination {
    subscription         = var.azure_subscription_id
    resource_group       = var.azure_gallery_resource_group
    gallery_name         = var.azure_gallery_name
    image_name           = local.azure_image_def
    image_version        = local.azure_image_version
    storage_account_type = var.azure_storage_account_type

    dynamic "target_region" {
      for_each = distinct(concat([var.azure_location], var.azure_replication_regions))
      content {
        name = target_region.value
      }
    }
  }

  azure_tags = local.tags
}
