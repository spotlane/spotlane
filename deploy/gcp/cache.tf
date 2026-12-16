locals {
  cache = var.object_storage_cache && var.github != null

  cache_cfg = local.cache ? {
    cache = {
      retentionDays = var.cache_retention_days
      gcp = {
        bucket         = google_storage_bucket.cache[0].name
        serviceAccount = google_service_account.controller.email
      }
    }
  } : {}
}

resource "google_storage_bucket" "cache" {
  count = local.cache ? 1 : 0

  name                        = "${var.project_id}-${var.name}-cache"
  location                    = var.region
  storage_class               = "STANDARD"
  uniform_bucket_level_access = true
  public_access_prevention    = "enforced"
  force_destroy               = !var.deletion_protection

  soft_delete_policy {
    retention_duration_seconds = 0
  }

  dynamic "encryption" {
    for_each = local.cmek ? [var.kms_key] : []
    content {
      default_kms_key_name = encryption.value
    }
  }

  lifecycle_rule {
    condition {
      age            = var.cache_retention_days
      matches_prefix = ["cache/"]
    }
    action {
      type = "Delete"
    }
  }

  lifecycle_rule {
    condition {
      age            = 1
      matches_prefix = ["cache-parts/"]
    }
    action {
      type = "Delete"
    }
  }

  depends_on = [google_project_service.apis, google_kms_crypto_key_iam_member.cmek]
}

resource "google_storage_bucket_iam_member" "controller_cache_objects" {
  count = local.cache ? 1 : 0

  bucket = google_storage_bucket.cache[0].name
  role   = "roles/storage.objectUser"
  member = google_service_account.controller.member
}
