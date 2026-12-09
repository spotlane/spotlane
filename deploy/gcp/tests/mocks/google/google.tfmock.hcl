mock_data "google_project" {
  defaults = {
    number = "123456789012"
  }
}

mock_resource "google_service_account" {
  defaults = {
    email  = "sa@example-ci.iam.gserviceaccount.com"
    member = "serviceAccount:sa@example-ci.iam.gserviceaccount.com"
    name   = "projects/example-ci/serviceAccounts/sa@example-ci.iam.gserviceaccount.com"
  }
}

mock_data "google_storage_project_service_account" {
  defaults = {
    email_address = "service-123456789012@gs-project-accounts.iam.gserviceaccount.com"
    member        = "serviceAccount:service-123456789012@gs-project-accounts.iam.gserviceaccount.com"
  }
}

mock_data "google_compute_address" {
  defaults = {
    address = "203.0.113.10"
  }
}
