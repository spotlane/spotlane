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
