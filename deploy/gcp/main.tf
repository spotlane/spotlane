data "google_project" "this" {
  project_id = var.project_id
}

locals {
  apis = toset(concat(
    [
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
      "serviceusage.googleapis.com",
      "storage.googleapis.com",
    ],
    var.artifact_registry_mirror ? ["artifactregistry.googleapis.com"] : [],
    local.cmek ? ["cloudkms.googleapis.com"] : [],
    local.image_build && var.runner_image_build_os_login ? ["oslogin.googleapis.com"] : [],
  ))

  shared_vpc     = length(var.runner_subnetworks) > 0
  runner_regions = local.shared_vpc ? keys(var.runner_subnetworks) : keys(var.runner_regions)
  runner_subnetworks = local.shared_vpc ? {
    for r, s in var.runner_subnetworks : r => trimprefix(s, "https://www.googleapis.com/compute/v1/")
  } : { for r, s in google_compute_subnetwork.runners : r => s.id }

  nat_regions = local.shared_vpc ? {} : (
    var.runner_nat ? var.runner_regions : (local.image_build ? { for r, c in var.runner_regions : r => c if r == local.build_region } : {})
  )

  private_regions = local.shared_vpc ? var.runner_private_regions : keys(local.nat_regions)

  nat_manual = var.runner_nat && length(var.runner_nat_addresses) > 0
  nat_address_ids = local.nat_manual ? {
    for r, addrs in var.runner_nat_addresses : r => [for a in addrs : trimprefix(a, "https://www.googleapis.com/compute/v1/")]
  } : {}
  nat_addresses = merge([for r, addrs in local.nat_address_ids : {
    for a in addrs : a => {
      project       = split("/", a)[1]
      runner_region = r
      name          = split("/", a)[5]
    }
  }]...)

  ghcr_prefix   = "ghcr.io/"
  mirror_repo   = "${var.name}-ghcr"
  mirror_prefix = "${var.region}-docker.pkg.dev/${var.project_id}/${local.mirror_repo}/"
  server_image  = var.artifact_registry_mirror ? "${local.mirror_prefix}${trimprefix(var.image, local.ghcr_prefix)}" : var.image

  cmek                  = var.kms_key != null
  firestore_kms_key     = local.cmek ? coalesce(var.firestore_kms_key, var.kms_key) : null
  secret_locations      = coalesce(var.secret_replica_locations, [var.region])
  secret_kms_keys       = local.cmek ? merge({ (var.region) = var.kms_key }, var.secret_kms_keys) : var.secret_kms_keys
  secret_cmek_locations = [for l in local.secret_locations : l if lookup(local.secret_kms_keys, l, null) != null]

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

  has_otlp_headers  = try(var.otlp.headers, false)
  has_smtp_password = try(var.alerts_email.username, null) != null

  telemetry_cfg = var.otlp == null ? {} : {
    telemetry = {
      otlp = merge(
        {
          endpoint    = var.otlp.endpoint
          temporality = var.otlp.temporality
        },
        local.has_otlp_headers ? { headersSecret = "telemetry/otlp-headers" } : {},
        length(var.otlp.resource_attributes) == 0 ? {} : { resourceAttributes = var.otlp.resource_attributes },
      )
    }
  }

  alerts_cfg = merge(
    var.alerts_slack ? { slack = { urlSecret = "alerts/slack-webhook-url" } } : {},
    var.alerts_webhook_url == null ? {} : {
      webhook = {
        url           = var.alerts_webhook_url
        signingSecret = "alerts/webhook-signing-secret"
      }
    },
    var.alerts_email == null ? {} : {
      email = merge(
        {
          host = var.alerts_email.host
          port = var.alerts_email.port
          from = var.alerts_email.from
          to   = var.alerts_email.to
        },
        local.has_smtp_password ? {
          username       = var.alerts_email.username
          passwordSecret = "alerts/smtp-password"
        } : {},
      )
    },
  )

  gcp_cloud_cfg = merge(
    {
      project        = var.project_id
      regions        = sort(local.runner_regions)
      subnetworks    = local.runner_subnetworks
      externalIP     = var.runner_external_ip
      serviceAccount = google_service_account.runner.email
    },
    local.shared_vpc ? {} : { network = google_compute_network.runners[0].id },
    var.runner_external_ip && length(local.private_regions) > 0 ? { privateRegions = sort(local.private_regions) } : {},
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
      images = { for n, ref in local.runner_images : n => { gcp = ref } }
    },
    length(local.scheduler_cfg) == 0 ? {} : { scheduler = local.scheduler_cfg },
    local.cache_cfg,
    local.telemetry_cfg,
    length(local.alerts_cfg) == 0 ? {} : { alerts = local.alerts_cfg },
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

resource "terraform_data" "options_check" {
  lifecycle {
    precondition {
      condition     = !(var.runner_nat && local.shared_vpc)
      error_message = "runner_nat applies to the module's own network only; with runner_subnetworks the Shared VPC host project provides Cloud NAT."
    }
    precondition {
      condition     = local.shared_vpc || var.runner_external_ip || var.runner_nat
      error_message = "Runners in the module's own network need internet egress: set runner_external_ip = true or runner_nat = true."
    }
    precondition {
      condition     = length(var.runner_private_regions) == 0 || (local.shared_vpc && length(setsubtract(var.runner_private_regions, local.runner_regions)) == 0)
      error_message = "runner_private_regions lists runner_subnetworks regions whose host network provides Cloud NAT; on the module's own network set runner_nat = true instead."
    }
    precondition {
      condition     = length(var.runner_nat_addresses) == 0 || (var.runner_nat && !local.shared_vpc && toset(keys(var.runner_nat_addresses)) == toset(keys(var.runner_regions)))
      error_message = "runner_nat_addresses needs runner_nat = true on the module's own network, and one entry for every runner_regions region."
    }
    precondition {
      condition     = alltrue([for a in values(local.nat_addresses) : a.project == var.project_id])
      error_message = "runner_nat_addresses must be addresses in project_id: Cloud NAT uses addresses of its own project only."
    }
    precondition {
      condition     = !contains(var.runner_image_projects, var.project_id)
      error_message = "runner_image_projects lists other projects only; the controller already uses images in project_id."
    }
    precondition {
      condition     = !var.artifact_registry_mirror || startswith(var.image, local.ghcr_prefix)
      error_message = "artifact_registry_mirror proxies ghcr.io only; image must start with ghcr.io/."
    }
    precondition {
      condition     = var.runner_image_build || length(var.runner_images) > 0
      error_message = "With runner_image_build = false, set runner_images to the Compute Engine images runners boot from."
    }
    precondition {
      condition     = !var.runner_image_build || var.runner_image_builder != ""
      error_message = "runner_image_build needs runner_image_builder, the spotlane-image-builder image pinned by digest. Release bundles set it; from a source checkout set it or turn runner_image_build off."
    }
    precondition {
      condition     = !local.image_build || !var.artifact_registry_mirror || startswith(var.runner_image_builder, local.ghcr_prefix)
      error_message = "artifact_registry_mirror proxies ghcr.io only; runner_image_builder must start with ghcr.io/."
    }
    precondition {
      condition     = !local.image_build || contains(local.runner_regions, local.build_region)
      error_message = "runner_image_build_zone must be in a runner region: the build job reaches the build VMs through that region's runner subnetwork."
    }
    precondition {
      condition     = !local.image_build || var.kms_key == null || local.build_region == var.region
      error_message = "With kms_key the image builder job must run in region, where the key is: make region a runner region and leave runner_image_build_zone unset or in region."
    }
    precondition {
      condition     = var.kms_key == null || length(local.secret_cmek_locations) == length(local.secret_locations) || var.secret_automatic_replication
      error_message = "With kms_key, every secret_replica_locations entry needs a key in secret_kms_keys (kms_key covers only region)."
    }
    precondition {
      condition     = var.kms_key == null || !var.secret_automatic_replication
      error_message = "CMEK for Secret Manager needs user-managed replication; secret_automatic_replication must be false with kms_key."
    }
    precondition {
      condition     = var.kms_key == null || var.firestore_location == null || var.firestore_location == var.region || var.firestore_kms_key != null
      error_message = "firestore_location differs from region: set firestore_kms_key to a key in the Firestore location."
    }
  }
}
