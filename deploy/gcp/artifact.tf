resource "google_artifact_registry_repository" "ghcr" {
  count = var.artifact_registry_mirror ? 1 : 0

  repository_id = local.mirror_repo
  location      = var.region
  format        = "DOCKER"
  mode          = "REMOTE_REPOSITORY"
  description   = "Pull-through cache of ghcr.io for the spotlane-server image."
  kms_key_name  = var.kms_key

  remote_repository_config {
    description = "ghcr.io"
    common_repository {
      uri = "https://ghcr.io"
    }
  }

  depends_on = [google_project_service.apis, google_kms_crypto_key_iam_member.cmek]
}

resource "google_artifact_registry_repository_iam_member" "run_agent_reader" {
  count = var.artifact_registry_mirror ? 1 : 0

  project    = google_artifact_registry_repository.ghcr[0].project
  location   = google_artifact_registry_repository.ghcr[0].location
  repository = google_artifact_registry_repository.ghcr[0].name
  role       = "roles/artifactregistry.reader"
  member     = local.run_service_agent
}
