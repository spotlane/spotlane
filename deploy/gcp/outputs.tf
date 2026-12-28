output "control_plane_url" {
  description = "Public URL for CI webhooks and runner agents."
  value       = local.control_plane
}

output "internal_url" {
  description = "Private URL that only Cloud Tasks and Cloud Scheduler can invoke."
  value       = local.internal_url
}

output "github_webhook_url" {
  description = "Webhook URL to set on the GitHub App."
  value       = var.github == null ? null : "${local.control_plane}/webhooks/github"
}

output "gitlab_webhook_url" {
  description = "Webhook URL to set in GitLab."
  value       = var.gitlab == null ? null : "${local.control_plane}/webhooks/gitlab"
}

output "buildkite_webhook_url" {
  description = "Webhook URL to set in Buildkite."
  value       = var.buildkite ? "${local.control_plane}/webhooks/buildkite" : null
}

output "ci_secret_ids" {
  description = "Secret Manager IDs the server reads for CI credentials."
  value       = local.ci_secret_ids
}

output "admin_token_secret_id" {
  description = "Secret Manager ID of the admin token (gcloud secrets versions access latest --secret=<id>)."
  value       = local.auth_secret_ids["auth/admin-token"]
}

output "auth_secret_ids" {
  description = "Secret Manager IDs the server reads for authentication."
  value       = local.auth_secret_ids
}

output "monitoring_secret_ids" {
  description = "Secret Manager IDs the server reads for metrics export and alerts. Empty when both are off."
  value       = local.monitoring_secret_ids
}

output "oidc_redirect_uri" {
  description = "Redirect URI to register with the OIDC provider."
  value       = "${local.control_plane}/auth/callback"
}

output "controller_service_account" {
  description = "Control plane runtime identity."
  value       = google_service_account.controller.email
}

output "runner_service_account" {
  description = "Identity attached to runner VMs."
  value       = google_service_account.runner.email
}

output "server_config" {
  description = "The rendered server.yaml (contains no secrets)."
  value       = yamlencode(local.server_config)
}

output "image" {
  description = "spotlane-server image both Cloud Run services run."
  value       = var.image
}

output "services" {
  description = "Cloud Run service names, keyed public and internal."
  value       = { for k, s in google_cloud_run_v2_service.this : k => s.name }
}

output "bucket" {
  description = "Cloud Storage bucket for blobs."
  value       = google_storage_bucket.blobs.name
}

output "cache_bucket" {
  description = "Cloud Storage bucket for cache entries of jobs labelled extras=s3-cache, null when off."
  value       = one(google_storage_bucket.cache[*].name)
}

output "firestore_database" {
  description = "Firestore database ID."
  value       = google_firestore_database.this.name
}

output "server_image" {
  description = "Image reference Cloud Run pulls: image itself, or its Artifact Registry remote repository path with the same digest."
  value       = local.server_image
}

output "shared_vpc_grants" {
  description = "Grants the Shared VPC host project admin must make when runner_subnetworks is set: roles/compute.networkUser on each subnetwork for the controller, which creates the runner VMs, and with runner_image_build on the build subnetwork for the image builder, which creates the build VMs, and the Cloud Run service agent, which attaches the builder job to it."
  value = concat(
    [for r, s in local.runner_subnetworks : {
      subnetwork = s
      role       = "roles/compute.networkUser"
      member     = google_service_account.controller.member
    } if local.shared_vpc],
    [for m in local.image_build ? [google_service_account.builder[0].member, local.run_service_agent] : [] : {
      subnetwork = local.build_subnetwork
      role       = "roles/compute.networkUser"
      member     = m
    } if local.shared_vpc],
  )
}

output "image_project_grants" {
  description = "Grants each runner_image_projects project admin makes when runner_image_projects_grant_iam is false."
  value = [for p in var.runner_image_projects : {
    project = p
    role    = "roles/compute.imageUser"
    member  = google_service_account.controller.member
  }]
}

output "runner_egress_ips" {
  description = "Static egress IPv4 addresses of runner VMs per region, from runner_nat_addresses, for allowlists. Empty with automatic NAT allocation or per-VM external IPs, whose addresses change."
  value = {
    for r, addrs in local.nat_address_ids : r => [for a in addrs : data.google_compute_address.nat[a].address]
  }
}

output "runner_images" {
  description = "Runner image name to the Compute Engine image reference the controller boots: built images as their image family in project_id, overridden by runner_images."
  value       = local.runner_images
}

output "image_builder_job" {
  description = "Cloud Run job that builds the runner images, or null with runner_image_build = false."
  value       = local.image_build ? google_cloud_run_v2_job.builder[local.build_region].name : null
}

output "image_builder_image" {
  description = "Image reference the builder job pulls: runner_image_builder itself, or its Artifact Registry remote repository path with the same digest."
  value       = local.image_build ? local.builder_image : null
}

output "image_builder_service_account" {
  description = "Runtime identity of the image builder job."
  value       = local.image_build ? google_service_account.builder[0].email : null
}

output "image_build_vm_service_account" {
  description = "Identity attached to the temporary build VMs. Has no roles."
  value       = local.image_build ? google_service_account.build_vm[0].email : null
}

output "image_build_command" {
  description = "Command that rebuilds the runner images now."
  value       = local.image_build ? "gcloud run jobs execute ${google_cloud_run_v2_job.builder[local.build_region].name} --project ${var.project_id} --region ${local.build_region}" : null
}

output "image_build_firewall" {
  description = "Ingress rule the Shared VPC host project admin adds for image builds when runner_subnetworks is set: tcp:22 (and tcp:5986 when a Windows image is built) from the primary IPv4 range of subnetwork to the build VM service account, in the subnetwork's network. Null otherwise; on the module's own network the module creates it."
  value = local.image_build && local.shared_vpc ? {
    project                 = local.build_host
    subnetwork              = local.build_subnetwork
    direction               = "INGRESS"
    protocol                = "tcp"
    ports                   = local.build_access_ports
    target_service_accounts = [google_service_account.build_vm[0].email]
  } : null
}
