mock_provider "google" {
  source = "./tests/mocks/google"
}

mock_provider "google-beta" {
  source = "./tests/mocks/google-beta"
}

mock_provider "random" {}

variables {
  project_id           = "example-project"
  region               = "europe-west3"
  image                = "ghcr.io/spotlane/spotlane-server@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  runner_image_builder = "ghcr.io/spotlane/spotlane-image-builder@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
  runner_regions = {
    "europe-west3" = "10.80.0.0/20"
  }
  runner_images = {
    "ubuntu24-full-x64" = "projects/example-project/global/images/spotlane-ubuntu24-x64"
  }
  github = {
    app_id = 123456
  }
}

run "regional_policy" {
  command = apply

  assert {
    condition     = google_firestore_database.this.location_id == var.region
    error_message = "Firestore must be in region"
  }

  assert {
    condition     = upper(google_storage_bucket.blobs.location) == upper(var.region)
    error_message = "bucket must be in region"
  }

  assert {
    condition     = upper(google_storage_bucket.cache[0].location) == upper(var.region)
    error_message = "the cache bucket must be in region"
  }

  assert {
    condition     = google_cloud_tasks_queue.messages.location == var.region && google_cloud_scheduler_job.tick.region == var.region
    error_message = "Cloud Tasks and Cloud Scheduler must be in region"
  }

  assert {
    condition     = alltrue([for s in google_cloud_run_v2_service.this : s.location == var.region])
    error_message = "Cloud Run must be in region"
  }

  assert {
    condition = alltrue([for s in concat(values(google_secret_manager_secret.runtime), [google_secret_manager_secret.server_config]) :
      length(s.replication[0].auto) == 0 &&
      alltrue([for r in s.replication[0].user_managed[0].replicas : r.location == var.region])
    ])
    error_message = "every secret must use user-managed replication in region, never automatic"
  }

  assert {
    condition     = alltrue([for s in google_compute_subnetwork.runners : s.region == var.region])
    error_message = "runner subnets must be in the configured runner regions"
  }

  assert {
    condition     = contains(keys(google_project_service.apis), "serviceusage.googleapis.com") && !contains(keys(google_project_service.apis), "cloudkms.googleapis.com") && !contains(keys(google_project_service.apis), "artifactregistry.googleapis.com")
    error_message = "serviceusage must be enabled; cloudkms and artifactregistry only with their options"
  }

  assert {
    condition     = length(google_artifact_registry_repository.ghcr) == 0 && output.server_image == var.image
    error_message = "direct GHCR must stay the default"
  }

  assert {
    condition     = length(google_firestore_database.this.cmek_config) == 0 && length(google_storage_bucket.blobs.encryption) == 0 && length(google_kms_crypto_key_iam_member.cmek) == 0
    error_message = "no CMEK without kms_key"
  }

  assert {
    condition     = length(google_compute_network.runners) == 1 && yamldecode(output.server_config).clouds.gcp.network == google_compute_network.runners[0].id
    error_message = "the default mode creates the runner network"
  }

  assert {
    condition = (
      length(setintersection(google_project_iam_custom_role.compute.permissions, ["compute.snapshots.delete", "compute.snapshots.get", "compute.snapshots.useReadOnly"])) == 0 &&
      length(google_project_iam_member.controller_sticky.condition) == 1 &&
      strcontains(google_project_iam_member.controller_sticky.condition[0].expression, "/global/snapshots/spotlane-sticky-")
    )
    error_message = "reading, restoring and deleting snapshots must be limited to sticky disk snapshots"
  }

  assert {
    condition     = contains(google_project_iam_custom_role.compute.permissions, "compute.subnetworks.useExternalIp") && contains(google_project_iam_custom_role.compute.permissions, "compute.subnetworks.use")
    error_message = "the module's own subnets need use and useExternalIp"
  }

  assert {
    condition     = contains(google_project_iam_custom_role.compute.permissions, "compute.instances.start") && contains(google_project_iam_custom_role.compute.permissions, "compute.instances.stop")
    error_message = "stopped standbys need instances.start and instances.stop"
  }

  assert {
    condition     = output.shared_vpc_grants == []
    error_message = "no host grants without runner_subnetworks"
  }
}

run "no_external_ip" {
  command = apply

  variables {
    runner_external_ip = false
    runner_nat         = true
  }

  assert {
    condition     = keys(google_compute_router_nat.runners) == ["europe-west3"] && google_compute_router.runners["europe-west3"].network == google_compute_network.runners[0].id
    error_message = "runner_nat must create a router and NAT gateway per runner region on the runner network"
  }

  assert {
    condition     = google_compute_router_nat.runners["europe-west3"].source_subnetwork_ip_ranges_to_nat == "LIST_OF_SUBNETWORKS" && one(google_compute_router_nat.runners["europe-west3"].subnetwork).name == google_compute_subnetwork.runners["europe-west3"].id
    error_message = "NAT must cover only the runner subnet"
  }

  assert {
    condition     = !contains(google_project_iam_custom_role.compute.permissions, "compute.subnetworks.useExternalIp") && contains(google_project_iam_custom_role.compute.permissions, "compute.subnetworks.use")
    error_message = "without external IPs the controller must not hold useExternalIp"
  }

  assert {
    condition     = yamldecode(output.server_config).clouds.gcp.externalIP == false
    error_message = "server.yaml must turn external IPs off"
  }
}

run "private_jobs_need_nat" {
  command = apply

  variables {
    runner_image_build = false
  }

  assert {
    condition     = !contains(keys(yamldecode(output.server_config).clouds.gcp), "privateRegions")
    error_message = "without NAT no region may accept private=true jobs"
  }
}

run "private_jobs_next_to_external_ips" {
  command = apply

  variables {
    runner_nat = true
  }

  assert {
    condition     = yamldecode(output.server_config).clouds.gcp.externalIP == true && yamldecode(output.server_config).clouds.gcp.privateRegions == ["europe-west3"]
    error_message = "runner_nat must declare its regions for private=true jobs"
  }
}

run "private_jobs_on_shared_vpc" {
  command = apply

  variables {
    runner_private_regions = ["europe-west4"]
    runner_subnetworks = {
      "europe-west3" = "projects/host-project/regions/europe-west3/subnetworks/ci-runners"
      "europe-west4" = "projects/host-project/regions/europe-west4/subnetworks/ci-runners"
    }
  }

  assert {
    condition     = yamldecode(output.server_config).clouds.gcp.privateRegions == ["europe-west4"]
    error_message = "only the declared host NAT regions accept private=true jobs"
  }
}

run "private_regions_need_shared_vpc" {
  command = plan

  variables {
    runner_private_regions = ["europe-west3"]
  }

  expect_failures = [terraform_data.options_check]
}

run "shared_vpc_subnets" {
  command = apply

  variables {
    runner_external_ip = false
    runner_subnetworks = {
      "europe-west3" = "projects/host-project/regions/europe-west3/subnetworks/ci-runners"
      "europe-west4" = "https://www.googleapis.com/compute/v1/projects/host-project/regions/europe-west4/subnetworks/ci-runners"
    }
  }

  assert {
    condition     = length(google_compute_network.runners) == 0 && length(google_compute_subnetwork.runners) == 0
    error_message = "no network or subnet may be created with runner_subnetworks"
  }

  assert {
    condition = yamldecode(output.server_config).clouds.gcp.subnetworks == {
      "europe-west3" = "projects/host-project/regions/europe-west3/subnetworks/ci-runners"
      "europe-west4" = "projects/host-project/regions/europe-west4/subnetworks/ci-runners"
    }
    error_message = "server.yaml must carry the existing subnetworks, normalised to the partial URL"
  }

  assert {
    condition     = yamldecode(output.server_config).clouds.gcp.regions == ["europe-west3", "europe-west4"] && !can(yamldecode(output.server_config).clouds.gcp.network)
    error_message = "regions follow runner_subnetworks and no network is set"
  }

  assert {
    condition     = !contains(google_project_iam_custom_role.compute.permissions, "compute.subnetworks.use") && !contains(google_project_iam_custom_role.compute.permissions, "compute.subnetworks.useExternalIp")
    error_message = "subnet permissions come from the host project, not the service project role"
  }

  assert {
    condition = output.shared_vpc_grants == [
      { subnetwork = "projects/host-project/regions/europe-west3/subnetworks/ci-runners", role = "roles/compute.networkUser", member = "serviceAccount:sa@example-ci.iam.gserviceaccount.com" },
      { subnetwork = "projects/host-project/regions/europe-west4/subnetworks/ci-runners", role = "roles/compute.networkUser", member = "serviceAccount:sa@example-ci.iam.gserviceaccount.com" },
      { subnetwork = "projects/host-project/regions/europe-west3/subnetworks/ci-runners", role = "roles/compute.networkUser", member = "serviceAccount:sa@example-ci.iam.gserviceaccount.com" },
      { subnetwork = "projects/host-project/regions/europe-west3/subnetworks/ci-runners", role = "roles/compute.networkUser", member = "serviceAccount:service-123456789012@serverless-robot-prod.iam.gserviceaccount.com" },
    ]
    error_message = "shared_vpc_grants must list networkUser per subnet for the controller, and on the build subnet for the builder and the Cloud Run service agent"
  }
}

run "shared_vpc_region_mismatch_rejected" {
  command = plan

  variables {
    runner_subnetworks = {
      "europe-west3" = "projects/host-project/regions/europe-west4/subnetworks/ci-runners"
    }
  }

  expect_failures = [var.runner_subnetworks]
}

run "user_managed_replicas" {
  command = plan

  variables {
    secret_replica_locations = ["europe-west3", "europe-west4"]
  }

  assert {
    condition = alltrue([for s in values(google_secret_manager_secret.runtime) :
    [for r in s.replication[0].user_managed[0].replicas : r.location] == ["europe-west3", "europe-west4"]])
    error_message = "secret_replica_locations must set the replicas"
  }
}

run "automatic_replication_opt_in" {
  command = plan

  variables {
    secret_automatic_replication = true
  }

  assert {
    condition     = length(google_secret_manager_secret.server_config.replication[0].auto) == 1 && length(google_secret_manager_secret.server_config.replication[0].user_managed) == 0
    error_message = "secret_automatic_replication keeps automatic replication"
  }
}

run "artifact_registry_mirror" {
  command = apply

  variables {
    artifact_registry_mirror = true
  }

  assert {
    condition     = output.server_image == "europe-west3-docker.pkg.dev/example-project/spotlane-ghcr/spotlane/spotlane-server@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
    error_message = "image must be rewritten to the remote repository path with the same digest"
  }

  assert {
    condition     = alltrue([for s in google_cloud_run_v2_service.this : s.template[0].containers[0].image == output.server_image])
    error_message = "Cloud Run must pull through the remote repository"
  }

  assert {
    condition = (
      google_artifact_registry_repository.ghcr[0].location == var.region &&
      google_artifact_registry_repository.ghcr[0].mode == "REMOTE_REPOSITORY" &&
      google_artifact_registry_repository.ghcr[0].remote_repository_config[0].common_repository[0].uri == "https://ghcr.io"
    )
    error_message = "remote repository must proxy https://ghcr.io in region"
  }

  assert {
    condition     = google_artifact_registry_repository_iam_member.run_agent_reader[0].role == "roles/artifactregistry.reader" && google_artifact_registry_repository_iam_member.run_agent_reader[0].member == "serviceAccount:service-123456789012@serverless-robot-prod.iam.gserviceaccount.com"
    error_message = "the Cloud Run service agent must read the repository"
  }

  assert {
    condition     = contains(keys(google_project_service.apis), "artifactregistry.googleapis.com")
    error_message = "artifactregistry API must be enabled with the mirror"
  }

  assert {
    condition     = output.image == var.image
    error_message = "the pinned GHCR reference stays the input"
  }
}

run "artifact_registry_mirror_needs_ghcr" {
  command = plan

  variables {
    artifact_registry_mirror = true
    image                    = "europe-docker.pkg.dev/example-project/images/spotlane-server@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  }

  expect_failures = [terraform_data.options_check]
}

run "cmek" {
  command = apply

  variables {
    kms_key                  = "projects/kms-project/locations/europe-west3/keyRings/ci/cryptoKeys/spotlane"
    artifact_registry_mirror = true
  }

  assert {
    condition     = google_firestore_database.this.cmek_config[0].kms_key_name == var.kms_key
    error_message = "Firestore must use the key"
  }

  assert {
    condition     = google_storage_bucket.cache[0].encryption[0].default_kms_key_name == var.kms_key
    error_message = "the cache bucket must use the key"
  }

  assert {
    condition     = google_storage_bucket.blobs.encryption[0].default_kms_key_name == var.kms_key
    error_message = "the bucket must use the key"
  }

  assert {
    condition = alltrue([for s in concat(values(google_secret_manager_secret.runtime), [google_secret_manager_secret.server_config]) :
    s.replication[0].user_managed[0].replicas[0].customer_managed_encryption[0].kms_key_name == var.kms_key])
    error_message = "every secret replica must use the key"
  }

  assert {
    condition     = google_artifact_registry_repository.ghcr[0].kms_key_name == var.kms_key
    error_message = "the remote repository must use the key"
  }

  assert {
    condition     = alltrue([for s in google_cloud_run_v2_service.this : s.template[0].encryption_key == var.kms_key])
    error_message = "Cloud Run must use the key"
  }

  assert {
    condition     = toset(keys(google_kms_crypto_key_iam_member.cmek)) == toset(["firestore", "storage", "run", "cloudtasks", "artifactregistry", "secretmanager-europe-west3"])
    error_message = "every service agent must get the key role"
  }

  assert {
    condition     = alltrue([for g in google_kms_crypto_key_iam_member.cmek : g.role == "roles/cloudkms.cryptoKeyEncrypterDecrypter" && g.crypto_key_id == var.kms_key])
    error_message = "grants must be cryptoKeyEncrypterDecrypter on the key"
  }

  assert {
    condition     = google_kms_crypto_key_iam_member.cmek["storage"].member == "serviceAccount:service-123456789012@gs-project-accounts.iam.gserviceaccount.com" && google_kms_crypto_key_iam_member.cmek["run"].member == "serviceAccount:service-123456789012@serverless-robot-prod.iam.gserviceaccount.com"
    error_message = "storage and Cloud Run service agents are wrong"
  }

  assert {
    condition     = contains(keys(google_project_service.apis), "cloudkms.googleapis.com")
    error_message = "cloudkms must be enabled with CMEK"
  }
}

run "cmek_without_grants" {
  command = plan

  variables {
    kms_key       = "projects/kms-project/locations/europe-west3/keyRings/ci/cryptoKeys/spotlane"
    kms_grant_iam = false
  }

  assert {
    condition     = length(google_kms_crypto_key_iam_member.cmek) == 0
    error_message = "kms_grant_iam = false must not grant"
  }
}

run "cmek_extra_replica_needs_key" {
  command = plan

  variables {
    kms_key                  = "projects/kms-project/locations/europe-west3/keyRings/ci/cryptoKeys/spotlane"
    secret_replica_locations = ["europe-west3", "europe-west4"]
  }

  expect_failures = [terraform_data.options_check]
}

run "cmek_extra_replica_with_key" {
  command = plan

  variables {
    kms_key                  = "projects/kms-project/locations/europe-west3/keyRings/ci/cryptoKeys/spotlane"
    secret_replica_locations = ["europe-west3", "europe-west4"]
    secret_kms_keys = {
      "europe-west4" = "projects/kms-project/locations/europe-west4/keyRings/ci/cryptoKeys/spotlane"
    }
  }

  assert {
    condition     = contains(keys(google_kms_crypto_key_iam_member.cmek), "secretmanager-europe-west4")
    error_message = "the extra replica key must be granted"
  }
}

run "billing_project" {
  command = plan

  variables {
    billing_project = "example-project"
  }

  assert {
    condition     = output.control_plane_url != ""
    error_message = "billing_project must plan"
  }
}

run "no_egress_rejected" {
  command = plan

  variables {
    runner_external_ip = false
  }

  expect_failures = [terraform_data.options_check]
}

run "nat_off_by_default" {
  command = plan

  variables {
    runner_image_build = false
  }

  assert {
    condition     = length(google_compute_router.runners) == 0 && length(google_compute_router_nat.runners) == 0
    error_message = "no router or NAT unless runner_nat is set"
  }
}

run "nat_rejected_with_shared_vpc" {
  command = plan

  variables {
    runner_external_ip = false
    runner_nat         = true
    runner_subnetworks = {
      "europe-west3" = "projects/host-project/regions/europe-west3/subnetworks/ci-runners"
    }
  }

  expect_failures = [terraform_data.options_check]
}

run "image_projects" {
  command = apply

  variables {
    runner_image_projects = ["image-project"]
    runner_images = {
      "ubuntu24-full-x64" = "projects/image-project/global/images/spotlane-ubuntu24-x64"
    }
  }

  assert {
    condition     = google_project_iam_member.controller_image_user["image-project"].role == "roles/compute.imageUser" && google_project_iam_member.controller_image_user["image-project"].member == google_service_account.controller.member
    error_message = "the controller must get roles/compute.imageUser in each image project"
  }

  assert {
    condition     = output.image_project_grants == [{ project = "image-project", role = "roles/compute.imageUser", member = google_service_account.controller.member }]
    error_message = "image_project_grants must list the grant"
  }
}

run "image_projects_without_grants" {
  command = plan

  variables {
    runner_image_projects           = ["image-project"]
    runner_image_projects_grant_iam = false
  }

  assert {
    condition     = length(google_project_iam_member.controller_image_user) == 0
    error_message = "no image project grants when runner_image_projects_grant_iam is false"
  }
}

run "image_project_is_self_rejected" {
  command = plan

  variables {
    runner_image_projects = ["example-project"]
  }

  expect_failures = [terraform_data.options_check]
}

run "nat_static_addresses" {
  command = apply

  variables {
    runner_external_ip = false
    runner_nat         = true
    runner_nat_addresses = {
      "europe-west3" = [
        "projects/example-project/regions/europe-west3/addresses/ci-egress-1",
        "https://www.googleapis.com/compute/v1/projects/example-project/regions/europe-west3/addresses/ci-egress-2",
      ]
    }
  }

  assert {
    condition     = google_compute_router_nat.runners["europe-west3"].nat_ip_allocate_option == "MANUAL_ONLY"
    error_message = "static addresses must switch the gateway to MANUAL_ONLY"
  }

  assert {
    condition = toset(google_compute_router_nat.runners["europe-west3"].nat_ips) == toset([
      "projects/example-project/regions/europe-west3/addresses/ci-egress-1",
      "projects/example-project/regions/europe-west3/addresses/ci-egress-2",
    ])
    error_message = "the gateway must use exactly the given addresses"
  }

  assert {
    condition     = data.google_compute_address.nat["projects/example-project/regions/europe-west3/addresses/ci-egress-2"].name == "ci-egress-2" && data.google_compute_address.nat["projects/example-project/regions/europe-west3/addresses/ci-egress-2"].region == "europe-west3"
    error_message = "address lookups must parse the self-link"
  }

  assert {
    condition     = output.runner_egress_ips == { "europe-west3" = ["203.0.113.10", "203.0.113.10"] }
    error_message = "runner_egress_ips must list each address per region"
  }
}

run "nat_automatic_by_default" {
  command = apply

  variables {
    runner_external_ip = false
    runner_nat         = true
  }

  assert {
    condition     = google_compute_router_nat.runners["europe-west3"].nat_ip_allocate_option == "AUTO_ONLY" && length(data.google_compute_address.nat) == 0
    error_message = "without runner_nat_addresses the gateway allocates automatically"
  }

  assert {
    condition     = output.runner_egress_ips == {}
    error_message = "no static egress IPs with automatic allocation"
  }
}

run "nat_addresses_need_nat" {
  command = plan

  variables {
    runner_nat_addresses = {
      "europe-west3" = ["projects/example-project/regions/europe-west3/addresses/ci-egress-1"]
    }
  }

  expect_failures = [terraform_data.options_check]
}

run "nat_addresses_cover_every_region" {
  command = plan

  variables {
    runner_external_ip = false
    runner_nat         = true
    runner_regions = {
      "europe-west3" = "10.80.0.0/20"
      "europe-west4" = "10.80.16.0/20"
    }
    runner_nat_addresses = {
      "europe-west3" = ["projects/example-project/regions/europe-west3/addresses/ci-egress-1"]
    }
  }

  expect_failures = [terraform_data.options_check]
}

run "nat_addresses_in_project_only" {
  command = plan

  variables {
    runner_external_ip = false
    runner_nat         = true
    runner_nat_addresses = {
      "europe-west3" = ["projects/other-project/regions/europe-west3/addresses/ci-egress-1"]
    }
  }

  expect_failures = [terraform_data.options_check]
}

run "nat_addresses_region_mismatch_rejected" {
  command = plan

  variables {
    runner_external_ip = false
    runner_nat         = true
    runner_nat_addresses = {
      "europe-west3" = ["projects/example-project/regions/europe-west4/addresses/ci-egress-1"]
    }
  }

  expect_failures = [var.runner_nat_addresses]
}
