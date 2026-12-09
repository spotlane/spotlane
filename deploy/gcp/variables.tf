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
  description = "Runner image name (as used in job labels, e.g. ubuntu24-full-x64) to Compute Engine image reference."
  type        = map(string)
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
  description = "Optional Buildkite REST API token with read_build_logs, used only to read job logs for failure triage. Write-only: never stored in state."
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
