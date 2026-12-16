# Release plan

How Spotlane gets from today's `main` to a published, installable `v0.1.0`, how every later
release is cut, and how each cloud installer is installed, upgraded and verified. The mechanics
live in [`RELEASING.md`](../RELEASING.md); this document is the operational plan around them.

## State on 2026-12-09

| Item | State |
|---|---|
| `spotlane/spotlane` `main` | `596a828` (#6: job history indexes and spend bucket TTL). No tags, no releases. `.release-please-manifest.json` is `0.0.0`. |
| `spotlane/spotlane-server` | PR #2 (native job history, spend retention, AI limiter fail mode) open and mergeable. Must not merge before a public release containing #6 has been applied to every running install. |
| Release workflow (`.github/workflows/release-please.yml`) | Fails at the App token step: the release GitHub App and its secrets do not exist yet. |
| Server release workflow (`spotlane-server/.github/workflows/release.yml`) | Ready; dispatched by the public workflow. Needs the same App secrets. |
| GHCR package `ghcr.io/spotlane/spotlane-server` | Does not exist yet. Created private by the first server release. |
| GCP installer (`deploy/gcp`) | Ready for a release bundle, including locked-down org options; offline checks in CI; live test written, not yet run. |
| AWS installer (`deploy/aws`) | Not yet reviewed in this pass. |
| Azure installer (`deploy/azure`) | Not yet reviewed in this pass. |

## 1. Prerequisites (owner)

Nothing below can be done from a pull request. All of it is one-time.

1. **Create the release GitHub App** in the `spotlane` organization: no webhook, repository
   permissions Actions read and write, Contents read and write, Issues read and write, Pull
   requests read and write, Metadata read-only (details and reasons in
   [`RELEASING.md`](../RELEASING.md#github-app)). Generate one private key.
2. **Install the App** on `spotlane/spotlane` and `spotlane/spotlane-server` only ("Only select
   repositories").
3. **Add the secrets** `RELEASE_APP_CLIENT_ID` (the Client ID) and `RELEASE_APP_PRIVATE_KEY` (the PEM) as
   Actions secrets in **both** repositories. Delete the local PEM afterwards.
4. **Allow public packages** in the organization's package settings, so the image can be made
   public in section 2.5. Check before the first release; an organization that forbids public
   packages blocks every install.
5. **After the first server image push**, open the `spotlane-server` package in the organization,
   change visibility to **Public**. A new GHCR package is private; Cloud Run, Container Apps and
   the AWS copy step pull it anonymously. See open decision D1 for the window this leaves.
6. Optional, recommended: protect `main` in both repositories so only the release App and
   maintainers can push, since `release.yml` trusts `refs/heads/main` as the signing identity.

## 2. Cutting v0.1.0

### 2.1 Release PR

1. Any push to `main` runs `release-please.yml`. With the App secrets in place it opens
   (or updates) a PR titled `chore(main): release 0.1.0` with `CHANGELOG.md` and the manifest
   bump.
2. Check the PR says **0.1.0**. The manifest starts at `0.0.0`; history has `feat` commits, and
   `bump-minor-pre-major` turns those into a minor bump, so 0.1.0 is expected. If it shows
   another version, push an empty commit to `main` with the footer `Release-As: 0.1.0` and let the
   PR update.
3. Review the changelog. Do not hand-edit the version in files; release-please owns them.

### 2.2 Merge and draft release

1. Merge the release PR (squash). The next workflow run:
   - creates tag `v0.1.0` and a **draft** release (`draft` + `force-tag-creation`);
   - `build`: `make dist VERSION=v0.1.0`, SPDX SBOM, `checksums.txt`, cosign keyless signature
     `checksums.txt.sigstore.json`, verified in the job;
   - `publish`: uploads the CLI archives, SBOM and checksums to the draft (refuses if the release
     is not a draft);
   - `dispatch-server`: `gh workflow run release.yml --repo spotlane/spotlane-server --ref main -f version=v0.1.0`.
2. Check: the tag exists, the release is a draft with 6 archives, the SBOM and both checksum files.
   If `release_created` was false (no build jobs ran), the draft was not detected; see open
   decision D6 before retrying.

### 2.3 Server release (dispatched)

`release.yml` in `spotlane-server`, run from `main`:

1. `prepare`: validates `version`, checks the public tag exists and has exactly one draft
   release, tags `spotlane-server` at `ref` (default `main`) as `v0.1.0`.
2. `images`: builds the UI, then pushes and signs
   - `ghcr.io/spotlane/spotlane-server:v0.1.0` (`linux/amd64`, `linux/arm64`, BuildKit SBOM and
     max provenance attached);
   - `ghcr.io/spotlane/spotlane-server:v0.1.0-aws` (`linux/arm64`, Lambda target) with a cosign
     SPDX attestation from Syft.
   The job summary lists both `@sha256:` references.
3. `publish`: verifies both signatures, checks out `spotlane/spotlane` at `v0.1.0`, runs
   `deploy/scripts/pin-release.sh v0.1.0 <server@sha256> <aws@sha256>` and
   `deploy/scripts/bundle-installers.sh v0.1.0 dist/`, signs `installers-checksums.txt`, uploads
   `spotlane-aws-v0.1.0.yaml`, `spotlane-gcp-v0.1.0.tar.gz`, `spotlane-azure-v0.1.0.json`,
   `spotlane-azure-v0.1.0.tar.gz`, `installers-checksums.txt` and its bundle, then flips the
   release to published.

Server code is built only in the private repository's workflow; the public workflow never checks
it out.

### 2.4 Image digests and pins

The digests come only from `docker/build-push-action` outputs in the same run, and
`pin-release.sh` refuses anything that is not `ghcr.io/spotlane/spotlane-server@sha256:<64 hex>`,
refuses identical server and AWS digests, and refuses already-pinned files. The pinned files exist
only inside the release assets; `main` stays unpinned. Record both digests in the release notes
(edit the published release body) so operators can compare.

### 2.5 Publish and immediately after

1. Make the GHCR package public (prerequisite 5). Until then installs fail at image pull.
2. Verify from a clean machine, exactly as an operator would ([`RELEASING.md`](../RELEASING.md#verifying-a-release)):
   `cosign verify-blob` both checksum files, `sha256sum -c`, `cosign verify` both image digests,
   `cosign verify-attestation --type spdxjson` on the `-aws` digest (see D4 for the multi-arch one),
   and `docker pull` both digests without logging in.
3. Run the per-platform verification in section 5, GCP first.

### 2.6 Rollback of a bad release

Releases are immutable in practice: do not delete tags or re-push images. Fix forward with a
`fix:` commit and a patch release. If a release must be withdrawn, mark it as a pre-release or
edit its notes to say "do not install", and keep the assets so existing installs can roll back to
them.

## 3. Upgrade order

Rule for every release that adds storage schema (indexes, TTLs, containers): **the installer
change ships and is applied before any server that needs it.** #6 added such schema on all three
clouds, and server PR #2 is the first server that queries it.

Sequence:

1. Release `v0.1.0` from today's `main`: installers include #6, the server image is built from
   `spotlane-server` `main` **without** PR #2.
2. Every running install applies `v0.1.0` (new installs get it directly).
   - GCP: Terraform creates the indexes, TTLs and exemptions before rolling Cloud Run (the services
     `depends_on` every `google_firestore_index` and `google_firestore_field`; a test enforces it).
   - AWS: CloudFormation starts the `byJobHistory` GSI and does not wait for it.
   - Azure: the Cosmos indexing policy change starts a re-index in the background.
3. Wait until the schema is live: Firestore indexes `READY`; AWS
   `aws dynamodb describe-table --table-name <table> --query "Table.GlobalSecondaryIndexes[?IndexName=='byJobHistory'].IndexStatus"`
   is `ACTIVE`; Azure index transformation progress 100 % (D9).
4. Merge `spotlane-server` PR #2.
5. Release the next version (`v0.2.0` if PR #2 is a `feat`): its installers carry the new server
   digest. Operators apply it.

Within one installer the order is also two steps where the platform does not wait:

| Platform | Step 1 | Wait for | Step 2 |
|---|---|---|---|
| GCP | `terraform apply` of the new bundle; Terraform orders schema before services, so one apply is enough. For extra caution: `terraform apply -var image=<current digest>` first | indexes `READY` (the apply already waits for index creation) | `terraform apply` without the override |
| AWS | update the stack with the new template and the **current** `ServerSourceImage`/`ServerImageUri` | `byJobHistory` `ACTIVE` | update with the new image (the new template's default) |
| Azure | deploy the new template with the **current** `serverImage` | re-index complete | deploy with the new `serverImage` |

Jobs written before the history key existed are not in the history index; history fills in with
new runs. No backfill.

## 4. Platform runbooks

Common to all: download the release assets, verify `installers-checksums.txt` with cosign and
`sha256sum -c`, never edit the pinned image by hand.

```bash
VERSION=vX.Y.Z
gh release download "$VERSION" -R spotlane/spotlane -p 'installers-checksums.txt*' -p "spotlane-*-$VERSION*"
cosign verify-blob installers-checksums.txt \
  --bundle installers-checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/spotlane/spotlane-server/\.github/workflows/release\.yml@refs/heads/main$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum -c installers-checksums.txt
```

### 4.1 GCP (Terraform, `deploy/gcp`) — ready

Install:

1. Prerequisites: project with billing, `roles/owner` (or the roles listed in
   `deploy/gcp/README.md`), Terraform ≥ 1.11, a runner image, a CI integration.
2. `tar -xzf spotlane-gcp-$VERSION.tar.gz && cd spotlane-gcp-$VERSION`.
3. `cp terraform.tfvars.example terraform.tfvars` and set `project_id`, `region`,
   `runner_regions`, `runner_images`, one CI provider, `ci_secrets_version = 1`. Do not set
   `image`: the bundle's default is the released digest, and the variable rejects anything not
   pinned by digest.
4. Export the CI secrets as `TF_VAR_…` (write-only, never in state).
5. `gcloud services enable cloudresourcemanager.googleapis.com --project PROJECT` (the project
   data source needs it before Terraform enables the rest), `terraform init`, `terraform apply`.
6. Set the CI webhook to `terraform output github_webhook_url` (or GitLab/Buildkite).

Image source: Cloud Run pulls the public GHCR image directly by default. Google: Cloud Run can
"directly use container images stored in Artifact Registry, or public images from Docker Hub or
GitHub Container Registry"; private GHCR images need an Artifact Registry remote repository
([Deploying container images](https://cloud.google.com/run/docs/deploying)). D2 is resolved as an
option: `artifact_registry_mirror = true` creates a remote repository for `https://ghcr.io` in
`region` and rewrites the pinned reference to
`REGION-docker.pkg.dev/PROJECT/NAME-ghcr/spotlane/spotlane-server@sha256:<same digest>`, the path
Artifact Registry documents for ghcr.io
([pushing and pulling](https://cloud.google.com/artifact-registry/docs/docker/pushing-and-pulling)).
The release bundle and `pin-release.sh` are unchanged: `image` stays the GHCR digest. Multi-arch
images must include `linux/amd64`
([container contract](https://cloud.google.com/run/docs/container-contract)); ours do.

Locked-down organizations (single-region `gcp.resourceLocations`, no automatic secret replication,
no service account keys, uniform bucket access, no default network, Shared VPC, OS Login, no
external IPs, CMEK, API checks in the caller's project): see "Locked-down organizations" in
`deploy/gcp/README.md` and `terraform.tfvars.locked-down.example`. Options: `runner_subnetworks`
(existing, possibly Shared VPC host subnets; no network created; the host grants
`roles/compute.networkUser` per `terraform output shared_vpc_grants`), `runner_external_ip = false`
with `runner_nat` (own network) or host NAT, `runner_image_projects` (images in a trusted image
project), `secret_replica_locations`, `artifact_registry_mirror`, `kms_key` (+
`firestore_kms_key`, `secret_kms_keys`, `kms_grant_iam`), `billing_project`. `compute.requireShieldedVm`
is not supported until the server change in section 7. Platform-team checklist: "Host /
landing-zone requirements" in the same README. Upgrade impact of `runner_nat` and
`runner_image_projects`: none when unset; an install with `runner_external_ip = false` on its own
network and no NAT now fails the plan, because its runners had no egress.

Upgrade: extract the new bundle, carry over `terraform.tfvars` and the backend/state,
`terraform init && terraform plan && terraform apply` (section 3 for schema releases).

Upgrade note for installs made from `deploy/gcp` before user-managed secret replication became the
default (no release had shipped it): `replication` is ForceNew in the provider, so the plan
**replaces every secret**. Versions are deleted; Terraform regenerates the keys (in-flight tokens
and queued messages invalid), the admin token and session keys (everyone signed out), and writes CI
secrets only when `ci_secrets_version ≥ 1` with the `TF_VAR_…` values set. CI secrets added with
`gcloud` must be re-added. Apply with no jobs running, or keep `secret_automatic_replication = true`
where no location policy forbids it. CMEK (`kms_key`) is for new installs: Firestore and Artifact
Registry accept a key only at creation. The full table is in `deploy/gcp/README.md` ("Upgrading
installs created before the locked-down options").

Rollback: apply the previous release's bundle with the same `terraform.tfvars`. Terraform deletes
indexes and field settings the older bundle does not define; the older server does not need them,
and re-applying the newer release rebuilds them (section 3 applies again).

Offline checks (CI `infra` job, also local): `deploy/scripts/check-gcp.sh` runs
`terraform fmt -check`, `init -lockfile=readonly`, `validate`, `tflint` (terraform preset `all`
plus the Google ruleset), `terraform test` with mock providers (`deploy/gcp/tests`), then pins a
copy with fake digests, builds the release bundle, extracts it and runs `terraform test` again,
including `tests/pinned`, which proves the bundle installs without an `image` value. No
credentials, no cloud calls.

### 4.2 AWS (CloudFormation, `deploy/aws`) — next pass

Install: `aws cloudformation deploy --stack-name spotlane --template-file spotlane-aws-$VERSION.yaml --capabilities CAPABILITY_IAM --parameter-overrides CIProvider=github GitHubAppId=… RunnerImageArm64=…`
(or a quick-create link to the template hosted in S3). `ServerSourceImage` defaults to the
release's `-aws` digest; the stack copies it from GHCR into its own ECR repository with a
CodeBuild run (`Custom::ServerImageCopy`), because Lambda only runs images from private ECR in the
same Region. Then enter the CI secrets in Secrets Manager and set the webhook to the Function URL
output.

Upgrade: two steps (section 3). Rollback: update with the previous `ServerSourceImage`; the last
five copies are kept in ECR.

To do in the AWS pass: review the template against a published bundle as done for GCP
(pinned default resolves, quick-create link with the release asset URL, GHCR anonymous pull from
CodeBuild), add a pinned-bundle check to CI (`cfn-lint` on the extracted `spotlane-aws-*.yaml`,
`template_test.go` against it), write `TestAWSEndToEnd` in `deploy/live` behind `live` with a
sandbox account, including the `byJobHistory` wait and the two-step update, and pin `actions/*`
in `ci.yml` by SHA.

### 4.3 Azure (Bicep/ARM, `deploy/azure`) — next pass

Install: portal "Deploy to Azure" with `spotlane-azure-$VERSION.json`, or
`az deployment sub create --location <loc> --template-file main.bicep --parameters @<params>`
from the extracted `spotlane-azure-$VERSION.tar.gz`. `serverImage` defaults to the release's
multi-arch digest. Upgrade: redeploy with the new template, two steps for schema releases.

To do in the Azure pass: the #6 commit notes that `azuredeploy.json` was edited by hand and its
`templateHash` values still need a `bicep build` (the CI `bicep build | diff` step will catch it);
the "Deploy to Azure" button points at `main`, which is unpinned (D3); replace the `acme`
placeholders in `example.bicepparam`; verify that Container Apps pulls the public GHCR image anonymously
(`registryServer`/`registryUsername` exist for private registries) and cite the Azure docs; add offline
checks on the pinned bundle and `TestAzureEndToEnd` behind `live`.

## 5. End-to-end verification per platform

Each platform gets one live test in `deploy/live`, behind the `live` build tag, run by hand with
sandbox credentials the owner provides, never in CI and never with personal credentials. Each
test: installs the **published bundle** (or a branch with an explicit digest), waits for schema,
reads the admin token, waits for `GET /api/v1/setup/status` `ready`, points a sandbox GitHub App's
webhook at the install, dispatches one workflow (`deploy/live/testdata/spotlane-live.yml`), waits
for the Spotlane job to succeed on a VM and the GitHub job to succeed on that runner, checks
`GET /api/v1/jobs/{org}/github/{id}/history` and `GET /api/v1/orgs/{org}/spend`, then deletes
leftover VMs and tears the install down.

| Platform | Test | Status |
|---|---|---|
| GCP | `TestGCPEndToEnd` ([README](../deploy/live/README.md)) | written; not run (waiting for sandbox credentials) |
| AWS | `TestAWSEndToEnd` | to write; adds the `byJobHistory` `ACTIVE` wait and the two-step update |
| Azure | `TestAzureEndToEnd` | to write |

Release gate for v0.1.0: the GCP live test passes against the published `v0.1.0` bundle. Whether
AWS and Azure must pass before announcing v0.1.0 is D8.

Manual smoke check after any upgrade: `GET /health` (`/healthz` also works, except on Cloud Run, which reserves paths ending in `z`), sign in to the UI, run one job, open its
history and the spend view.

## 6. Open decisions

| # | Decision | Options | Notes |
|---|---|---|---|
| D1 | GHCR visibility window on the first release | (a) accept: the server workflow publishes the release while the package is still private; flip it within minutes. (b) add a manual approval (GitHub environment) before `publish` in `release.yml`. (c) push a throwaway image to create the package and make it public before v0.1.0 | Only affects the first release. |
| D2 | GCP image source | **Resolved**: direct GHCR pull stays the default; `artifact_registry_mirror = true` adds an Artifact Registry remote repository of `https://ghcr.io` with the digest kept | The remote path is documented by Google; the first live run with the mirror confirms it end to end. |
| D3 | One-click buttons (Cloud Shell, Deploy to Azure) point at `main`, which is never pinned | (a) keep, documented as "from source, pass an image". (b) point at release assets (Azure can use the asset URL; Cloud Shell needs a git ref). (c) maintain a `release` branch with pinned files | |
| D4 | SBOM for the multi-arch image | `RELEASING.md` tells users to `cosign verify-attestation --type spdxjson` on both images, but only the `-aws` image gets a cosign attestation; the multi-arch image has BuildKit SBOM attestations. Either attest it with cosign too, or fix the docs | |
| D5 | Live test cadence and owner | per release (manual gate) vs. scheduled in a private workflow with a sandbox; who holds sandbox credentials | Live tests must never run in public Actions. |
| D6 | release-please with `draft: true` | verify on v0.1.0 that `release_created` is `true` for the draft; if not, switch the `build` condition to the tag output or publish non-draft and upload afterwards | |
| D7 | Supported upgrade window | how many releases back an install may jump (schema two-step makes skipping risky) | |
| D8 | v0.1.0 scope | GCP only as supported at launch, or all three clouds | AWS and Azure installers are not yet verified end to end. |
| D9 | Azure schema readiness signal | how operators see Cosmos re-index completion (portal metric vs. `az cosmosdb sql container show` index transformation progress) | Decide in the Azure pass. |
| D10 | Runner images | Decided 2026-12-10: installers build them in the operator's account with the release's `spotlane-image-builder` image, on install/upgrade and weekly (`images/README.md`, "In-account builds"). Spotlane hosts no runner images | First install waits for the first build (about 30 to 60 minutes). |
| D12 | Shielded VM runners | The server sets no `ShieldedInstanceConfig` on runner VMs, so `compute.requireShieldedVm` blocks launches. Add `clouds.gcp.shieldedVM` (Secure Boot, vTPM, integrity monitoring) in `spotlane-server` `internal/cloud/gcp/launch.go`, then a module variable | Server change; not done here. |
| D13 | Cloud Tasks CMEK | Provider 8.12 has no resource for the per-region Cloud Tasks CMEK config; the module grants the Cloud Tasks agent the key role and the README gives the `gcloud tasks cmek-config update` step. Automate later or keep manual | |
| D14 | Runner network tags | The server sets no network tags, so firewall rules can target only the runner service account. Add a `clouds.gcp.networkTags` server option if landing zones need tag-based rules | Server change. |
| D15 | Install selector | Two installs (non-prod and prod runner projects, one per Shared VPC host) with GitHub Apps on the same repository would both launch a runner for one `spotlane=` job. Needs a server-side selector (being designed separately). Until then the two Apps must cover disjoint repository sets; the GCP README says so | Server change; not done here. |
| D16 | Per-job private IP | Decided: honoured per job on all clouds, never falling back to a public IP. GCP omits the access config and needs `privateRegions` (`runner_nat`, or `runner_private_regions` with Shared VPC); AWS needs `privateSubnets`; Azure VMs never have a public IP | Done. |
| D11 | CI action pinning | `ci.yml` still uses tags for `actions/checkout`, `actions/setup-go`, `actions/cache`, `hashicorp/setup-packer`; the workflow rule says pin by SHA | Mechanical, separate PR. |

## 7. Server changes needed

- D12 Shielded VM runner option and D14 network tags (both in
  `internal/cloud/gcp/launch.go` of `spotlane-server`); D15 install selector. Nothing else: runner VMs use no SSH keys (OS Login safe), accept a
  subnetwork without a network (Shared VPC), and the server needs no service account key.
- The parity gaps in section 8.

## 8. GCP parity for a landing-zone workload

Target profile: about 250 runs a day, 16 to 40 concurrent runners at peak, median job 8 minutes
(p90 27), fan-outs of up to 25 jobs; runner projects are Shared VPC service projects, one install
per host (non-prod and prod). Read-only check of `spotlane-server` and this repository on
2026-12-09:

| Need | Status | Where / gap |
|---|---|---|
| Concurrency 16 to 40, fan-out 25 | supported | one VM per job; the subnet needs one IP per running VM (`/25` minimum, `/24` comfortable; a `/20` is ample). Check regional CPU and Spot quotas for the peak |
| x64 72% / arm64 28% (T2A, C4A) | supported | `arch` label; `internal/cloud/gcp/offerings.go` reads the machine type's architecture. Runner images for both arches from `images/` |
| On-demand per job (about 40%) | supported | `spot=false` label; Spot otherwise |
| No public IP per job (about 30%) | supported | `private=true`, in regions with Cloud NAT: `runner_nat = true` on the module's network, `runner_private_regions` under Shared VPC. Not yet run live |
| 1 to 4 vCPU, RAM 4/8/16 GB | supported | `cpu`, `ram` labels select the cheapest matching machine type |
| 8 vCPU with 80 to 200 GB disks | supported | `disk=200` sets the boot disk size per job |
| Disk type or IOPS per job | supported | `disk=SIZE:TYPE:MBPS:IOPS`; IOPS and throughput on `hyperdisk-balanced` only, and only on families that can boot from the type. Not yet run live |
| Memory-optimized, build-optimized | supported | `family` label (or `runner_families`) picks the machine family |
| tmpfs | supported on Linux | `extras=tmpfs`: the agent puts the work dir, `/tmp` and Docker data on a tmpfs of half the RAM, and stays on disk with a warning if that fails. Docker on tmpfs is not documented by Docker; verify live |
| GPU T4 | needs a live test | N1 with `guestAccelerators`, priced from the accelerator SKUs; needs the `ubuntu24-gpu-x64` image and T4 quota |
| Windows Server 2025, 120 GB disks | needs a live test | `windows-startup-script-ps1`, licence in the price, disks of at least 128 GB |
| Images: Ubuntu 24 full x64/arm64, Ubuntu 22 | supported | `images/` builds `ubuntu{24,22}-full-{x64,arm64}` |
| Images: Windows 2025, GPU | needs a live build | `windows25-full-x64` and `ubuntu24-gpu-x64`, opt-in in `runner_image_build_images` |
| `actions/cache` and Docker `type=gha` to a regional bucket | needs a live test | `extras=s3-cache`: a local cache server on the VM and a bucket per cloud; falls back to GitHub's cache. It depends on undocumented runner internals |
| Docker layer reuse through disk snapshots | needs a live test | `sticky=NAME:SIZE`: a data disk per branch, restored from a snapshot; one snapshot restores to about 6 disks per zone per hour |
| Per-job `key=value/...` labels | supported | `pkg/labels` |
| Named pools in an org config file | partly | pools are parsed in `pkg/config`; the GCP installer does not wire `orgConfigPath` (set org config through the API) |
| Shielded VM (Secure Boot, vTPM, integrity) | **gap (D12)** | image builds run as Shielded VMs with `gcp_shielded_vm`, and the live test fails if the runner image lacks `UEFI_COMPATIBLE`; the server sets no `ShieldedInstanceConfig` on runners |
| Network tags for firewall rules | **gap (D14)** | target the `spotlane-runner` service account instead |
| Two installs, one per host | supported with a constraint | separate runner projects, state and Apps; Apps on disjoint repositories until D15 |
| Keyless GitHub OIDC from jobs | supported | runner SA has no roles; the agent leaves `ACTIONS_ID_TOKEN_REQUEST_*` to the runner |
| No external IP + NAT | supported | `runner_nat` on the module's network; host NAT under Shared VPC |
| Images from a trusted image project | supported | `runner_image_projects` grants `roles/compute.imageUser` |

Server gaps in order of the workload share they block: Shielded VM (blocks all launches
once `requireShieldedVm` is enforced), network tags, install selector.
