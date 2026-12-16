resource "google_service_account" "controller" {
  account_id   = "${var.name}-controller"
  display_name = "Spotlane control plane"
  description  = "Runtime identity of both Cloud Run services and OIDC identity of Cloud Tasks pushes."

  depends_on = [google_project_service.apis]
}

resource "google_service_account" "scheduler" {
  account_id   = "${var.name}-scheduler"
  display_name = "Spotlane tick invoker"
  description  = "Identity of the Cloud Scheduler jobs. Holds only run.invoker on the internal service and on the image builder job."

  depends_on = [google_project_service.apis]
}

resource "google_service_account" "runner" {
  account_id   = "${var.name}-runner"
  display_name = "Spotlane runner VMs"
  description  = "Attached to runner VMs so they can mint VM identity tokens. Has no roles."

  depends_on = [google_project_service.apis]
}

resource "google_project_iam_custom_role" "compute" {
  role_id     = "${replace(var.name, "-", "_")}_compute"
  title       = "Spotlane runner VM lifecycle"
  description = "Create, list, stop, start and delete runner VMs; list machine and accelerator types; poll zone operations."
  permissions = sort(concat(
    [
      "compute.acceleratorTypes.list",
      "compute.disks.create",
      "compute.disks.createSnapshot",
      "compute.disks.setLabels",
      "compute.images.useReadOnly",
      "compute.instances.create",
      "compute.instances.delete",
      "compute.instances.get",
      "compute.instances.list",
      "compute.instances.setLabels",
      "compute.instances.setMetadata",
      "compute.instances.setServiceAccount",
      "compute.instances.start",
      "compute.instances.stop",
      "compute.machineTypes.list",
      "compute.snapshots.create",
      "compute.snapshots.list",
      "compute.snapshots.setLabels",
      "compute.zoneOperations.get",
    ],
    local.shared_vpc ? [] : ["compute.subnetworks.use"],
    local.shared_vpc || !var.runner_external_ip ? [] : ["compute.subnetworks.useExternalIp"],
  ))

  depends_on = [google_project_service.apis]
}

resource "google_project_iam_member" "controller_compute" {
  project = var.project_id
  role    = google_project_iam_custom_role.compute.id
  member  = google_service_account.controller.member
}

resource "google_project_iam_custom_role" "sticky" {
  role_id     = "${replace(var.name, "-", "_")}_sticky"
  title       = "Spotlane sticky disk snapshots"
  description = "Read, restore and delete the snapshots of sticky disks."
  permissions = [
    "compute.snapshots.delete",
    "compute.snapshots.get",
    "compute.snapshots.useReadOnly",
  ]

  depends_on = [google_project_service.apis]
}

resource "google_project_iam_member" "controller_sticky" {
  project = var.project_id
  role    = google_project_iam_custom_role.sticky.id
  member  = google_service_account.controller.member

  condition {
    title      = "spotlane-sticky-snapshots-only"
    expression = "resource.type == \"compute.googleapis.com/Snapshot\" && resource.name.startsWith(\"projects/${var.project_id}/global/snapshots/spotlane-sticky-\")"
  }
}

resource "google_project_iam_member" "controller_firestore" {
  project = var.project_id
  role    = "roles/datastore.user"
  member  = google_service_account.controller.member

  condition {
    title      = "spotlane-database-only"
    expression = "resource.name == \"projects/${var.project_id}/databases/${var.firestore_database}\""
  }
}

resource "google_service_account_iam_member" "controller_act_as_runner" {
  service_account_id = google_service_account.runner.name
  role               = "roles/iam.serviceAccountUser"
  member             = google_service_account.controller.member
}

resource "google_service_account_iam_member" "controller_act_as_self" {
  service_account_id = google_service_account.controller.name
  role               = "roles/iam.serviceAccountUser"
  member             = google_service_account.controller.member
}

resource "google_service_account_iam_member" "controller_sign_blob_self" {
  service_account_id = google_service_account.controller.name
  role               = "roles/iam.serviceAccountTokenCreator"
  member             = google_service_account.controller.member
}

resource "google_project_service_identity" "cloudtasks" {
  provider = google-beta

  project = var.project_id
  service = "cloudtasks.googleapis.com"

  depends_on = [google_project_service.apis]
}

resource "google_service_account_iam_member" "tasks_agent_act_as_controller" {
  service_account_id = google_service_account.controller.name
  role               = "roles/iam.serviceAccountUser"
  member             = google_project_service_identity.cloudtasks.member
}

resource "google_cloud_tasks_queue_iam_member" "controller_enqueue" {
  name     = google_cloud_tasks_queue.messages.name
  location = google_cloud_tasks_queue.messages.location
  role     = "roles/cloudtasks.enqueuer"
  member   = google_service_account.controller.member
}

resource "google_storage_bucket_iam_member" "controller_objects" {
  bucket = google_storage_bucket.blobs.name
  role   = "roles/storage.objectUser"
  member = google_service_account.controller.member
}

resource "google_cloud_run_v2_service_iam_member" "internal_invoker_tasks" {
  name     = google_cloud_run_v2_service.this["internal"].name
  location = google_cloud_run_v2_service.this["internal"].location
  role     = "roles/run.invoker"
  member   = google_service_account.controller.member
}

resource "google_cloud_run_v2_service_iam_member" "internal_invoker_scheduler" {
  name     = google_cloud_run_v2_service.this["internal"].name
  location = google_cloud_run_v2_service.this["internal"].location
  role     = "roles/run.invoker"
  member   = google_service_account.scheduler.member
}

resource "google_project_iam_member" "controller_image_user" {
  for_each = var.runner_image_projects_grant_iam ? toset(var.runner_image_projects) : toset([])

  project = each.value
  role    = "roles/compute.imageUser"
  member  = google_service_account.controller.member
}
