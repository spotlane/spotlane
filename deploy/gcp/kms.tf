locals {
  run_service_agent = "serviceAccount:service-${data.google_project.this.number}@serverless-robot-prod.iam.gserviceaccount.com"

  cmek_identities = local.cmek ? toset(concat(
    ["firestore.googleapis.com", "secretmanager.googleapis.com"],
    var.artifact_registry_mirror ? ["artifactregistry.googleapis.com"] : [],
  )) : toset([])

  cmek_grants = local.cmek ? merge(
    {
      firestore  = { key = local.firestore_kms_key, member = google_project_service_identity.cmek["firestore.googleapis.com"].member }
      storage    = { key = var.kms_key, member = data.google_storage_project_service_account.this[0].member }
      run        = { key = var.kms_key, member = local.run_service_agent }
      cloudtasks = { key = var.kms_key, member = google_project_service_identity.cloudtasks.member }
    },
    var.artifact_registry_mirror ? {
      artifactregistry = { key = var.kms_key, member = google_project_service_identity.cmek["artifactregistry.googleapis.com"].member }
    } : {},
    var.secret_automatic_replication ? {} : {
      for l in local.secret_cmek_locations : "secretmanager-${l}" => {
        key    = local.secret_kms_keys[l]
        member = google_project_service_identity.cmek["secretmanager.googleapis.com"].member
      }
    },
  ) : {}
}

resource "google_project_service_identity" "cmek" {
  provider = google-beta
  for_each = local.cmek_identities

  project = var.project_id
  service = each.value

  depends_on = [google_project_service.apis]
}

data "google_storage_project_service_account" "this" {
  count = local.cmek ? 1 : 0

  project = var.project_id

  depends_on = [google_project_service.apis]
}

resource "google_kms_crypto_key_iam_member" "cmek" {
  for_each = var.kms_grant_iam ? local.cmek_grants : {}

  crypto_key_id = each.value.key
  role          = "roles/cloudkms.cryptoKeyEncrypterDecrypter"
  member        = each.value.member
}
