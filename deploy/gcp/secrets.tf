locals {
  ci_secret_ids = merge(
    var.github == null ? {} : {
      "github/private-key"    = "${local.secret_prefix}github_2Fprivate-key"
      "github/webhook-secret" = "${local.secret_prefix}github_2Fwebhook-secret"
    },
    var.gitlab == null ? {} : {
      "gitlab/api-token"      = "${local.secret_prefix}gitlab_2Fapi-token"
      "gitlab/webhook-secret" = "${local.secret_prefix}gitlab_2Fwebhook-secret"
    },
    !var.buildkite ? {} : {
      "buildkite/webhook-secret" = "${local.secret_prefix}buildkite_2Fwebhook-secret"
      "buildkite/agent-token"    = "${local.secret_prefix}buildkite_2Fagent-token"
      "buildkite/api-token"      = "${local.secret_prefix}buildkite_2Fapi-token"
    },
  )

  key_secret_ids = {
    "token-key"    = "${local.secret_prefix}token-key"
    "internal-key" = "${local.secret_prefix}internal-key"
  }

  auth_secret_ids = merge(
    {
      "auth/admin-token"  = "${local.secret_prefix}auth_2Fadmin-token"
      "auth/session-keys" = "${local.secret_prefix}auth_2Fsession-keys"
    },
    local.has_oidc_client_secret ? { (local.oidc_client_secret_name) = "${local.secret_prefix}auth_2Foidc-client-secret" } : {},
  )

  monitoring_secret_ids = merge(
    local.has_otlp_headers ? { "telemetry/otlp-headers" = "${local.secret_prefix}telemetry_2Fotlp-headers" } : {},
    var.alerts_slack ? { "alerts/slack-webhook-url" = "${local.secret_prefix}alerts_2Fslack-webhook-url" } : {},
    var.alerts_webhook_url != null ? { "alerts/webhook-signing-secret" = "${local.secret_prefix}alerts_2Fwebhook-signing-secret" } : {},
    local.has_smtp_password ? { "alerts/smtp-password" = "${local.secret_prefix}alerts_2Fsmtp-password" } : {},
  )

  monitoring_secret_versions = {
    for k, v in {
      OTLP_HEADERS                  = local.has_otlp_headers ? var.otlp_headers_version : 0
      ALERTS_SLACK_WEBHOOK_URL      = var.alerts_slack ? var.alerts_slack_webhook_url_version : 0
      ALERTS_WEBHOOK_SIGNING_SECRET = var.alerts_webhook_url != null ? var.alerts_webhook_signing_secret_version : 0
      ALERTS_SMTP_PASSWORD          = local.has_smtp_password ? var.alerts_smtp_password_version : 0
    } : k => v if v > 0
  }

  writable_secret_ids = merge(
    { "auth/session-keys" = local.auth_secret_ids["auth/session-keys"] },
    local.ci_secret_ids,
    local.monitoring_secret_ids,
  )

  runtime_secret_ids = merge(local.key_secret_ids, local.ci_secret_ids, local.auth_secret_ids, local.monitoring_secret_ids)
}

resource "google_secret_manager_secret" "runtime" {
  for_each = local.runtime_secret_ids

  secret_id = each.value
  labels = {
    spotlane-secret = replace(replace(each.key, "/", "_"), "-", "_")
  }

  dynamic "replication" {
    for_each = var.secret_automatic_replication ? [1] : []
    content {
      auto {}
    }
  }

  dynamic "replication" {
    for_each = var.secret_automatic_replication ? [] : [1]
    content {
      user_managed {
        dynamic "replicas" {
          for_each = local.secret_locations
          content {
            location = replicas.value
            dynamic "customer_managed_encryption" {
              for_each = lookup(local.secret_kms_keys, replicas.value, null) == null ? [] : [local.secret_kms_keys[replicas.value]]
              content {
                kms_key_name = customer_managed_encryption.value
              }
            }
          }
        }
      }
    }
  }

  depends_on = [google_project_service.apis, google_kms_crypto_key_iam_member.cmek]
}

resource "google_secret_manager_secret_iam_member" "controller_runtime" {
  for_each = local.runtime_secret_ids

  secret_id = google_secret_manager_secret.runtime[each.key].id
  role      = "roles/secretmanager.secretAccessor"
  member    = google_service_account.controller.member
}

ephemeral "random_password" "token_key" {
  length  = 64
  special = false
}

ephemeral "random_password" "internal_key" {
  length  = 64
  special = false
}

resource "google_secret_manager_secret_iam_member" "controller_writable" {
  for_each = local.writable_secret_ids

  secret_id = google_secret_manager_secret.runtime[each.key].id
  role      = "roles/secretmanager.secretVersionAdder"
  member    = google_service_account.controller.member
}

ephemeral "random_password" "admin_token" {
  length  = 64
  special = false
}

ephemeral "random_password" "session_key" {
  length  = 64
  special = false
}

resource "google_secret_manager_secret_version" "admin_token" {
  secret                 = google_secret_manager_secret.runtime["auth/admin-token"].id
  secret_data_wo         = ephemeral.random_password.admin_token.result
  secret_data_wo_version = var.auth_keys_version
}

resource "google_secret_manager_secret_version" "session_keys" {
  secret                 = google_secret_manager_secret.runtime["auth/session-keys"].id
  secret_data_wo         = ephemeral.random_password.session_key.result
  secret_data_wo_version = var.auth_keys_version
}

resource "google_secret_manager_secret_version" "oidc_client_secret" {
  count = local.has_oidc_client_secret && var.oidc_client_secret_version > 0 ? 1 : 0

  secret                 = google_secret_manager_secret.runtime[local.oidc_client_secret_name].id
  secret_data_wo         = var.oidc_client_secret
  secret_data_wo_version = var.oidc_client_secret_version
}

resource "google_secret_manager_secret_version" "token_key" {
  secret                 = google_secret_manager_secret.runtime["token-key"].id
  secret_data_wo         = ephemeral.random_password.token_key.result
  secret_data_wo_version = var.keys_version
}

resource "google_secret_manager_secret_version" "internal_key" {
  secret                 = google_secret_manager_secret.runtime["internal-key"].id
  secret_data_wo         = ephemeral.random_password.internal_key.result
  secret_data_wo_version = var.keys_version
}

resource "google_secret_manager_secret_version" "github_private_key" {
  count = var.github != null && var.ci_secrets_version > 0 ? 1 : 0

  secret                 = google_secret_manager_secret.runtime["github/private-key"].id
  secret_data_wo         = var.github_private_key
  secret_data_wo_version = var.ci_secrets_version
}

resource "google_secret_manager_secret_version" "github_webhook_secret" {
  count = var.github != null && var.ci_secrets_version > 0 ? 1 : 0

  secret                 = google_secret_manager_secret.runtime["github/webhook-secret"].id
  secret_data_wo         = var.github_webhook_secret
  secret_data_wo_version = var.ci_secrets_version
}

resource "google_secret_manager_secret_version" "gitlab_api_token" {
  count = var.gitlab != null && var.ci_secrets_version > 0 ? 1 : 0

  secret                 = google_secret_manager_secret.runtime["gitlab/api-token"].id
  secret_data_wo         = var.gitlab_api_token
  secret_data_wo_version = var.ci_secrets_version
}

resource "google_secret_manager_secret_version" "gitlab_webhook_secret" {
  count = var.gitlab != null && var.ci_secrets_version > 0 ? 1 : 0

  secret                 = google_secret_manager_secret.runtime["gitlab/webhook-secret"].id
  secret_data_wo         = var.gitlab_webhook_secret
  secret_data_wo_version = var.ci_secrets_version
}

resource "google_secret_manager_secret_version" "buildkite_webhook_secret" {
  count = var.buildkite && var.ci_secrets_version > 0 ? 1 : 0

  secret                 = google_secret_manager_secret.runtime["buildkite/webhook-secret"].id
  secret_data_wo         = var.buildkite_webhook_secret
  secret_data_wo_version = var.ci_secrets_version
}

resource "google_secret_manager_secret_version" "buildkite_agent_token" {
  count = var.buildkite && var.ci_secrets_version > 0 ? 1 : 0

  secret                 = google_secret_manager_secret.runtime["buildkite/agent-token"].id
  secret_data_wo         = var.buildkite_agent_token
  secret_data_wo_version = var.ci_secrets_version
}

resource "google_secret_manager_secret_version" "buildkite_api_token" {
  count = var.buildkite && var.buildkite_api_token_version > 0 ? 1 : 0

  secret                 = google_secret_manager_secret.runtime["buildkite/api-token"].id
  secret_data_wo         = var.buildkite_api_token
  secret_data_wo_version = var.buildkite_api_token_version
}

resource "google_secret_manager_secret_version" "otlp_headers" {
  count = local.has_otlp_headers && var.otlp_headers_version > 0 ? 1 : 0

  secret                 = google_secret_manager_secret.runtime["telemetry/otlp-headers"].id
  secret_data_wo         = var.otlp_headers
  secret_data_wo_version = var.otlp_headers_version
}

resource "google_secret_manager_secret_version" "alerts_slack_webhook_url" {
  count = var.alerts_slack && var.alerts_slack_webhook_url_version > 0 ? 1 : 0

  secret                 = google_secret_manager_secret.runtime["alerts/slack-webhook-url"].id
  secret_data_wo         = var.alerts_slack_webhook_url
  secret_data_wo_version = var.alerts_slack_webhook_url_version
}

resource "google_secret_manager_secret_version" "alerts_webhook_signing_secret" {
  count = var.alerts_webhook_url != null && var.alerts_webhook_signing_secret_version > 0 ? 1 : 0

  secret                 = google_secret_manager_secret.runtime["alerts/webhook-signing-secret"].id
  secret_data_wo         = var.alerts_webhook_signing_secret
  secret_data_wo_version = var.alerts_webhook_signing_secret_version
}

resource "google_secret_manager_secret_version" "alerts_smtp_password" {
  count = local.has_smtp_password && var.alerts_smtp_password_version > 0 ? 1 : 0

  secret                 = google_secret_manager_secret.runtime["alerts/smtp-password"].id
  secret_data_wo         = var.alerts_smtp_password
  secret_data_wo_version = var.alerts_smtp_password_version
}

resource "google_secret_manager_secret" "server_config" {
  secret_id = "${var.name}-server-config"

  dynamic "replication" {
    for_each = var.secret_automatic_replication ? [1] : []
    content {
      auto {}
    }
  }

  dynamic "replication" {
    for_each = var.secret_automatic_replication ? [] : [1]
    content {
      user_managed {
        dynamic "replicas" {
          for_each = local.secret_locations
          content {
            location = replicas.value
            dynamic "customer_managed_encryption" {
              for_each = lookup(local.secret_kms_keys, replicas.value, null) == null ? [] : [local.secret_kms_keys[replicas.value]]
              content {
                kms_key_name = customer_managed_encryption.value
              }
            }
          }
        }
      }
    }
  }

  depends_on = [google_project_service.apis, google_kms_crypto_key_iam_member.cmek]
}

resource "google_secret_manager_secret_version" "server_config" {
  secret      = google_secret_manager_secret.server_config.id
  secret_data = yamlencode(local.server_config)
}

resource "google_secret_manager_secret_iam_member" "controller_server_config" {
  secret_id = google_secret_manager_secret.server_config.id
  role      = "roles/secretmanager.secretAccessor"
  member    = google_service_account.controller.member
}
