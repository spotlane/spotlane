data "google_project" "this" {
  project_id = var.project_id
}

locals {
  apis = toset([
    "cloudbilling.googleapis.com",
    "cloudresourcemanager.googleapis.com",
    "cloudscheduler.googleapis.com",
    "cloudtasks.googleapis.com",
    "compute.googleapis.com",
    "firestore.googleapis.com",
    "iam.googleapis.com",
    "iamcredentials.googleapis.com",
    "run.googleapis.com",
    "secretmanager.googleapis.com",
    "storage.googleapis.com",
  ])

  public_service   = var.name
  internal_service = "${var.name}-internal"

  public_url      = "https://${local.public_service}-${data.google_project.this.number}.${var.region}.run.app"
  internal_url    = "https://${local.internal_service}-${data.google_project.this.number}.${var.region}.run.app"
  control_plane   = coalesce(var.control_plane_url, local.public_url)
  firestore_loc   = coalesce(var.firestore_location, var.region)
  secret_prefix   = "${var.name}-"
  config_mount    = "/etc/spotlane"
  config_filename = "server.yaml"

  github_cfg = var.github == null ? {} : {
    github = merge(
      { appID = var.github.app_id },
      var.github.client_id == null ? {} : { clientID = var.github.client_id },
      var.github.api_base_url == null ? {} : { apiBaseURL = var.github.api_base_url },
      var.github.runner_scope == null ? {} : { runnerScope = var.github.runner_scope },
      var.github.runner_group_id == null ? {} : { runnerGroupID = var.github.runner_group_id },
    )
  }

  gitlab_cfg = var.gitlab == null ? {} : {
    gitlab = merge(
      { baseURL = var.gitlab.base_url },
      var.gitlab.runner_type == null ? {} : { runnerType = var.gitlab.runner_type },
      var.gitlab.group_id == null ? {} : { groupID = var.gitlab.group_id },
    )
  }

  oidc_client_secret_name = "auth/oidc-client-secret"
  has_oidc_client_secret  = var.oidc != null && try(var.oidc.confidential, false)

  auth_cfg = merge(
    {
      adminTokenSecretName = "auth/admin-token"
      sessionKeySecretName = "auth/session-keys"
    },
    {
      for k, v in {
        issuer           = try(var.oidc.issuer, null)
        clientID         = try(var.oidc.client_id, null)
        clientSecretName = local.has_oidc_client_secret ? local.oidc_client_secret_name : null
        allowedEmails    = try(var.oidc.allowed_emails, null)
        allowedDomains   = try(var.oidc.allowed_domains, null)
        allowedGroups    = try(var.oidc.allowed_groups, null)
        groupsClaim      = try(var.oidc.groups_claim, null)
        scopes           = try(var.oidc.scopes, null)
        sessionTTL       = try(var.oidc.session_ttl, null)
      } : k => v if v != null && try(length(v), 1) > 0
    },
  )

  scheduler_cfg = merge(
    var.scheduler.launch_timeout == null ? {} : { launchTimeout = var.scheduler.launch_timeout },
    var.scheduler.job_timeout == null ? {} : { jobTimeout = var.scheduler.job_timeout },
    var.scheduler.queue_timeout == null ? {} : { queueTimeout = var.scheduler.queue_timeout },
    var.scheduler.default_org == null ? {} : { defaultOrg = var.scheduler.default_org },
    var.scheduler.default_image == null ? {} : { defaultImage = var.scheduler.default_image },
  )

  gcp_cloud_cfg = merge(
    {
      project        = var.project_id
      regions        = sort(keys(var.runner_regions))
      network        = google_compute_network.runners.id
      subnetworks    = { for r, s in google_compute_subnetwork.runners : r => s.id }
      externalIP     = var.runner_external_ip
      serviceAccount = google_service_account.runner.email
    },
    var.runner_disk_type == null ? {} : { diskType = var.runner_disk_type },
    length(var.runner_families) == 0 ? {} : { families = var.runner_families },
  )

  server_config = merge(
    {
      controlPlaneURL = local.control_plane
      platform = {
        kind = "gcp"
        gcp = {
          projectID               = var.project_id
          databaseID              = google_firestore_database.this.name
          queuePath               = google_cloud_tasks_queue.messages.id
          bucket                  = google_storage_bucket.blobs.name
          serviceAccount          = google_service_account.controller.email
          secretPrefix            = local.secret_prefix
          internalURL             = local.internal_url
          tickAuth                = "cloud-run-iam"
          internalAuth            = var.internal_auth
          schedulerServiceAccount = google_service_account.scheduler.email
        }
      }
      clouds = {
        gcp = local.gcp_cloud_cfg
      }
      ci = merge(
        local.github_cfg,
        local.gitlab_cfg,
        var.buildkite ? { buildkite = {} } : {},
      )
      identity = {
        gcpProjectIDs = [var.project_id]
      }
      auth   = local.auth_cfg
      images = { for n, ref in var.runner_images : n => { gcp = ref } }
    },
    length(local.scheduler_cfg) == 0 ? {} : { scheduler = local.scheduler_cfg },
  )
}

resource "google_project_service" "apis" {
  for_each = local.apis

  service            = each.value
  disable_on_destroy = false
}

resource "terraform_data" "ci_check" {
  lifecycle {
    precondition {
      condition     = var.github != null || var.gitlab != null || var.buildkite
      error_message = "Enable at least one CI provider: github, gitlab or buildkite."
    }
  }
}
