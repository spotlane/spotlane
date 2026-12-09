resource "google_firestore_database" "this" {
  name                    = var.firestore_database
  location_id             = local.firestore_loc
  type                    = "FIRESTORE_NATIVE"
  concurrency_mode        = "OPTIMISTIC"
  delete_protection_state = var.deletion_protection ? "DELETE_PROTECTION_ENABLED" : "DELETE_PROTECTION_DISABLED"
  deletion_policy         = var.firestore_deletion_policy

  dynamic "cmek_config" {
    for_each = local.firestore_kms_key == null ? [] : [local.firestore_kms_key]
    content {
      kms_key_name = cmek_config.value
    }
  }

  depends_on = [google_project_service.apis, google_kms_crypto_key_iam_member.cmek]
}

resource "google_firestore_index" "jobs_org_state_queued" {
  database   = google_firestore_database.this.name
  collection = "jobs"

  fields {
    field_path = "orgId"
    order      = "ASCENDING"
  }
  fields {
    field_path = "state"
    order      = "ASCENDING"
  }
  fields {
    field_path = "queuedAt"
    order      = "ASCENDING"
  }
}

resource "google_firestore_index" "jobs_org_queued" {
  database   = google_firestore_database.this.name
  collection = "jobs"

  fields {
    field_path = "orgId"
    order      = "ASCENDING"
  }
  fields {
    field_path = "queuedAt"
    order      = "ASCENDING"
  }
}

resource "google_firestore_index" "jobs_state_queued" {
  database   = google_firestore_database.this.name
  collection = "jobs"

  fields {
    field_path = "state"
    order      = "ASCENDING"
  }
  fields {
    field_path = "queuedAt"
    order      = "ASCENDING"
  }
}

resource "google_firestore_index" "instances_org_state_launched" {
  database   = google_firestore_database.this.name
  collection = "instances"

  fields {
    field_path = "orgId"
    order      = "ASCENDING"
  }
  fields {
    field_path = "state"
    order      = "ASCENDING"
  }
  fields {
    field_path = "launchedAt"
    order      = "ASCENDING"
  }
}

resource "google_firestore_index" "instances_org_launched" {
  database   = google_firestore_database.this.name
  collection = "instances"

  fields {
    field_path = "orgId"
    order      = "ASCENDING"
  }
  fields {
    field_path = "launchedAt"
    order      = "ASCENDING"
  }
}

resource "google_firestore_index" "instances_state_launched" {
  database   = google_firestore_database.this.name
  collection = "instances"

  fields {
    field_path = "state"
    order      = "ASCENDING"
  }
  fields {
    field_path = "launchedAt"
    order      = "ASCENDING"
  }
}

resource "google_firestore_index" "jobs_org_state_queued_desc" {
  database   = google_firestore_database.this.name
  collection = "jobs"

  fields {
    field_path = "orgId"
    order      = "ASCENDING"
  }
  fields {
    field_path = "state"
    order      = "ASCENDING"
  }
  fields {
    field_path = "queuedAt"
    order      = "DESCENDING"
  }
}

resource "google_firestore_index" "jobs_org_queued_desc" {
  database   = google_firestore_database.this.name
  collection = "jobs"

  fields {
    field_path = "orgId"
    order      = "ASCENDING"
  }
  fields {
    field_path = "queuedAt"
    order      = "DESCENDING"
  }
}

resource "google_firestore_index" "jobs_state_queued_desc" {
  database   = google_firestore_database.this.name
  collection = "jobs"

  fields {
    field_path = "state"
    order      = "ASCENDING"
  }
  fields {
    field_path = "queuedAt"
    order      = "DESCENDING"
  }
}

resource "google_firestore_index" "jobs_history_queued_desc" {
  database   = google_firestore_database.this.name
  collection = "jobs"

  fields {
    field_path = "historyKey"
    order      = "ASCENDING"
  }
  fields {
    field_path = "queuedAt"
    order      = "DESCENDING"
  }
}

resource "google_firestore_index" "instances_org_state_launched_desc" {
  database   = google_firestore_database.this.name
  collection = "instances"

  fields {
    field_path = "orgId"
    order      = "ASCENDING"
  }
  fields {
    field_path = "state"
    order      = "ASCENDING"
  }
  fields {
    field_path = "launchedAt"
    order      = "DESCENDING"
  }
}

resource "google_firestore_index" "instances_org_launched_desc" {
  database   = google_firestore_database.this.name
  collection = "instances"

  fields {
    field_path = "orgId"
    order      = "ASCENDING"
  }
  fields {
    field_path = "launchedAt"
    order      = "DESCENDING"
  }
}

resource "google_firestore_index" "instances_state_launched_desc" {
  database   = google_firestore_database.this.name
  collection = "instances"

  fields {
    field_path = "state"
    order      = "ASCENDING"
  }
  fields {
    field_path = "launchedAt"
    order      = "DESCENDING"
  }
}

resource "google_firestore_field" "body_exemption" {
  for_each = toset(["jobs", "instances", "orgSettings"])

  database   = google_firestore_database.this.name
  collection = each.value
  field      = "body"

  index_config {}
}

resource "google_firestore_field" "ephemeral_ttl" {
  database   = google_firestore_database.this.name
  collection = "ephemeral"
  field      = "expireAt"

  ttl_config {}
  index_config {}
}

resource "google_firestore_field" "spend_ttl" {
  database   = google_firestore_database.this.name
  collection = "spend"
  field      = "expireAt"

  ttl_config {}
  index_config {}
}

resource "google_firestore_field" "spend_repo_exemption" {
  database   = google_firestore_database.this.name
  collection = "spend"
  field      = "repo"

  index_config {}
}

resource "google_storage_bucket" "blobs" {
  name                        = "${var.project_id}-${var.name}"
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
      age            = var.telemetry_retention_days
      matches_prefix = ["telemetry/"]
    }
    action {
      type = "Delete"
    }
  }

  lifecycle_rule {
    condition {
      age            = var.bootstrap_retention_days
      matches_prefix = ["bootstrap/"]
    }
    action {
      type = "Delete"
    }
  }

  depends_on = [google_project_service.apis, google_kms_crypto_key_iam_member.cmek]
}
