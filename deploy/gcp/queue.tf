resource "google_cloud_tasks_queue" "messages" {
  name     = var.name
  location = var.region

  rate_limits {
    max_concurrent_dispatches = var.queue_max_concurrent_dispatches
    max_dispatches_per_second = var.queue_max_dispatches_per_second
  }

  retry_config {
    max_attempts       = -1
    max_retry_duration = "604800s"
    min_backoff        = "5s"
    max_backoff        = "300s"
    max_doublings      = 6
  }

  depends_on = [google_project_service.apis]
}

resource "google_cloud_scheduler_job" "tick" {
  name             = "${var.name}-tick"
  region           = var.region
  description      = "Spotlane periodic tick: reap orphaned VMs, time out stuck jobs, refresh prices."
  schedule         = "* * * * *"
  time_zone        = "Etc/UTC"
  attempt_deadline = "120s"

  retry_config {
    retry_count = 0
  }

  http_target {
    http_method = "POST"
    uri         = "${local.internal_url}/internal/v1/tick"

    oidc_token {
      service_account_email = google_service_account.scheduler.email
      audience              = local.internal_url
    }
  }

  depends_on = [google_cloud_run_v2_service_iam_member.internal_invoker_scheduler]
}
