locals {
  image_build = var.runner_image_build

  build_region = var.runner_image_build_zone != null ? regex("^(.*)-[a-z]$", var.runner_image_build_zone)[0] : (
    contains(local.runner_regions, var.region) ? var.region : try(sort(local.runner_regions)[0], var.region)
  )
  build_zone       = coalesce(var.runner_image_build_zone, "${local.build_region}-b")
  build_subnetwork = lookup(local.runner_subnetworks, local.build_region, "")
  build_cidr       = local.shared_vpc ? null : lookup(var.runner_regions, local.build_region, null)
  build_host       = local.shared_vpc && local.build_subnetwork != "" ? split("/", local.build_subnetwork)[1] : var.project_id

  builder_job   = "${var.name}-image-builder"
  builder_image = var.artifact_registry_mirror ? "${local.mirror_prefix}${trimprefix(var.runner_image_builder, local.ghcr_prefix)}" : var.runner_image_builder
  builder_token = "b${substr(sha256(jsonencode([var.runner_image_builder, var.runner_image_build_images])), 0, 15)}"

  build_windows      = length([for i in var.runner_image_build_images : i if startswith(i, "windows")]) > 0
  build_access_ports = local.build_windows ? ["22", "5986"] : ["22"]

  built_images = local.image_build ? {
    for i in var.runner_image_build_images : i => "projects/${var.project_id}/global/images/family/spotlane-${i}"
  } : {}
  runner_images = merge(local.built_images, var.runner_images)

  builder_env = merge(
    {
      SPOTLANE_CLOUD                      = "gcp"
      SPOTLANE_IMAGES                     = join(" ", var.runner_image_build_images)
      SPOTLANE_KEEP                       = tostring(var.runner_image_keep)
      PKR_VAR_gcp_project_id              = var.project_id
      PKR_VAR_gcp_zone                    = local.build_zone
      PKR_VAR_gcp_subnetwork              = local.build_subnetwork
      PKR_VAR_gcp_omit_external_ip        = "true"
      PKR_VAR_gcp_use_os_login            = tostring(var.runner_image_build_os_login)
      PKR_VAR_gcp_shielded_vm             = tostring(var.runner_image_build_shielded_vm)
      PKR_VAR_gcp_machine_type            = jsonencode(var.runner_image_build_machine_types)
      PKR_VAR_gcp_image_storage_locations = jsonencode(coalesce(var.runner_image_storage_locations, [local.build_region]))
    },
    local.image_build ? { PKR_VAR_gcp_service_account_email = google_service_account.build_vm[0].email } : {},
    local.shared_vpc ? { PKR_VAR_gcp_network_project_id = local.build_host } : {},
  )

  builder_permissions = sort(concat(
    [
      "compute.disks.create",
      "compute.disks.delete",
      "compute.disks.get",
      "compute.disks.useReadOnly",
      "compute.globalOperations.get",
      "compute.images.create",
      "compute.images.delete",
      "compute.images.get",
      "compute.images.getFromFamily",
      "compute.images.list",
      "compute.images.setLabels",
      "compute.images.useReadOnly",
      "compute.instances.create",
      "compute.instances.delete",
      "compute.instances.get",
      "compute.instances.setLabels",
      "compute.instances.setMetadata",
      "compute.instances.setServiceAccount",
      "compute.machineTypes.get",
      "compute.projects.get",
      "compute.zoneOperations.get",
      "compute.zones.get",
    ],
    local.shared_vpc ? [] : ["compute.networks.get", "compute.subnetworks.get", "compute.subnetworks.use"],
    var.runner_image_build_os_login ? ["compute.instances.osAdminLogin", "compute.instances.osLogin"] : [],
    local.build_windows ? ["compute.instances.getSerialPortOutput"] : [],
  ))
}

resource "google_service_account" "builder" {
  count = local.image_build ? 1 : 0

  account_id   = "${var.name}-builder"
  display_name = "Spotlane image builder"
  description  = "Runtime identity of the image builder job. Creates build VMs and the runner images in this project, and prunes builder-labelled images."

  depends_on = [google_project_service.apis]
}

resource "google_service_account" "build_vm" {
  count = local.image_build ? 1 : 0

  account_id   = "${var.name}-build-vm"
  display_name = "Spotlane image build VMs"
  description  = "Attached to the temporary image build VMs instead of the Compute Engine default service account. Has no roles."

  depends_on = [google_project_service.apis]
}

resource "google_project_iam_custom_role" "builder" {
  count = local.image_build ? 1 : 0

  role_id     = "${replace(var.name, "-", "_")}_image_builder"
  title       = "Spotlane runner image builder"
  description = "Run Packer googlecompute builds: temporary build VMs and disks, image create, list and delete."
  permissions = local.builder_permissions

  depends_on = [google_project_service.apis]
}

resource "google_project_iam_member" "builder" {
  count = local.image_build ? 1 : 0

  project = var.project_id
  role    = google_project_iam_custom_role.builder[0].id
  member  = google_service_account.builder[0].member
}

resource "google_service_account_iam_member" "builder_act_as_build_vm" {
  count = local.image_build ? 1 : 0

  service_account_id = google_service_account.build_vm[0].name
  role               = "roles/iam.serviceAccountUser"
  member             = google_service_account.builder[0].member
}

resource "google_compute_firewall" "build_ssh" {
  count = local.image_build && !local.shared_vpc ? 1 : 0

  name                    = "${var.name}-build-ssh"
  network                 = google_compute_network.runners[0].id
  description             = "SSH (and WinRM over HTTPS for Windows images) from the image builder job (Direct VPC egress in the runner subnet) to the temporary build VMs only."
  direction               = "INGRESS"
  priority                = 1000
  source_ranges           = [local.build_cidr]
  target_service_accounts = [google_service_account.build_vm[0].email]

  allow {
    protocol = "tcp"
    ports    = local.build_access_ports
  }
}

resource "google_cloud_run_v2_job" "builder" {
  for_each = local.image_build ? toset([local.build_region]) : toset([])

  name                  = local.builder_job
  location              = each.key
  deletion_protection   = var.deletion_protection
  start_execution_token = local.builder_token

  template {
    task_count  = 1
    parallelism = 1

    template {
      service_account       = google_service_account.builder[0].email
      encryption_key        = var.kms_key
      timeout               = "14400s"
      max_retries           = 0
      execution_environment = "EXECUTION_ENVIRONMENT_GEN2"

      containers {
        image = local.builder_image

        resources {
          limits = {
            cpu    = "1"
            memory = "2Gi"
          }
        }

        dynamic "env" {
          for_each = local.builder_env
          content {
            name  = env.key
            value = env.value
          }
        }
      }

      vpc_access {
        egress = "PRIVATE_RANGES_ONLY"

        network_interfaces {
          network    = local.shared_vpc ? null : google_compute_network.runners[0].id
          subnetwork = local.build_subnetwork
        }
      }
    }
  }

  depends_on = [
    google_project_iam_member.builder,
    google_service_account_iam_member.builder_act_as_build_vm,
    google_compute_firewall.build_ssh,
    google_compute_router_nat.runners,
    google_artifact_registry_repository_iam_member.run_agent_reader,
    google_kms_crypto_key_iam_member.cmek,
  ]
}

resource "google_cloud_run_v2_job_iam_member" "builder_invoker_scheduler" {
  count = local.image_build && var.runner_image_build_schedule != null ? 1 : 0

  name     = google_cloud_run_v2_job.builder[local.build_region].name
  location = google_cloud_run_v2_job.builder[local.build_region].location
  role     = "roles/run.invoker"
  member   = google_service_account.scheduler.member
}

resource "google_cloud_scheduler_job" "image_build" {
  count = local.image_build && var.runner_image_build_schedule != null ? 1 : 0

  name             = "${var.name}-image-build"
  region           = var.region
  description      = "Spotlane periodic runner image rebuild for operating system security fixes."
  schedule         = var.runner_image_build_schedule
  time_zone        = "Etc/UTC"
  attempt_deadline = "120s"

  retry_config {
    retry_count = 0
  }

  http_target {
    http_method = "POST"
    uri         = "https://run.googleapis.com/v2/projects/${var.project_id}/locations/${local.build_region}/jobs/${google_cloud_run_v2_job.builder[local.build_region].name}:run"

    oauth_token {
      service_account_email = google_service_account.scheduler.email
      scope                 = "https://www.googleapis.com/auth/cloud-platform"
    }
  }

  depends_on = [google_cloud_run_v2_job_iam_member.builder_invoker_scheduler]
}
