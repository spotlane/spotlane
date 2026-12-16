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

run "build_by_default" {
  command = apply

  assert {
    condition = yamldecode(output.server_config).images == {
      "ubuntu24-full-x64"   = { gcp = "projects/example-ci/global/images/family/spotlane-ubuntu24-full-x64" }
      "ubuntu24-full-arm64" = { gcp = "projects/example-ci/global/images/family/spotlane-ubuntu24-full-arm64" }
    }
    error_message = "without runner_images the server must boot the image families the builder publishes"
  }

  assert {
    condition     = jsonencode(output.runner_images) == jsonencode({ for n, i in yamldecode(output.server_config).images : n => i.gcp })
    error_message = "runner_images output must match server.yaml"
  }

  assert {
    condition = (
      google_cloud_run_v2_job.builder[local.build_region].name == "spotlane-image-builder" &&
      google_cloud_run_v2_job.builder[local.build_region].location == "us-central1" &&
      google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].containers[0].image == var.runner_image_builder &&
      google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].timeout == "14400s" &&
      google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].max_retries == 0 &&
      google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].service_account == google_service_account.builder[0].email &&
      google_cloud_run_v2_job.builder[local.build_region].deletion_protection == false
    )
    error_message = "the builder job must run the pinned builder for up to 4h, once, as the builder service account"
  }

  assert {
    condition     = length(google_cloud_run_v2_job.builder[local.build_region].name) + length(google_cloud_run_v2_job.builder[local.build_region].start_execution_token) < 62 && can(regex("^b[0-9a-f]{15}$", google_cloud_run_v2_job.builder[local.build_region].start_execution_token))
    error_message = "the execution token must be short enough for the execution name"
  }

  assert {
    condition = { for e in google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].containers[0].env : e.name => e.value } == {
      SPOTLANE_CLOUD                      = "gcp"
      SPOTLANE_IMAGES                     = "ubuntu24-full-x64 ubuntu24-full-arm64"
      SPOTLANE_KEEP                       = "3"
      PKR_VAR_gcp_project_id              = "example-ci"
      PKR_VAR_gcp_zone                    = "us-central1-b"
      PKR_VAR_gcp_subnetwork              = google_compute_subnetwork.runners["us-central1"].id
      PKR_VAR_gcp_omit_external_ip        = "true"
      PKR_VAR_gcp_use_os_login            = "false"
      PKR_VAR_gcp_shielded_vm             = "false"
      PKR_VAR_gcp_machine_type            = "{\"arm64\":\"t2a-standard-2\",\"x64\":\"e2-standard-2\"}"
      PKR_VAR_gcp_image_storage_locations = "[\"us-central1\"]"
      PKR_VAR_gcp_service_account_email   = google_service_account.build_vm[0].email
    }
    error_message = "the builder environment is wrong"
  }

  assert {
    condition = (
      google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].vpc_access[0].egress == "PRIVATE_RANGES_ONLY" &&
      google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].vpc_access[0].network_interfaces[0].subnetwork == google_compute_subnetwork.runners["us-central1"].id &&
      google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].vpc_access[0].network_interfaces[0].network == google_compute_network.runners[0].id
    )
    error_message = "the builder must reach the build VMs through Direct VPC egress into the runner subnet"
  }

  assert {
    condition = (
      google_compute_firewall.build_ssh[0].network == google_compute_network.runners[0].id &&
      google_compute_firewall.build_ssh[0].source_ranges == toset(["10.80.0.0/20"]) &&
      google_compute_firewall.build_ssh[0].target_service_accounts == toset([google_service_account.build_vm[0].email]) &&
      length(coalesce(google_compute_firewall.build_ssh[0].target_tags, [])) == 0 &&
      one(google_compute_firewall.build_ssh[0].allow).protocol == "tcp" &&
      one(google_compute_firewall.build_ssh[0].allow).ports == tolist(["22"])
    )
    error_message = "SSH must be open only from the runner subnet to the build VM service account"
  }

  assert {
    condition     = keys(google_compute_router_nat.runners) == ["us-central1"]
    error_message = "build VMs have no external IP, so the build region needs Cloud NAT even without runner_nat"
  }

  assert {
    condition = (
      google_project_iam_member.builder[0].role == google_project_iam_custom_role.builder[0].id &&
      google_project_iam_member.builder[0].member == google_service_account.builder[0].member &&
      google_service_account_iam_member.builder_act_as_build_vm[0].service_account_id == google_service_account.build_vm[0].name &&
      google_service_account_iam_member.builder_act_as_build_vm[0].role == "roles/iam.serviceAccountUser" &&
      google_service_account_iam_member.builder_act_as_build_vm[0].member == google_service_account.builder[0].member
    )
    error_message = "the builder needs its custom role and actAs on the build VM service account"
  }

  assert {
    condition = alltrue([for p in [
      "compute.instances.create", "compute.instances.delete", "compute.disks.create", "compute.disks.delete",
      "compute.images.create", "compute.images.delete", "compute.images.list", "compute.subnetworks.use",
      "compute.instances.setServiceAccount", "compute.zoneOperations.get", "compute.globalOperations.get",
    ] : contains(google_project_iam_custom_role.builder[0].permissions, p)])
    error_message = "the builder role misses a permission Packer needs"
  }

  assert {
    condition     = length([for p in google_project_iam_custom_role.builder[0].permissions : p if can(regex("^(iam|resourcemanager|storage|secretmanager|run)\\.|setIamPolicy|getSerialPortOutput|osAdminLogin", p))]) == 0
    error_message = "the builder role must stay limited to Compute Engine build resources"
  }

  assert {
    condition = (
      google_cloud_scheduler_job.image_build[0].schedule == "0 3 * * 0" &&
      google_cloud_scheduler_job.image_build[0].time_zone == "Etc/UTC" &&
      google_cloud_scheduler_job.image_build[0].http_target[0].http_method == "POST" &&
      google_cloud_scheduler_job.image_build[0].http_target[0].uri == "https://run.googleapis.com/v2/projects/example-ci/locations/us-central1/jobs/spotlane-image-builder:run" &&
      google_cloud_scheduler_job.image_build[0].http_target[0].oauth_token[0].service_account_email == google_service_account.scheduler.email
    )
    error_message = "the weekly rebuild must run the builder job with an OAuth token of the scheduler service account"
  }

  assert {
    condition = (
      google_cloud_run_v2_job_iam_member.builder_invoker_scheduler[0].name == google_cloud_run_v2_job.builder[local.build_region].name &&
      google_cloud_run_v2_job_iam_member.builder_invoker_scheduler[0].role == "roles/run.invoker" &&
      google_cloud_run_v2_job_iam_member.builder_invoker_scheduler[0].member == google_service_account.scheduler.member
    )
    error_message = "the scheduler service account may invoke the builder job only"
  }

  assert {
    condition = (
      output.image_builder_job == "spotlane-image-builder" &&
      output.image_builder_image == var.runner_image_builder &&
      output.image_build_command == "gcloud run jobs execute spotlane-image-builder --project example-ci --region us-central1" &&
      output.image_build_firewall == null
    )
    error_message = "image builder outputs are wrong"
  }
}

run "token_follows_builder" {
  command = plan

  variables {
    runner_image_builder = "ghcr.io/spotlane/spotlane-image-builder@sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
  }

  assert {
    condition     = google_cloud_run_v2_job.builder[local.build_region].start_execution_token == "b${substr(sha256(jsonencode([var.runner_image_builder, var.runner_image_build_images])), 0, 15)}"
    error_message = "the execution token must derive from the builder image and the image list"
  }

  assert {
    condition     = google_cloud_run_v2_job.builder[local.build_region].start_execution_token != "b${substr(sha256(jsonencode(["ghcr.io/spotlane/spotlane-image-builder@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc", var.runner_image_build_images])), 0, 15)}"
    error_message = "a new builder image must start a new build"
  }
}

run "overrides_win" {
  command = plan

  variables {
    runner_image_build_images = ["ubuntu24-full-x64", "ubuntu22-full-x64"]
    runner_images = {
      "ubuntu24-full-x64" = "projects/example-ci/global/images/custom-x64"
      "custom-gpu"        = "projects/example-ci/global/images/custom-gpu"
    }
  }

  assert {
    condition = output.runner_images == tomap({
      "ubuntu24-full-x64" = "projects/example-ci/global/images/custom-x64"
      "ubuntu22-full-x64" = "projects/example-ci/global/images/family/spotlane-ubuntu22-full-x64"
      "custom-gpu"        = "projects/example-ci/global/images/custom-gpu"
    })
    error_message = "runner_images entries must override the built families and add images"
  }

  assert {
    condition     = { for e in google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].containers[0].env : e.name => e.value }["SPOTLANE_IMAGES"] == "ubuntu24-full-x64 ubuntu22-full-x64"
    error_message = "the builder must build runner_image_build_images"
  }
}

run "build_disabled" {
  command = plan

  variables {
    runner_image_build = false
    runner_images = {
      "ubuntu24-full-x64" = "projects/example-ci/global/images/spotlane-ubuntu24-x64"
    }
  }

  assert {
    condition = (
      length(google_cloud_run_v2_job.builder) == 0 &&
      length(google_service_account.builder) == 0 &&
      length(google_service_account.build_vm) == 0 &&
      length(google_project_iam_custom_role.builder) == 0 &&
      length(google_compute_firewall.build_ssh) == 0 &&
      length(google_cloud_scheduler_job.image_build) == 0 &&
      length(google_compute_router_nat.runners) == 0
    )
    error_message = "runner_image_build = false must create no builder resources"
  }

  assert {
    condition     = output.runner_images == var.runner_images && output.image_builder_job == null && output.image_build_command == null
    error_message = "without builds the server boots runner_images only"
  }
}

run "build_disabled_needs_runner_images" {
  command = plan

  variables {
    runner_image_build = false
  }

  expect_failures = [terraform_data.options_check]
}

run "build_needs_builder" {
  command = plan

  variables {
    runner_image_builder = ""
  }

  expect_failures = [terraform_data.options_check]
}

run "builder_needs_digest" {
  command = plan

  variables {
    runner_image_builder = "ghcr.io/spotlane/spotlane-image-builder:v0.1.0"
  }

  expect_failures = [var.runner_image_builder]
}

run "gpu_and_windows_opt_in" {
  command = plan

  variables {
    runner_image_build_images = ["ubuntu24-full-x64", "ubuntu24-gpu-x64", "windows25-full-x64"]
  }

  assert {
    condition = (
      output.runner_images["ubuntu24-gpu-x64"] == "projects/example-ci/global/images/family/spotlane-ubuntu24-gpu-x64" &&
      output.runner_images["windows25-full-x64"] == "projects/example-ci/global/images/family/spotlane-windows25-full-x64"
    )
    error_message = "the GPU and Windows families must reach the server"
  }

  assert {
    condition     = toset(one(google_compute_firewall.build_ssh[0].allow).ports) == toset(["22", "5986"])
    error_message = "a Windows build needs WinRM over HTTPS"
  }

  assert {
    condition     = contains(google_project_iam_custom_role.builder[0].permissions, "compute.instances.getSerialPortOutput")
    error_message = "Packer reads the generated Windows password from the serial port"
  }
}

run "gpu_without_windows" {
  command = plan

  variables {
    runner_image_build_images = ["ubuntu24-gpu-x64"]
  }

  assert {
    condition = (
      one(google_compute_firewall.build_ssh[0].allow).ports == tolist(["22"]) &&
      !contains(google_project_iam_custom_role.builder[0].permissions, "compute.instances.getSerialPortOutput") &&
      contains(google_project_iam_custom_role.compute.permissions, "compute.acceleratorTypes.list")
    )
    error_message = "Windows permissions and ports must stay off without a Windows image"
  }
}

run "unknown_image_rejected" {
  command = plan

  variables {
    runner_image_build_images = ["windows-full-x64"]
  }

  expect_failures = [var.runner_image_build_images]
}

run "no_schedule" {
  command = plan

  variables {
    runner_image_build_schedule = null
  }

  assert {
    condition     = length(google_cloud_scheduler_job.image_build) == 0 && length(google_cloud_run_v2_job_iam_member.builder_invoker_scheduler) == 0 && length(google_cloud_run_v2_job.builder) == 1
    error_message = "a null schedule drops only the periodic rebuild"
  }
}

run "runner_nat_covers_build" {
  command = plan

  variables {
    runner_external_ip = false
    runner_nat         = true
    runner_regions = {
      "us-central1"  = "10.80.0.0/20"
      "europe-west4" = "10.80.16.0/20"
    }
  }

  assert {
    condition     = toset(keys(google_compute_router_nat.runners)) == toset(["us-central1", "europe-west4"])
    error_message = "runner_nat keeps one gateway per runner region"
  }
}

run "build_region_follows_runner_regions" {
  command = plan

  variables {
    region = "europe-west3"
    runner_regions = {
      "europe-west4" = "10.80.16.0/20"
      "us-central1"  = "10.80.0.0/20"
    }
  }

  assert {
    condition     = google_cloud_run_v2_job.builder[local.build_region].location == "europe-west4" && keys(google_compute_router_nat.runners) == ["europe-west4"]
    error_message = "with region outside the runner regions the build runs in the first runner region"
  }

  assert {
    condition     = google_cloud_scheduler_job.image_build[0].region == "europe-west3" && strcontains(google_cloud_scheduler_job.image_build[0].http_target[0].uri, "/locations/europe-west4/jobs/")
    error_message = "the scheduler stays in region and targets the job's region"
  }
}

run "build_zone_override" {
  command = plan

  variables {
    runner_image_build_zone = "us-central1-f"
    runner_image_build_machine_types = {
      arm64 = "t2a-standard-4"
    }
    runner_image_storage_locations = ["us"]
    runner_image_keep              = 5
  }

  assert {
    condition = (
      { for e in google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].containers[0].env : e.name => e.value }["PKR_VAR_gcp_zone"] == "us-central1-f" &&
      { for e in google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].containers[0].env : e.name => e.value }["PKR_VAR_gcp_machine_type"] == "{\"arm64\":\"t2a-standard-4\",\"x64\":\"e2-standard-2\"}" &&
      { for e in google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].containers[0].env : e.name => e.value }["PKR_VAR_gcp_image_storage_locations"] == "[\"us\"]" &&
      { for e in google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].containers[0].env : e.name => e.value }["SPOTLANE_KEEP"] == "5"
    )
    error_message = "zone, machine types, storage locations and keep must reach the builder"
  }
}

run "build_zone_outside_runner_regions_rejected" {
  command = plan

  variables {
    runner_image_build_zone = "europe-west4-a"
  }

  expect_failures = [terraform_data.options_check]
}

run "os_login" {
  command = plan

  variables {
    runner_image_build_os_login    = true
    runner_image_build_shielded_vm = true
  }

  assert {
    condition     = contains(google_project_iam_custom_role.builder[0].permissions, "compute.instances.osAdminLogin") && contains(keys(google_project_service.apis), "oslogin.googleapis.com")
    error_message = "OS Login builds need osAdminLogin and the OS Login API"
  }

  assert {
    condition = (
      { for e in google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].containers[0].env : e.name => e.value }["PKR_VAR_gcp_use_os_login"] == "true" &&
      { for e in google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].containers[0].env : e.name => e.value }["PKR_VAR_gcp_shielded_vm"] == "true"
    )
    error_message = "OS Login and Shielded VM must reach Packer"
  }
}

run "shared_vpc" {
  command = apply

  variables {
    region             = "europe-west3"
    runner_external_ip = false
    runner_subnetworks = {
      "europe-west3" = "https://www.googleapis.com/compute/v1/projects/host-project/regions/europe-west3/subnetworks/ci-runners"
    }
  }

  assert {
    condition = (
      google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].vpc_access[0].network_interfaces[0].subnetwork == "projects/host-project/regions/europe-west3/subnetworks/ci-runners" &&
      length(google_compute_network.runners) == 0
    )
    error_message = "the builder must attach to the host subnetwork"
  }

  assert {
    condition = (
      { for e in google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].containers[0].env : e.name => e.value }["PKR_VAR_gcp_subnetwork"] == "projects/host-project/regions/europe-west3/subnetworks/ci-runners" &&
      { for e in google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].containers[0].env : e.name => e.value }["PKR_VAR_gcp_network_project_id"] == "host-project"
    )
    error_message = "Packer must build in the host subnetwork"
  }

  assert {
    condition     = length(google_compute_firewall.build_ssh) == 0 && length(google_compute_router_nat.runners) == 0
    error_message = "the module must not create firewall rules or NAT for a Shared VPC"
  }

  assert {
    condition     = !contains(google_project_iam_custom_role.builder[0].permissions, "compute.subnetworks.use")
    error_message = "subnet use comes from the host project grant"
  }

  assert {
    condition = output.image_build_firewall == {
      project                 = "host-project"
      subnetwork              = "projects/host-project/regions/europe-west3/subnetworks/ci-runners"
      direction               = "INGRESS"
      protocol                = "tcp"
      ports                   = tolist(["22"])
      target_service_accounts = [google_service_account.build_vm[0].email]
    }
    error_message = "image_build_firewall must describe the host rule"
  }

  assert {
    condition = contains(output.shared_vpc_grants, {
      subnetwork = "projects/host-project/regions/europe-west3/subnetworks/ci-runners"
      role       = "roles/compute.networkUser"
      member     = "serviceAccount:service-123456789012@serverless-robot-prod.iam.gserviceaccount.com"
    })
    error_message = "the Cloud Run service agent needs networkUser on the build subnetwork for Direct VPC egress"
  }
}

run "mirror" {
  command = plan

  variables {
    artifact_registry_mirror = true
  }

  assert {
    condition     = google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].containers[0].image == "us-central1-docker.pkg.dev/example-ci/spotlane-ghcr/spotlane/spotlane-image-builder@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
    error_message = "the builder must pull through the remote repository with the same digest"
  }
}

run "mirror_needs_ghcr_builder" {
  command = plan

  variables {
    artifact_registry_mirror = true
    runner_image_builder     = "europe-docker.pkg.dev/example-ci/images/spotlane-image-builder@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
  }

  expect_failures = [terraform_data.options_check]
}

run "cmek_build_outside_region_rejected" {
  command = plan

  variables {
    region  = "europe-west3"
    kms_key = "projects/kms-project/locations/europe-west3/keyRings/ci/cryptoKeys/spotlane"
    runner_regions = {
      "europe-west4" = "10.80.16.0/20"
    }
  }

  expect_failures = [terraform_data.options_check]
}

run "cmek_build" {
  command = plan

  variables {
    region  = "europe-west3"
    kms_key = "projects/kms-project/locations/europe-west3/keyRings/ci/cryptoKeys/spotlane"
    runner_regions = {
      "europe-west3" = "10.80.0.0/20"
    }
  }

  assert {
    condition     = google_cloud_run_v2_job.builder[local.build_region].template[0].template[0].encryption_key == var.kms_key && google_cloud_run_v2_job.builder[local.build_region].location == var.region
    error_message = "the builder job must use the key in region"
  }
}
