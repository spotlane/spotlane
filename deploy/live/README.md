# Live installer tests

End-to-end tests that install Spotlane into a real sandbox cloud account, run one CI job on it
and tear everything down. They are behind the `live` build tag, so `go test ./...` and CI never
run them. Run them only with credentials for a dedicated sandbox, never with your own.

## GCP

`TestGCPEndToEnd` in `gcp_live_test.go`:

1. Installs either the published release bundle (`SPOTLANE_LIVE_RELEASE=vX.Y.Z`: downloads
   `spotlane-gcp-vX.Y.Z.tar.gz`, checks it against `installers-checksums.txt` and uses the pinned
   image default) or `deploy/gcp` from this checkout with `SPOTLANE_LIVE_IMAGE`.
2. Uses a random `name` (`spl-xxxxxx`) and a Firestore database of the same name with
   `firestore_deletion_policy = "DELETE"`, so runs do not collide and the database is removed.
3. `terraform apply`, then waits until the 13 composite indexes are `READY` (including
   `historyKey` + `queuedAt` desc), checks the TTL policies on `spend.expireAt` and
   `ephemeral.expireAt` and the single-field exemption on `spend.repo`.
4. Reads the admin token from Secret Manager and waits for `GET /api/v1/setup/status` to report
   `ready`.
5. Points the sandbox GitHub App's webhook at the new `github_webhook_url` (`PATCH /app/hook/config`
   with an App JWT) and dispatches the workflow in the sandbox repository.
6. Waits for the job on Spotlane to reach `succeeded` with an instance, and for GitHub to report the
   workflow job `success` with a runner name (the JIT runner registered and ran it).
7. Checks `GET /api/v1/jobs/{org}/github/{id}/history` lists the run as `succeeded` and
   `GET /api/v1/orgs/{org}/spend` shows a non-zero 24 h total for `gcp` and the repository.
8. Deletes leftover runner VMs attached to the run's runner service account and runs `terraform destroy`, also when a step
   fails. `SPOTLANE_LIVE_KEEP=1` skips teardown for debugging; destroy by hand afterwards.

### Sandbox prerequisites (owner)

- A GCP project with billing, used for nothing else. A service account with `roles/owner` on it
  (or the roles in `deploy/gcp/README.md`), reached through a workload identity federation
  credential file (`gcloud iam workload-identity-pools create-cred-config`). A service account key
  file also works where `iam.disableServiceAccountKeyCreation` is not enforced.
- For a Shared VPC run: the host project's subnets, and `roles/compute.networkUser` on them for
  `spl-xxxxxx-controller` (the name is random per run, so grant it on the host project to a group
  or do it while the test waits; `terraform output shared_vpc_grants` lists the grants). For a
  CMEK run: a key in the region, and either `roles/cloudkms.admin` on it for the test identity or
  `kms_grant_iam = false` with the grants made beforehand.
- A runner image in that project built from `images/` (`ubuntu24-full-x64`).
- A GitHub App used only for this test (manifest in `deploy/github-app`), its private key and a
  webhook secret. The test overwrites the App's webhook URL and secret on every run.
- A repository the App is installed on, containing `testdata/spotlane-live.yml` as
  `.github/workflows/spotlane-live.yml` on the dispatched ref.
- A fine-grained token for that repository with Actions read and write (dispatch and read runs) and
  Contents read (and read access to `spotlane/spotlane` releases).
- Tools: Go, Terraform ≥ 1.11, `gcloud`, `tar`.

### Environment

| Variable | Required | Meaning |
|---|---|---|
| `SPOTLANE_LIVE_GCP_PROJECT` | yes | Sandbox project ID |
| `SPOTLANE_LIVE_GCP_CREDENTIALS` | yes | Credential file for the sandbox (service account key or external account) |
| `SPOTLANE_LIVE_GCP_REGION` | no | Default `us-central1` |
| `SPOTLANE_LIVE_GCP_RUNNER_IMAGE` | yes | Compute Engine image for `ubuntu24-full-x64`, `projects/P/global/images/I` or `projects/P/global/images/family/F`. The test fails if it lacks the `UEFI_COMPATIBLE` guest OS feature that Shielded VM with Secure Boot needs |
| `SPOTLANE_LIVE_RELEASE` | one of | Release tag to install from its bundle |
| `SPOTLANE_LIVE_IMAGE` | one of | Server image by digest, to install `deploy/gcp` from this checkout |
| `SPOTLANE_LIVE_GITHUB_APP_ID` | yes | Sandbox App ID |
| `SPOTLANE_LIVE_GITHUB_PRIVATE_KEY_FILE` | yes | Sandbox App private key (PEM) |
| `SPOTLANE_LIVE_GITHUB_WEBHOOK_SECRET` | yes | Webhook secret to set on the App and in Secret Manager |
| `SPOTLANE_LIVE_GITHUB_TOKEN` | yes | Token for the sandbox repository |
| `SPOTLANE_LIVE_GITHUB_REPO` | yes | `owner/name` of the sandbox repository |
| `SPOTLANE_LIVE_GITHUB_WORKFLOW` | no | Default `spotlane-live.yml` |
| `SPOTLANE_LIVE_GITHUB_REF` | no | Default `main` |
| `SPOTLANE_LIVE_GCP_TFVARS_JSON` | no | JSON object of extra module variables, merged last, to test locked-down modes, e.g. `{"runner_subnetworks":{"europe-west3":"projects/host-project/regions/europe-west3/subnetworks/ci-runners"},"runner_external_ip":false,"artifact_registry_mirror":true,"kms_key":"projects/kms-project/locations/europe-west3/keyRings/ci/cryptoKeys/spotlane"}` |
| `SPOTLANE_LIVE_KEEP` | no | `1` keeps the install |

The test removes every `GOOGLE_*`, `CLOUDSDK_*`, `GH_*`, `GITHUB_*`, `TF_VAR_*`, `AWS_*`, `AZURE_*`
and `ARM_*` variable from the environment of the commands it runs, and gives `gcloud` an empty
configuration directory, so ambient credentials on the machine are never used.

```bash
go test -tags live -run TestGCPEndToEnd -timeout 100m -v ./deploy/live/
```

### Cost and leftovers

One run creates the control plane (free tier at idle) and one Spot VM for a few minutes: cents.
After destroy, the custom role and service account IDs stay reserved by Google for a while, which
is why every run uses a new `name`. APIs stay enabled. If destroy fails, the log names the prefix;
delete resources starting with it.
