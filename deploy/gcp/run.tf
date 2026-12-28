locals {
  services = {
    public = {
      name          = local.public_service
      routes        = "public"
      ingress       = "INGRESS_TRAFFIC_ALL"
      iam_disabled  = true
      audiences     = []
      max_instances = var.max_instances_public
      timeout       = "60s"
    }
    internal = {
      name          = local.internal_service
      routes        = "internal"
      ingress       = "INGRESS_TRAFFIC_INTERNAL_ONLY"
      iam_disabled  = false
      audiences     = [local.internal_url]
      max_instances = var.max_instances_internal
      timeout       = "300s"
    }
  }
}

resource "google_cloud_run_v2_service" "this" {
  for_each = local.services

  name                 = each.value.name
  location             = var.region
  ingress              = each.value.ingress
  invoker_iam_disabled = each.value.iam_disabled
  custom_audiences     = each.value.audiences
  deletion_protection  = var.deletion_protection

  template {
    service_account                  = google_service_account.controller.email
    encryption_key                   = var.kms_key
    timeout                          = each.value.timeout
    max_instance_request_concurrency = 40

    scaling {
      min_instance_count = 0
      max_instance_count = each.value.max_instances
    }

    containers {
      image = local.server_image

      resources {
        cpu_idle          = true
        startup_cpu_boost = true
        limits = {
          cpu    = "1"
          memory = "512Mi"
        }
      }

      env {
        name  = "SPOTLANE_SERVER_CONFIG"
        value = "${local.config_mount}/${local.config_filename}"
      }
      env {
        name  = "SPOTLANE_ROUTES"
        value = each.value.routes
      }
      env {
        name  = "SPOTLANE_KEYS_VERSION"
        value = tostring(var.keys_version)
      }
      env {
        name  = "SPOTLANE_CI_SECRETS_VERSION"
        value = tostring(var.ci_secrets_version)
      }
      env {
        name  = "SPOTLANE_AUTH_KEYS_VERSION"
        value = tostring(var.auth_keys_version)
      }
      env {
        name  = "SPOTLANE_OIDC_CLIENT_SECRET_VERSION"
        value = tostring(var.oidc_client_secret_version)
      }

      dynamic "env" {
        for_each = local.monitoring_secret_versions
        content {
          name  = "SPOTLANE_${env.key}_VERSION"
          value = tostring(env.value)
        }
      }

      volume_mounts {
        name       = "config"
        mount_path = local.config_mount
      }
    }

    volumes {
      name = "config"
      secret {
        secret = google_secret_manager_secret.server_config.secret_id
        items {
          version = google_secret_manager_secret_version.server_config.version
          path    = local.config_filename
          mode    = 292
        }
      }
    }
  }

  depends_on = [
    google_secret_manager_secret_iam_member.controller_runtime,
    google_secret_manager_secret_iam_member.controller_server_config,
    google_secret_manager_secret_version.token_key,
    google_secret_manager_secret_version.internal_key,
    google_secret_manager_secret_version.github_private_key,
    google_secret_manager_secret_version.github_webhook_secret,
    google_secret_manager_secret_version.gitlab_api_token,
    google_secret_manager_secret_version.gitlab_webhook_secret,
    google_secret_manager_secret_version.buildkite_webhook_secret,
    google_secret_manager_secret_version.buildkite_agent_token,
    google_secret_manager_secret_version.buildkite_api_token,
    google_secret_manager_secret_version.admin_token,
    google_secret_manager_secret_version.session_keys,
    google_secret_manager_secret_version.oidc_client_secret,
    google_secret_manager_secret_version.otlp_headers,
    google_secret_manager_secret_version.alerts_slack_webhook_url,
    google_secret_manager_secret_version.alerts_webhook_signing_secret,
    google_secret_manager_secret_version.alerts_smtp_password,
    google_secret_manager_secret_iam_member.controller_writable,
    google_project_iam_member.controller_firestore,
    google_project_iam_member.controller_compute,
    google_service_account_iam_member.controller_act_as_runner,
    google_service_account_iam_member.controller_act_as_self,
    google_service_account_iam_member.controller_sign_blob_self,
    google_service_account_iam_member.tasks_agent_act_as_controller,
    google_cloud_tasks_queue_iam_member.controller_enqueue,
    google_storage_bucket_iam_member.controller_objects,
    google_storage_bucket_iam_member.controller_cache_objects,
    google_firestore_index.jobs_org_state_queued,
    google_firestore_index.jobs_org_queued,
    google_firestore_index.jobs_state_queued,
    google_firestore_index.instances_org_state_launched,
    google_firestore_index.instances_org_launched,
    google_firestore_index.instances_state_launched,
    google_firestore_index.jobs_org_state_queued_desc,
    google_firestore_index.jobs_org_queued_desc,
    google_firestore_index.jobs_state_queued_desc,
    google_firestore_index.jobs_history_queued_desc,
    google_firestore_index.instances_org_state_launched_desc,
    google_firestore_index.instances_org_launched_desc,
    google_firestore_index.instances_state_launched_desc,
    google_firestore_field.body_exemption,
    google_firestore_field.ephemeral_ttl,
    google_firestore_field.spend_ttl,
    google_firestore_field.spend_repo_exemption,
    google_artifact_registry_repository_iam_member.run_agent_reader,
    google_kms_crypto_key_iam_member.cmek,
  ]
}
