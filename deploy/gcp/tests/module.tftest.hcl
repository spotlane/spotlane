mock_provider "google" {
  source = "./tests/mocks/google"
}

mock_provider "google-beta" {
  source = "./tests/mocks/google-beta"
}

mock_provider "random" {}

variables {
  project_id           = "example-ci"
  image                = "ghcr.io/spotlane/spotlane-server@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  runner_image_builder = "ghcr.io/spotlane/spotlane-image-builder@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
  runner_images = {
    "ubuntu24-full-x64" = "projects/example-ci/global/images/spotlane-ubuntu24-x64"
  }
  github = {
    app_id = 123456
  }
}

run "defaults" {
  command = apply

  assert {
    condition     = alltrue([for s in google_cloud_run_v2_service.this : s.template[0].containers[0].image == var.image])
    error_message = "both Cloud Run services must run var.image"
  }

  assert {
    condition     = google_cloud_run_v2_service.this["public"].ingress == "INGRESS_TRAFFIC_ALL" && google_cloud_run_v2_service.this["public"].invoker_iam_disabled
    error_message = "public service must accept unauthenticated traffic"
  }

  assert {
    condition     = google_cloud_run_v2_service.this["internal"].ingress == "INGRESS_TRAFFIC_INTERNAL_ONLY" && !google_cloud_run_v2_service.this["internal"].invoker_iam_disabled
    error_message = "internal service must be internal-only with the invoker check"
  }

  assert {
    condition     = google_cloud_run_v2_service.this["internal"].custom_audiences == tolist(["https://spotlane-internal-123456789012.us-central1.run.app"])
    error_message = "internal service audience must be its deterministic URL"
  }

  assert {
    condition = alltrue([for api in [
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
    ] : contains(keys(google_project_service.apis), api)])
    error_message = "a required API is not enabled"
  }

  assert {
    condition     = alltrue([for s in google_project_service.apis : !s.disable_on_destroy])
    error_message = "APIs must stay enabled on destroy"
  }

  assert {
    condition = (
      google_firestore_index.jobs_history_queued_desc.collection == "jobs" &&
      [for f in google_firestore_index.jobs_history_queued_desc.fields : "${f.field_path}:${f.order}"] == ["historyKey:ASCENDING", "queuedAt:DESCENDING"]
    )
    error_message = "jobs_history_queued_desc must index jobs on historyKey asc, queuedAt desc"
  }

  assert {
    condition     = google_firestore_field.spend_ttl.collection == "spend" && google_firestore_field.spend_ttl.field == "expireAt" && length(google_firestore_field.spend_ttl.ttl_config) == 1
    error_message = "spend.expireAt must have a TTL policy"
  }

  assert {
    condition     = google_firestore_field.ephemeral_ttl.collection == "ephemeral" && google_firestore_field.ephemeral_ttl.field == "expireAt" && length(google_firestore_field.ephemeral_ttl.ttl_config) == 1
    error_message = "ephemeral.expireAt must have a TTL policy"
  }

  assert {
    condition = (
      google_firestore_field.spend_repo_exemption.collection == "spend" &&
      google_firestore_field.spend_repo_exemption.field == "repo" &&
      length(google_firestore_field.spend_repo_exemption.index_config) == 1 &&
      length(google_firestore_field.spend_repo_exemption.index_config[0].indexes) == 0
    )
    error_message = "spend.repo must be exempt from single-field indexing"
  }

  assert {
    condition     = toset(keys(google_firestore_field.body_exemption)) == toset(["jobs", "instances", "orgSettings"])
    error_message = "body must be exempt on jobs, instances and orgSettings"
  }

  assert {
    condition     = google_project_iam_member.controller_firestore.role == "roles/datastore.user" && strcontains(google_project_iam_member.controller_firestore.condition[0].expression, "databases/(default)")
    error_message = "controller Firestore access must be conditioned on the database"
  }

  assert {
    condition     = toset(keys(google_secret_manager_secret.runtime)) == toset(["token-key", "internal-key", "auth/admin-token", "auth/session-keys", "github/private-key", "github/webhook-secret"])
    error_message = "unexpected runtime secrets for a GitHub-only install"
  }

  assert {
    condition     = length(google_secret_manager_secret_version.github_private_key) == 0
    error_message = "ci_secrets_version = 0 must not write CI secret versions"
  }

  assert {
    condition     = output.control_plane_url == "https://spotlane-123456789012.us-central1.run.app"
    error_message = "control_plane_url must default to the deterministic run.app URL"
  }

  assert {
    condition     = output.github_webhook_url == "https://spotlane-123456789012.us-central1.run.app/webhooks/github" && output.gitlab_webhook_url == null && output.buildkite_webhook_url == null
    error_message = "webhook outputs must follow the enabled providers"
  }

  assert {
    condition     = output.admin_token_secret_id == "spotlane-auth_2Fadmin-token"
    error_message = "admin token secret ID must follow SecretID encoding"
  }

  assert {
    condition     = output.image == var.image && output.services == { public = "spotlane", internal = "spotlane-internal" }
    error_message = "image and services outputs are wrong"
  }

  assert {
    condition = (
      yamldecode(output.server_config).platform.gcp.internalURL == "https://spotlane-internal-123456789012.us-central1.run.app" &&
      yamldecode(output.server_config).platform.gcp.tickAuth == "cloud-run-iam" &&
      yamldecode(output.server_config).platform.gcp.databaseID == "(default)" &&
      yamldecode(output.server_config).ci.github.appID == 123456 &&
      yamldecode(output.server_config).images["ubuntu24-full-x64"].gcp == "projects/example-ci/global/images/spotlane-ubuntu24-x64"
    )
    error_message = "rendered server.yaml is wrong"
  }

  assert {
    condition     = google_cloud_scheduler_job.tick.http_target[0].uri == "https://spotlane-internal-123456789012.us-central1.run.app/internal/v1/tick"
    error_message = "tick must target the internal service"
  }
}

run "ci_secrets_written_when_versioned" {
  command = plan

  variables {
    ci_secrets_version    = 1
    github_private_key    = "test-key"
    github_webhook_secret = "test-secret"
  }

  assert {
    condition     = length(google_secret_manager_secret_version.github_private_key) == 1 && length(google_secret_manager_secret_version.github_webhook_secret) == 1
    error_message = "ci_secrets_version = 1 must write the GitHub secret versions"
  }
}

run "all_ci_providers" {
  command = plan

  variables {
    gitlab = {
      base_url = "https://gitlab.example.com"
    }
    buildkite = true
  }

  assert {
    condition = alltrue([for k in ["gitlab/api-token", "gitlab/webhook-secret", "buildkite/webhook-secret", "buildkite/agent-token", "buildkite/api-token"] :
    contains(keys(google_secret_manager_secret.runtime), k)])
    error_message = "GitLab and Buildkite secrets must exist when enabled"
  }
}

run "confidential_oidc" {
  command = plan

  variables {
    oidc = {
      issuer          = "https://login.example.com"
      client_id       = "spotlane"
      confidential    = true
      allowed_domains = ["example.com"]
    }
  }

  assert {
    condition     = contains(keys(google_secret_manager_secret.runtime), "auth/oidc-client-secret")
    error_message = "a confidential OIDC client needs its secret"
  }
}

run "no_ci_provider" {
  command = plan

  variables {
    github = null
  }

  expect_failures = [terraform_data.ci_check]
}

run "image_tag_rejected" {
  command = plan

  variables {
    image = "ghcr.io/spotlane/spotlane-server:v0.1.0"
  }

  expect_failures = [var.image]
}

run "control_plane_url_with_path_rejected" {
  command = plan

  variables {
    control_plane_url = "https://ci.example.com/spotlane"
  }

  expect_failures = [var.control_plane_url]
}

run "cache_bucket" {
  command = apply

  variables {
    cache_retention_days = 3
  }

  assert {
    condition = yamldecode(output.server_config).cache == {
      retentionDays = 3
      gcp = {
        bucket         = google_storage_bucket.cache[0].name
        serviceAccount = google_service_account.controller.email
      }
    }
    error_message = "the server must use the cache bucket"
  }

  assert {
    condition     = google_storage_bucket.cache[0].name != google_storage_bucket.blobs.name && google_storage_bucket.cache[0].public_access_prevention == "enforced" && google_storage_bucket.cache[0].uniform_bucket_level_access
    error_message = "the cache bucket must be separate and private"
  }

  assert {
    condition = {
      for r in google_storage_bucket.cache[0].lifecycle_rule : one(r.condition).matches_prefix[0] => one(r.condition).age
    } == { "cache/" = 3, "cache-parts/" = 1 }
    error_message = "entries and abandoned upload parts must expire"
  }

  assert {
    condition     = google_storage_bucket_iam_member.controller_cache_objects[0].role == "roles/storage.objectUser" && google_storage_bucket_iam_member.controller_cache_objects[0].bucket == google_storage_bucket.cache[0].name
    error_message = "the controller needs object access on the cache bucket only"
  }
}

run "cache_off" {
  command = apply

  variables {
    object_storage_cache = false
  }

  assert {
    condition     = length(google_storage_bucket.cache) == 0 && length(google_storage_bucket_iam_member.controller_cache_objects) == 0 && !can(yamldecode(output.server_config).cache) && output.cache_bucket == null
    error_message = "object_storage_cache = false must create and configure nothing"
  }
}

run "cache_retention_rejected" {
  command = plan

  variables {
    cache_retention_days = 0
  }

  expect_failures = [var.cache_retention_days]
}
