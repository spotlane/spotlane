mock_provider "google" {
  source = "./tests/mocks/google"
}

mock_provider "google-beta" {
  source = "./tests/mocks/google-beta"
}

mock_provider "random" {}

variables {
  project_id = "example-ci"
  runner_images = {
    "ubuntu24-full-x64" = "projects/example-ci/global/images/spotlane-ubuntu24-x64"
  }
  github = {
    app_id = 123456
  }
}

run "pinned_image_default" {
  command = plan

  assert {
    condition     = can(regex("^ghcr\\.io/spotlane/spotlane-server@sha256:[0-9a-f]{64}$", var.image))
    error_message = "a release bundle must default image to the released GHCR digest"
  }

  assert {
    condition     = alltrue([for s in google_cloud_run_v2_service.this : s.template[0].containers[0].image == var.image])
    error_message = "both Cloud Run services must run the pinned image"
  }
}
