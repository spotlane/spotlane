mock_provider "google" {
  source = "./tests/mocks/google"
}

mock_provider "google-beta" {
  source = "./tests/mocks/google-beta"
}

mock_provider "random" {}

run "example_plans" {
  command = plan

  variables {
    github_private_key    = "test-key"
    github_webhook_secret = "test-secret"
    image                 = "ghcr.io/spotlane/spotlane-server@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
    runner_image_builder  = "ghcr.io/spotlane/spotlane-image-builder@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
  }

  assert {
    condition     = length(google_cloud_run_v2_service.this) == 2
    error_message = "the example must plan both services"
  }

  assert {
    condition     = length(google_cloud_run_v2_job.builder) == 1 && length(output.runner_images) > 0
    error_message = "the example must plan the image builder and give the server runner images"
  }
}
