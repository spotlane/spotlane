variable "project_id" {
  description = "Project that hosts the control plane and the runner VMs."
  type        = string
}

variable "region" {
  description = "Region for Cloud Run, Cloud Tasks, Cloud Scheduler, Firestore and the bucket."
  type        = string
  default     = "us-central1"
}

variable "name" {
  description = "Prefix for every resource name. Change it to install twice in one project."
  type        = string
  default     = "spotlane"

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{1,18}[a-z0-9]$", var.name))
    error_message = "name must be 3-20 characters of lower-case letters, digits and hyphens."
  }
}

variable "image" {
  description = "spotlane-server container image, pinned by digest (REGISTRY/PATH@sha256:...). Release bundles set the default to the released image."
  type        = string

  validation {
    condition     = can(regex("^[a-z0-9.-]+(:[0-9]+)?/[a-z0-9._/-]+@sha256:[0-9a-f]{64}$", var.image))
    error_message = "image must be pinned by digest, e.g. ghcr.io/spotlane/spotlane-server@sha256:<64 hex>."
  }
}

variable "control_plane_url" {
  description = "Public origin agents, CI webhooks and browsers use (https://host, no path). Null uses the deterministic run.app URL of the public service."
  type        = string
  default     = null

  validation {
    condition     = var.control_plane_url == null ? true : can(regex("^https://[^/?#]+$", var.control_plane_url))
    error_message = "control_plane_url must be an https origin without path, query or trailing slash, e.g. https://ci.example.com."
  }
}

variable "oidc" {
  description = "OpenID Connect sign-in for the web UI. Null leaves sign-in to the admin token only."
  type = object({
    issuer          = string
    client_id       = string
    confidential    = optional(bool, false)
    allowed_emails  = optional(list(string), [])
    allowed_domains = optional(list(string), [])
    allowed_groups  = optional(list(string), [])
    groups_claim    = optional(string)
    scopes          = optional(list(string))
    session_ttl     = optional(string)
  })
  default = null

  validation {
    condition     = var.oidc == null ? true : can(regex("^https://[^?#\\s]+$", var.oidc.issuer))
    error_message = "oidc.issuer must be an https URL without query or fragment."
  }

  validation {
    condition     = var.oidc == null ? true : trimspace(var.oidc.client_id) != ""
    error_message = "oidc.client_id is required."
  }

  validation {
    condition     = var.oidc == null ? true : length(concat(var.oidc.allowed_emails, var.oidc.allowed_domains, var.oidc.allowed_groups)) > 0
    error_message = "Set at least one of oidc.allowed_emails, oidc.allowed_domains or oidc.allowed_groups."
  }
}

variable "oidc_client_secret_version" {
  description = "Set to 1 (and increment to rotate) to write oidc_client_secret. 0 leaves the secret empty for you to fill with gcloud."
  type        = number
  default     = 0
}

variable "oidc_client_secret" {
  description = "OIDC client secret for a confidential client. Write-only: never stored in state."
  type        = string
  default     = null
  sensitive   = true
  ephemeral   = true
}

variable "auth_keys_version" {
  description = "Increment to regenerate the admin token and the session keys. Regenerating session keys signs every user out."
  type        = number
  default     = 1
}

variable "firestore_database" {
  description = "Firestore database ID. The free quota applies to one database per project."
  type        = string
  default     = "(default)"
}

variable "firestore_location" {
  description = "Firestore location. Null uses var.region."
  type        = string
  default     = null
}

variable "runner_regions" {
  description = "Regions where runner VMs may launch, with the IPv4 range of the subnet created in each."
  type        = map(string)
  default = {
    "us-central1" = "10.80.0.0/20"
  }
}

variable "runner_external_ip" {
  description = "Give each runner VM an ephemeral external IPv4 address. When false, runners reach the internet through Cloud NAT: runner_nat in the module's own network, or the host project's NAT with runner_subnetworks."
  type        = bool
  default     = true
}

variable "runner_images" {
  description = "Runner image name (as used in job labels, e.g. ubuntu24-full-x64) to Compute Engine image reference. With runner_image_build, each built image defaults to its image family in project_id and entries here override it."
  type        = map(string)
  default     = {}
}

variable "runner_disk_type" {
  description = "Boot disk type for runner VMs. Null uses the Compute Engine default."
  type        = string
  default     = null
}

variable "runner_families" {
  description = "Machine families the placer may choose from. Empty allows all families with prices."
  type        = list(string)
  default     = []
}

variable "github" {
  description = "GitHub App settings. Null disables GitHub."
  type = object({
    app_id          = number
    client_id       = optional(string)
    api_base_url    = optional(string)
    runner_scope    = optional(string)
    runner_group_id = optional(number)
  })
  default = null
}

variable "gitlab" {
  description = "GitLab settings. Null disables GitLab."
  type = object({
    base_url    = string
    runner_type = optional(string)
    group_id    = optional(number)
  })
  default = null
}

variable "buildkite" {
  description = "Enable Buildkite."
  type        = bool
  default     = false
}

variable "ci_secrets_version" {
  description = "Set to 1 (and increment to rotate) to write the CI secret values below. 0 leaves the CI secrets empty for you to fill with gcloud."
  type        = number
  default     = 0
}

variable "github_private_key" {
  description = "GitHub App private key (PEM). Write-only: never stored in state."
  type        = string
  default     = null
  sensitive   = true
  ephemeral   = true
}

variable "github_webhook_secret" {
  description = "GitHub App webhook secret. Write-only: never stored in state."
  type        = string
  default     = null
  sensitive   = true
  ephemeral   = true
}

variable "gitlab_api_token" {
  description = "GitLab API token. Write-only: never stored in state."
  type        = string
  default     = null
  sensitive   = true
  ephemeral   = true
}

variable "gitlab_webhook_secret" {
  description = "GitLab webhook secret or signing token (whsec_...). Write-only: never stored in state."
  type        = string
  default     = null
  sensitive   = true
  ephemeral   = true
}

variable "buildkite_webhook_secret" {
  description = "Buildkite webhook token. Write-only: never stored in state."
  type        = string
  default     = null
  sensitive   = true
  ephemeral   = true
}

variable "buildkite_agent_token" {
  description = "Buildkite agent token. Write-only: never stored in state."
  type        = string
  default     = null
  sensitive   = true
  ephemeral   = true
}

variable "buildkite_api_token_version" {
  description = "Set to 1 (and increment to rotate) to write buildkite_api_token. 0 leaves the optional secret empty."
  type        = number
  default     = 0
}

variable "buildkite_api_token" {
  description = "Optional Buildkite REST API token. read_build_logs lets failure triage read job logs; read_builds and write_builds let Spotlane retry jobs whose machine was lost. Write-only: never stored in state."
  type        = string
  default     = null
  sensitive   = true
  ephemeral   = true
}

variable "otlp" {
  description = "Send metrics to an OpenTelemetry (OTLP/HTTP) receiver. endpoint is its base URL, temporality is cumulative or delta, headers = true creates the secret for its authentication headers. Null sends no metrics."
  type = object({
    endpoint            = string
    temporality         = optional(string, "cumulative")
    headers             = optional(bool, false)
    resource_attributes = optional(map(string), {})
  })
  default = null

  validation {
    condition     = var.otlp == null ? true : can(regex("^https?://[A-Za-z0-9._-]+(:[0-9]{1,5})?(/([^\\s?#%]|%[0-9A-Fa-f]{2})*)?$", var.otlp.endpoint))
    error_message = "otlp.endpoint must be an http or https URL with a host name and an optional numeric port, without credentials, query, fragment or invalid percent escapes."
  }

  validation {
    condition     = var.otlp == null ? true : !var.otlp.headers || startswith(var.otlp.endpoint, "https://")
    error_message = "otlp.headers needs an https endpoint."
  }

  validation {
    condition     = var.otlp == null ? true : contains(["cumulative", "delta"], var.otlp.temporality)
    error_message = "otlp.temporality must be cumulative or delta."
  }

  validation {
    condition     = var.otlp == null ? true : alltrue([for k in keys(var.otlp.resource_attributes) : trimspace(k) != ""])
    error_message = "otlp.resource_attributes must not have an empty key."
  }
}

variable "alerts_slack" {
  description = "Send alerts to a Slack incoming webhook. Creates the secret for its URL."
  type        = bool
  default     = false
}

variable "alerts_webhook_url" {
  description = "https URL that receives alerts as signed POST requests. Stored in plain text in server.yaml and state, so keep tokens out of it. Creates the secret for the signing key. Null disables it."
  type        = string
  default     = null

  validation {
    condition     = var.alerts_webhook_url == null ? true : can(regex("^https://[A-Za-z0-9._-]+(:[0-9]{1,5})?([/?]([^\\s#%]|%[0-9A-Fa-f]{2})*)?$", var.alerts_webhook_url))
    error_message = "alerts_webhook_url must be an https URL with a host name and an optional numeric port, without credentials, fragment or invalid percent escapes."
  }
}

variable "alerts_email" {
  description = "Send alerts by email over SMTP. username creates the secret for its password; null sends without authentication. Null disables email."
  type = object({
    host     = string
    port     = optional(number, 587)
    from     = string
    to       = list(string)
    username = optional(string)
  })
  default = null

  validation {
    condition     = var.alerts_email == null ? true : can(regex("^[^:/\\s]+$", var.alerts_email.host))
    error_message = "alerts_email.host must be a host name without scheme or port."
  }

  validation {
    condition     = var.alerts_email == null ? true : var.alerts_email.port >= 1 && var.alerts_email.port <= 65535 && floor(var.alerts_email.port) == var.alerts_email.port
    error_message = "alerts_email.port must be a whole number from 1 to 65535."
  }

  validation {
    condition     = var.alerts_email == null ? true : length(var.alerts_email.to) > 0
    error_message = "alerts_email.to needs at least one address."
  }

  validation {
    condition = var.alerts_email == null ? true : alltrue([for a in concat([var.alerts_email.from], var.alerts_email.to) :
      can(regex("^([A-Za-z0-9_%+'-]+([.][A-Za-z0-9_%+'-]+)*@[A-Za-z0-9-]+([.][A-Za-z0-9-]+)*|[A-Za-z0-9_-]+( [A-Za-z0-9_-]+)* <[A-Za-z0-9_%+'-]+([.][A-Za-z0-9_%+'-]+)*@[A-Za-z0-9-]+([.][A-Za-z0-9-]+)*>)$", a))
    ])
    error_message = "alerts_email.from and alerts_email.to must be addresses such as ci@example.com or Spotlane <ci@example.com>."
  }

  validation {
    condition     = var.alerts_email == null ? true : var.alerts_email.username == null ? true : trimspace(var.alerts_email.username) != ""
    error_message = "alerts_email.username must not be empty; leave it null to send without authentication."
  }
}

variable "otlp_headers_version" {
  description = "Set to 1 (and increment to rotate) to write otlp_headers. 0 leaves the secret empty for you to fill from the dashboard or with gcloud."
  type        = number
  default     = 0
}

variable "otlp_headers" {
  description = "Authentication headers of the OTLP metrics receiver, used with otlp.headers. Write-only: never stored in state."
  type        = string
  default     = null
  sensitive   = true
  ephemeral   = true
}

variable "alerts_slack_webhook_url_version" {
  description = "Set to 1 (and increment to rotate) to write alerts_slack_webhook_url. 0 leaves the secret empty for you to fill from the dashboard or with gcloud."
  type        = number
  default     = 0
}

variable "alerts_slack_webhook_url" {
  description = "Slack incoming webhook URL for alerts, used with alerts_slack. Write-only: never stored in state."
  type        = string
  default     = null
  sensitive   = true
  ephemeral   = true
}

variable "alerts_webhook_signing_secret_version" {
  description = "Set to 1 (and increment to rotate) to write alerts_webhook_signing_secret. 0 leaves the secret empty for you to fill from the dashboard or with gcloud."
  type        = number
  default     = 0
}

variable "alerts_webhook_signing_secret" {
  description = "Key that signs alert webhook requests, used with alerts_webhook_url. Write-only: never stored in state."
  type        = string
  default     = null
  sensitive   = true
  ephemeral   = true
}

variable "alerts_smtp_password_version" {
  description = "Set to 1 (and increment to rotate) to write alerts_smtp_password. 0 leaves the secret empty for you to fill from the dashboard or with gcloud."
  type        = number
  default     = 0
}

variable "alerts_smtp_password" {
  description = "SMTP password for alert email, used with alerts_email.username. Write-only: never stored in state."
  type        = string
  default     = null
  sensitive   = true
  ephemeral   = true
}

variable "keys_version" {
  description = "Increment to rotate token-key and internal-key. Rotating invalidates in-flight one-job tokens and queued messages."
  type        = number
  default     = 1
}

variable "scheduler" {
  description = "Optional server scheduler settings (Go durations such as 5m, 6h)."
  type = object({
    launch_timeout = optional(string)
    job_timeout    = optional(string)
    queue_timeout  = optional(string)
    default_org    = optional(string)
    default_image  = optional(string)
  })
  default = {}
}

variable "max_instances_public" {
  description = "Upper bound on public Cloud Run instances (cost cap)."
  type        = number
  default     = 10
}

variable "max_instances_internal" {
  description = "Upper bound on internal Cloud Run instances (cost cap)."
  type        = number
  default     = 5
}

variable "queue_max_concurrent_dispatches" {
  description = "Cloud Tasks concurrency towards the internal service."
  type        = number
  default     = 50
}

variable "queue_max_dispatches_per_second" {
  description = "Cloud Tasks dispatch rate towards the internal service."
  type        = number
  default     = 20
}

variable "telemetry_retention_days" {
  description = "Days before objects under telemetry/ are deleted."
  type        = number
  default     = 30
}

variable "bootstrap_retention_days" {
  description = "Days before leftover objects under bootstrap/ are deleted. The server deletes them when a job ends; this is a backstop."
  type        = number
  default     = 2
}

variable "object_storage_cache" {
  description = "Create the Cloud Storage bucket used by GitHub Actions jobs with the label extras=s3-cache. The bucket costs nothing until a job uses it. Ignored without github."
  type        = bool
  default     = true
}

variable "cache_retention_days" {
  description = "Days before a cache entry expires, counted from when it was saved."
  type        = number
  default     = 10

  validation {
    condition     = var.cache_retention_days >= 1 && var.cache_retention_days <= 365 && floor(var.cache_retention_days) == var.cache_retention_days
    error_message = "cache_retention_days must be a whole number from 1 to 365."
  }
}

variable "deletion_protection" {
  description = "Protect the Cloud Run services and the Firestore database from terraform destroy."
  type        = bool
  default     = false
}

variable "firestore_deletion_policy" {
  description = "ABANDON keeps the Firestore database on destroy, DELETE removes it."
  type        = string
  default     = "ABANDON"

  validation {
    condition     = contains(["ABANDON", "DELETE"], var.firestore_deletion_policy)
    error_message = "firestore_deletion_policy must be ABANDON or DELETE."
  }
}

variable "internal_auth" {
  description = "App-side check of the Google-signed invoker token on /internal/v1/*, on top of Cloud Run IAM and HMAC. Keep \"off\" until Authorization forwarding has been verified on a deployed service."
  type        = string
  default     = "off"

  validation {
    condition     = contains(["off", "oidc"], var.internal_auth)
    error_message = "internal_auth must be off or oidc."
  }
}

variable "billing_project" {
  description = "Quota and billing project for the provider's API calls (X-Goog-User-Project). Null sends none, so calls are checked against the caller's own project."
  type        = string
  default     = null
}

variable "runner_subnetworks" {
  description = "Existing subnetworks for runner VMs, one per runner region (region => projects/HOST/regions/REGION/subnetworks/NAME or its https self-link), e.g. in a Shared VPC host project. When set, no network is created and runner_regions is ignored."
  type        = map(string)
  default     = {}

  validation {
    condition = alltrue([for r, s in var.runner_subnetworks :
      can(regex("^(https://www\\.googleapis\\.com/compute/v1/)?projects/[a-z0-9:.-]+/regions/${r}/subnetworks/[a-z0-9-]+$", s))
    ])
    error_message = "Each runner_subnetworks value must be projects/PROJECT/regions/REGION/subnetworks/NAME (optionally the https self-link) with REGION equal to its key."
  }
}

variable "secret_automatic_replication" {
  description = "Keep Secret Manager automatic replication. Only for installs created before user-managed replication was the default and not bound by a location policy: switching replication replaces every secret."
  type        = bool
  default     = false
}

variable "secret_replica_locations" {
  description = "Secret Manager replica locations for user-managed replication. Null uses [region]."
  type        = list(string)
  default     = null

  validation {
    condition     = var.secret_replica_locations == null ? true : length(var.secret_replica_locations) > 0
    error_message = "secret_replica_locations must not be empty."
  }
}

variable "artifact_registry_mirror" {
  description = "Create an Artifact Registry remote repository in region that proxies https://ghcr.io, and run the image through it. The image must be on ghcr.io and pinned by digest."
  type        = bool
  default     = false
}

variable "kms_key" {
  description = "Cloud KMS key (projects/P/locations/L/keyRings/R/cryptoKeys/K) in region for CMEK on Firestore, the bucket, Secret Manager replicas in region, Artifact Registry and Cloud Run. Null uses Google-managed encryption. The key is not created here."
  type        = string
  default     = null

  validation {
    condition     = var.kms_key == null ? true : can(regex("^projects/[^/]+/locations/[^/]+/keyRings/[^/]+/cryptoKeys/[^/]+$", var.kms_key))
    error_message = "kms_key must be projects/PROJECT/locations/LOCATION/keyRings/RING/cryptoKeys/KEY."
  }
}

variable "firestore_kms_key" {
  description = "CMEK key for Firestore when firestore_location differs from region. Null uses kms_key."
  type        = string
  default     = null
}

variable "secret_kms_keys" {
  description = "CMEK key per Secret Manager replica location (location => key). Locations missing here use kms_key when the location is region."
  type        = map(string)
  default     = {}
}

variable "kms_grant_iam" {
  description = "Grant each service agent roles/cloudkms.cryptoKeyEncrypterDecrypter on its key. Set false when the key project's admins grant it."
  type        = bool
  default     = true
}

variable "runner_nat" {
  description = "Create a Cloud Router and Cloud NAT gateway in each runner region of the module's own network, so runners without external IPs reach GitHub and other internet hosts. Not allowed with runner_subnetworks: there the host project owns NAT."
  type        = bool
  default     = false
}

variable "runner_private_regions" {
  description = "With runner_subnetworks and runner_external_ip = true: the regions whose host network gives the runner subnet Cloud NAT, so jobs with private=true may run there without an external IP. Not used on the module's own network, where every region with a NAT gateway (runner_nat) qualifies."
  type        = list(string)
  default     = []
}

variable "runner_image_projects" {
  description = "Projects other than project_id that hold runner images. The controller gets roles/compute.imageUser in each, so runner_images may reference projects allowed by compute.trustedImageProjects."
  type        = list(string)
  default     = []

  validation {
    condition     = alltrue([for p in var.runner_image_projects : can(regex("^[a-z][a-z0-9-]{4,28}[a-z0-9]$", p))])
    error_message = "runner_image_projects entries must be project IDs."
  }
}

variable "runner_image_projects_grant_iam" {
  description = "Grant the controller roles/compute.imageUser in each runner_image_projects project. Set false when that project's admins grant it; the image_project_grants output lists the grants."
  type        = bool
  default     = true
}

variable "runner_nat_addresses" {
  description = "Reserved static external addresses for runner_nat, per runner region (region => [projects/PROJECT/regions/REGION/addresses/NAME or its https self-link]), in project_id. Set switches the gateways to MANUAL_ONLY so runner egress uses only these IPs. Empty uses automatic allocation. The module never creates or deletes these addresses."
  type        = map(list(string))
  default     = {}

  validation {
    condition = alltrue(flatten([for r, addrs in var.runner_nat_addresses : concat([length(addrs) > 0], [for a in addrs :
      can(regex("^(https://www\\.googleapis\\.com/compute/v1/)?projects/[a-z0-9:.-]+/regions/${r}/addresses/[a-z0-9-]+$", a))
    ])]))
    error_message = "Each runner_nat_addresses value must be a non-empty list of projects/PROJECT/regions/REGION/addresses/NAME (optionally the https self-link) with REGION equal to its key."
  }
}

variable "runner_image_build" {
  description = "Build the runner images in project_id with the image builder job: on install, whenever runner_image_builder or runner_image_build_images changes, and on runner_image_build_schedule. False leaves runner images to you through runner_images."
  type        = bool
  default     = true
}

variable "runner_image_builder" {
  description = "spotlane-image-builder container image, pinned by digest (REGISTRY/PATH@sha256:...). Release bundles set the default to the released image; a new value starts a build on apply."
  type        = string
  default     = ""

  validation {
    condition     = var.runner_image_builder == "" || can(regex("^[a-z0-9.-]+(:[0-9]+)?/[a-z0-9._/-]+@sha256:[0-9a-f]{64}$", var.runner_image_builder))
    error_message = "runner_image_builder must be pinned by digest, e.g. ghcr.io/spotlane/spotlane-image-builder@sha256:<64 hex>."
  }
}

variable "runner_image_build_images" {
  description = "Runner images the builder job builds. Each one is published to the image family spotlane-<name> in project_id. ubuntu24-gpu-x64 (needs T4 quota in the build region) and windows25-full-x64 (Windows licence on the build VM) cost more to build and are opt-in."
  type        = list(string)
  default     = ["ubuntu24-full-x64", "ubuntu24-full-arm64"]

  validation {
    condition     = length(var.runner_image_build_images) > 0 && length(distinct(var.runner_image_build_images)) == length(var.runner_image_build_images) && alltrue([for i in var.runner_image_build_images : can(regex("^(ubuntu(22|24)-full-(x64|arm64)|ubuntu24-gpu-x64|windows25-full-x64)$", i))])
    error_message = "runner_image_build_images must be a non-empty list of distinct names out of ubuntu24-full-x64, ubuntu24-full-arm64, ubuntu22-full-x64, ubuntu22-full-arm64, ubuntu24-gpu-x64 and windows25-full-x64."
  }
}

variable "runner_image_build_schedule" {
  description = "Cron schedule (UTC) of the periodic rebuild that picks up Ubuntu security fixes. Null turns the periodic rebuild off."
  type        = string
  default     = "0 3 * * 0"

  validation {
    condition     = var.runner_image_build_schedule == null ? true : can(regex("^\\S+( \\S+){4}$", var.runner_image_build_schedule))
    error_message = "runner_image_build_schedule must be a five-field cron expression, e.g. 0 3 * * 0."
  }
}

variable "runner_image_keep" {
  description = "Builder-made images kept per runner image; older ones are deleted after each build."
  type        = number
  default     = 3

  validation {
    condition     = var.runner_image_keep >= 1 && floor(var.runner_image_keep) == var.runner_image_keep
    error_message = "runner_image_keep must be a whole number of at least 1."
  }
}

variable "runner_image_build_zone" {
  description = "Zone of the build VMs, in a runner region. Null uses zone b of region when region is a runner region, otherwise of the first runner region. arm64 builds need a zone with T2A machines."
  type        = string
  default     = null

  validation {
    condition     = var.runner_image_build_zone == null ? true : can(regex("^[a-z]+-[a-z]+[0-9]+-[a-z]$", var.runner_image_build_zone))
    error_message = "runner_image_build_zone must be a zone name such as us-central1-b."
  }
}

variable "runner_image_build_machine_types" {
  description = "Machine type of the build VM per architecture."
  type = object({
    x64   = optional(string, "e2-standard-2")
    arm64 = optional(string, "t2a-standard-2")
  })
  default = {}
}

variable "runner_image_storage_locations" {
  description = "Cloud Storage locations of the built images. Null stores them in the build region."
  type        = list(string)
  default     = null

  validation {
    condition     = var.runner_image_storage_locations == null ? true : length(var.runner_image_storage_locations) > 0
    error_message = "runner_image_storage_locations must not be empty."
  }
}

variable "runner_image_build_os_login" {
  description = "Connect to the build VMs with OS Login instead of instance metadata SSH keys. Needed under constraints/compute.requireOsLogin."
  type        = bool
  default     = false
}

variable "runner_image_build_shielded_vm" {
  description = "Build on Shielded VMs (Secure Boot, vTPM, integrity monitoring). Needed under constraints/compute.requireShieldedVm."
  type        = bool
  default     = false
}
