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
  github = {
    app_id = 123456
  }
}

run "off_by_default" {
  command = apply

  assert {
    condition     = !can(yamldecode(output.server_config).telemetry) && !can(yamldecode(output.server_config).alerts)
    error_message = "older servers reject the telemetry and alerts keys, so neither may be emitted by default"
  }

  assert {
    condition     = length(output.monitoring_secret_ids) == 0 && alltrue([for k in keys(google_secret_manager_secret.runtime) : !startswith(k, "telemetry/") && !startswith(k, "alerts/")])
    error_message = "no metrics or alert secret may exist by default"
  }

  assert {
    condition     = alltrue([for s in google_cloud_run_v2_service.this : length(s.template[0].containers[0].env) == 6])
    error_message = "the services must get no extra environment by default"
  }
}

run "otlp_without_headers" {
  command = apply

  variables {
    otlp = {
      endpoint = "http://collector.example.com:4318"
    }
  }

  assert {
    condition     = yamldecode(output.server_config).telemetry == { otlp = { endpoint = "http://collector.example.com:4318", temporality = "cumulative" } }
    error_message = "a plain endpoint must emit only endpoint and temporality"
  }

  assert {
    condition     = !can(yamldecode(output.server_config).alerts) && length(output.monitoring_secret_ids) == 0
    error_message = "metrics without headers must create no secret and no alerts"
  }
}

run "slack_only" {
  command = apply

  variables {
    alerts_slack = true
  }

  assert {
    condition     = yamldecode(output.server_config).alerts == { slack = { urlSecret = "alerts/slack-webhook-url" } } && !can(yamldecode(output.server_config).telemetry)
    error_message = "alerts_slack must emit only the Slack destination"
  }

  assert {
    condition     = jsonencode(output.monitoring_secret_ids) == jsonencode({ "alerts/slack-webhook-url" = "spotlane-alerts_2Fslack-webhook-url" })
    error_message = "alerts_slack must create only the Slack secret"
  }
}

run "webhook_only" {
  command = apply

  variables {
    alerts_webhook_url = "https://hooks.example.com/spotlane?source=ci"
  }

  assert {
    condition     = yamldecode(output.server_config).alerts == { webhook = { url = "https://hooks.example.com/spotlane?source=ci", signingSecret = "alerts/webhook-signing-secret" } }
    error_message = "alerts_webhook_url must emit only the webhook destination"
  }

  assert {
    condition     = jsonencode(output.monitoring_secret_ids) == jsonencode({ "alerts/webhook-signing-secret" = "spotlane-alerts_2Fwebhook-signing-secret" })
    error_message = "alerts_webhook_url must create only the signing secret"
  }
}

run "email_without_authentication" {
  command = apply

  variables {
    alerts_email = {
      host = "smtp.example.com"
      from = "Spotlane CI <ci@example.com>"
      to   = ["ops@example.com"]
    }
  }

  assert {
    condition = yamldecode(output.server_config).alerts == {
      email = {
        host = "smtp.example.com"
        port = 587
        from = "Spotlane CI <ci@example.com>"
        to   = ["ops@example.com"]
      }
    }
    error_message = "email without username must emit no credentials"
  }

  assert {
    condition     = length(output.monitoring_secret_ids) == 0
    error_message = "email without username needs no secret"
  }
}

run "everything" {
  command = apply

  variables {
    otlp = {
      endpoint            = "https://otlp.example.com/otlp"
      temporality         = "delta"
      headers             = true
      resource_attributes = { "deployment.environment.name" = "prod" }
    }
    alerts_slack       = true
    alerts_webhook_url = "https://hooks.example.com/spotlane"
    alerts_email = {
      host     = "smtp.example.com"
      port     = 2587
      from     = "ci@example.com"
      to       = ["ops@example.com", "oncall@example.com"]
      username = "apikey"
    }
  }

  assert {
    condition = yamldecode(output.server_config).telemetry == {
      otlp = {
        endpoint           = "https://otlp.example.com/otlp"
        temporality        = "delta"
        headersSecret      = "telemetry/otlp-headers"
        resourceAttributes = { "deployment.environment.name" = "prod" }
      }
    }
    error_message = "rendered telemetry section is wrong"
  }

  assert {
    condition = yamldecode(output.server_config).alerts == {
      slack   = { urlSecret = "alerts/slack-webhook-url" }
      webhook = { url = "https://hooks.example.com/spotlane", signingSecret = "alerts/webhook-signing-secret" }
      email = {
        host           = "smtp.example.com"
        port           = 2587
        from           = "ci@example.com"
        to             = ["ops@example.com", "oncall@example.com"]
        username       = "apikey"
        passwordSecret = "alerts/smtp-password"
      }
    }
    error_message = "rendered alerts section is wrong"
  }

  assert {
    condition = jsonencode(output.monitoring_secret_ids) == jsonencode({
      "telemetry/otlp-headers"        = "spotlane-telemetry_2Fotlp-headers"
      "alerts/slack-webhook-url"      = "spotlane-alerts_2Fslack-webhook-url"
      "alerts/webhook-signing-secret" = "spotlane-alerts_2Fwebhook-signing-secret"
      "alerts/smtp-password"          = "spotlane-alerts_2Fsmtp-password"
    })
    error_message = "secret IDs must follow the server's encoding"
  }

  assert {
    condition = alltrue([for k, id in output.monitoring_secret_ids :
      google_secret_manager_secret.runtime[k].secret_id == id &&
      google_secret_manager_secret_iam_member.controller_runtime[k].role == "roles/secretmanager.secretAccessor" &&
      google_secret_manager_secret_iam_member.controller_writable[k].role == "roles/secretmanager.secretVersionAdder"
    ])
    error_message = "the controller must read and write every metrics and alert secret"
  }

  assert {
    condition = (
      length(google_secret_manager_secret_version.otlp_headers) == 0 &&
      length(google_secret_manager_secret_version.alerts_slack_webhook_url) == 0 &&
      length(google_secret_manager_secret_version.alerts_webhook_signing_secret) == 0 &&
      length(google_secret_manager_secret_version.alerts_smtp_password) == 0
    )
    error_message = "secrets must stay empty until their version is set"
  }
}

run "secret_values_written_when_versioned" {
  command = plan

  variables {
    otlp                                  = { endpoint = "https://otlp.example.com", headers = true }
    otlp_headers                          = "test-headers"
    otlp_headers_version                  = 1
    alerts_slack                          = true
    alerts_slack_webhook_url              = "https://hooks.example.com/slack"
    alerts_slack_webhook_url_version      = 2
    alerts_webhook_url                    = "https://hooks.example.com/spotlane"
    alerts_webhook_signing_secret         = "test-signing"
    alerts_webhook_signing_secret_version = 3
    alerts_email                          = { host = "smtp.example.com", from = "ci@example.com", to = ["ops@example.com"], username = "apikey" }
    alerts_smtp_password                  = "test-password"
    alerts_smtp_password_version          = 4
  }

  assert {
    condition = [
      google_secret_manager_secret_version.otlp_headers[0].secret_data_wo_version,
      google_secret_manager_secret_version.alerts_slack_webhook_url[0].secret_data_wo_version,
      google_secret_manager_secret_version.alerts_webhook_signing_secret[0].secret_data_wo_version,
      google_secret_manager_secret_version.alerts_smtp_password[0].secret_data_wo_version,
    ] == ["1", "2", "3", "4"]
    error_message = "each value must be written with its own version"
  }

  assert {
    condition = alltrue([for s in google_cloud_run_v2_service.this : {
      for e in s.template[0].containers[0].env : e.name => e.value if can(regex("^SPOTLANE_(OTLP|ALERTS)_", e.name))
      } == {
      SPOTLANE_OTLP_HEADERS_VERSION                  = "1"
      SPOTLANE_ALERTS_SLACK_WEBHOOK_URL_VERSION      = "2"
      SPOTLANE_ALERTS_WEBHOOK_SIGNING_SECRET_VERSION = "3"
      SPOTLANE_ALERTS_SMTP_PASSWORD_VERSION          = "4"
    }])
    error_message = "a new secret version must roll both services"
  }
}

run "otlp_endpoint_without_scheme_rejected" {
  command = plan

  variables {
    otlp = {
      endpoint = "otlp.example.com"
    }
  }

  expect_failures = [var.otlp]
}

run "otlp_endpoint_with_credentials_rejected" {
  command = plan

  variables {
    otlp = {
      endpoint = "https://user:pass@otlp.example.com"
    }
  }

  expect_failures = [var.otlp]
}

run "otlp_endpoint_with_query_rejected" {
  command = plan

  variables {
    otlp = {
      endpoint = "https://otlp.example.com?key=1"
    }
  }

  expect_failures = [var.otlp]
}

run "otlp_headers_over_http_rejected" {
  command = plan

  variables {
    otlp = {
      endpoint = "http://otlp.example.com"
      headers  = true
    }
  }

  expect_failures = [var.otlp]
}

run "otlp_temporality_rejected" {
  command = plan

  variables {
    otlp = {
      endpoint    = "https://otlp.example.com"
      temporality = "gauge"
    }
  }

  expect_failures = [var.otlp]
}

run "otlp_empty_attribute_key_rejected" {
  command = plan

  variables {
    otlp = {
      endpoint            = "https://otlp.example.com"
      resource_attributes = { " " = "x" }
    }
  }

  expect_failures = [var.otlp]
}

run "alerts_webhook_http_rejected" {
  command = plan

  variables {
    alerts_webhook_url = "http://hooks.example.com"
  }

  expect_failures = [var.alerts_webhook_url]
}

run "alerts_webhook_credentials_rejected" {
  command = plan

  variables {
    alerts_webhook_url = "https://user@hooks.example.com/a"
  }

  expect_failures = [var.alerts_webhook_url]
}

run "alerts_email_host_with_port_rejected" {
  command = plan

  variables {
    alerts_email = {
      host = "smtp.example.com:587"
      from = "ci@example.com"
      to   = ["ops@example.com"]
    }
  }

  expect_failures = [var.alerts_email]
}

run "alerts_email_port_rejected" {
  command = plan

  variables {
    alerts_email = {
      host = "smtp.example.com"
      from = "ci@example.com"
      to   = ["ops@example.com"]
      port = 70000
    }
  }

  expect_failures = [var.alerts_email]
}

run "alerts_email_from_rejected" {
  command = plan

  variables {
    alerts_email = {
      host = "smtp.example.com"
      from = "spotlane"
      to   = ["ops@example.com"]
    }
  }

  expect_failures = [var.alerts_email]
}

run "alerts_email_without_recipients_rejected" {
  command = plan

  variables {
    alerts_email = {
      host = "smtp.example.com"
      from = "ci@example.com"
      to   = []
    }
  }

  expect_failures = [var.alerts_email]
}

run "alerts_email_recipient_rejected" {
  command = plan

  variables {
    alerts_email = {
      host = "smtp.example.com"
      from = "ci@example.com"
      to   = ["ops@example.com", "ops"]
    }
  }

  expect_failures = [var.alerts_email]
}

run "alerts_email_empty_username_rejected" {
  command = plan

  variables {
    alerts_email = {
      host     = "smtp.example.com"
      from     = "ci@example.com"
      to       = ["ops@example.com"]
      username = ""
    }
  }

  expect_failures = [var.alerts_email]
}

run "otlp_endpoint_with_non_numeric_port_rejected" {
  command = plan

  variables {
    otlp = {
      endpoint = "https://c.example.com:port"
    }
  }

  expect_failures = [var.otlp]
}

run "alerts_webhook_with_non_numeric_port_rejected" {
  command = plan

  variables {
    alerts_webhook_url = "https://c.example.com:port"
  }

  expect_failures = [var.alerts_webhook_url]
}

run "otlp_endpoint_with_invalid_percent_escape_rejected" {
  command = plan

  variables {
    otlp = {
      endpoint = "https://c.example.com/a%zz"
    }
  }

  expect_failures = [var.otlp]
}

run "alerts_webhook_with_invalid_percent_escape_rejected" {
  command = plan

  variables {
    alerts_webhook_url = "https://c.example.com/a%zz"
  }

  expect_failures = [var.alerts_webhook_url]
}

run "otlp_endpoint_with_truncated_percent_escape_rejected" {
  command = plan

  variables {
    otlp = {
      endpoint = "https://c.example.com/100%"
    }
  }

  expect_failures = [var.otlp]
}

run "alerts_webhook_with_truncated_percent_escape_rejected" {
  command = plan

  variables {
    alerts_webhook_url = "https://c.example.com/100%"
  }

  expect_failures = [var.alerts_webhook_url]
}

run "url_with_port_and_percent_escape_accepted" {
  command = plan

  variables {
    otlp = {
      endpoint = "https://otlp.example.com:4318/a%20b"
    }
    alerts_webhook_url = "https://hooks.example.com:8443/a%2Fb?c=%20d"
  }
}
