# Releasing

Spotlane ships one version for the CLI, the installers and the `spotlane-server` image. The
version comes from [release-please](https://github.com/googleapis/release-please) in this
repository, driven by Conventional Commits. Before 1.0, breaking changes and features bump the
minor version and fixes bump the patch version. The first release is `v0.1.0`.
The operational plan (prerequisites, first release, upgrade order, per-cloud runbooks and
verification) is [`docs/RELEASE_PLAN.md`](docs/RELEASE_PLAN.md).

## Flow

1. Every push to `main` runs `.github/workflows/release-please.yml`, which keeps a release PR
   open with the next version and `CHANGELOG.md`.
2. Merging the release PR creates the tag `vX.Y.Z` and a **draft** GitHub release
   (`draft` + `force-tag-creation` in `release-please-config.json`, so the tag exists while the
   release is still a draft).
3. The same workflow then:
   - builds the CLI with `make dist VERSION=vX.Y.Z` (darwin, linux, windows × amd64, arm64;
     `CGO_ENABLED=0`, `-trimpath`, archive mtimes from the tagged commit);
   - generates an SPDX SBOM of the binaries with Syft;
   - writes `checksums.txt` (SHA-256 of the archives and the SBOM) and signs it with cosign
     keyless (GitHub OIDC), producing the Sigstore bundle `checksums.txt.sigstore.json`;
   - uploads everything to the draft release;
   - dispatches `release.yml` in `spotlane/spotlane-server` with `version=vX.Y.Z`.
4. The server workflow builds, pushes and signs `ghcr.io/spotlane/spotlane-server:vX.Y.Z` and
   `:vX.Y.Z-aws`, and `ghcr.io/spotlane/spotlane-image-builder:vX.Y.Z` from
   `images/builder/Dockerfile` with the release's verified linux binaries, then, in a checkout of
   this repository at the tag, runs
   `deploy/scripts/pin-release.sh vX.Y.Z <server@sha256:...> <aws@sha256:...> <builder@sha256:...>` and
   `deploy/scripts/bundle-installers.sh vX.Y.Z dist/`, uploads the installer bundles and
   `installers-checksums.txt` to the draft release and publishes it.

`main` never contains pinned installers: the pinned files exist only in the release assets.

### Release assets

| Asset | From |
|---|---|
| `spotlane-vX.Y.Z-{darwin,linux}-{amd64,arm64}.tar.gz`, `spotlane-vX.Y.Z-windows-{amd64,arm64}.zip` | this repo |
| `spotlane-vX.Y.Z.spdx.json` | this repo |
| `checksums.txt`, `checksums.txt.sigstore.json` | this repo |
| `spotlane-aws-vX.Y.Z.yaml` (CloudFormation) | server workflow, `bundle-installers.sh` |
| `spotlane-gcp-vX.Y.Z.tar.gz` (Terraform module) | server workflow, `bundle-installers.sh` |
| `spotlane-azure-vX.Y.Z.json` (ARM), `spotlane-azure-vX.Y.Z.tar.gz` (Bicep) | server workflow, `bundle-installers.sh` |
| `installers-checksums.txt`, `installers-checksums.txt.sigstore.json` | server workflow |

### Pin points

`pin-release.sh` rewrites exactly these, and fails if one is missing or already pinned:

| File | Pin |
|---|---|
| `deploy/aws/template.yaml` | `Parameters.ServerSourceImage.Default` = the `-aws` image digest |
| `deploy/gcp/variables.tf` | `variable "image"` `default` = the server image digest |
| `deploy/azure/main.bicep` | `param serverImage` default = the server image digest |
| `deploy/azure/azuredeploy.json` | `parameters.serverImage.defaultValue` = the server image digest |
| `deploy/aws/template.yaml` | `Parameters.RunnerImageBuilderSourceImage.Default` = the builder image digest |
| `deploy/gcp/variables.tf` | `variable "runner_image_builder"` `default` = the builder image digest |
| `deploy/azure/main.bicep` | `param runnerImageBuilder` default = the builder image digest |
| `deploy/azure/azuredeploy.json` | `parameters.runnerImageBuilder.defaultValue` = the builder image digest |

Server references must look like `ghcr.io/spotlane/spotlane-server@sha256:<64 hex>`, the builder
reference like `ghcr.io/spotlane/spotlane-image-builder@sha256:<64 hex>`.

## Secrets

Both `spotlane/spotlane` and `spotlane/spotlane-server` need:

| Secret | Value |
|---|---|
| `RELEASE_APP_CLIENT_ID` | Client ID of the release GitHub App |
| `RELEASE_APP_PRIVATE_KEY` | A private key (PEM) of that app |

Tokens are minted per job with `actions/create-github-app-token`, scoped to `owner: spotlane`
and only the repositories the job needs.

## GitHub App

Create an app owned by the `spotlane` organization with no webhook and these **repository
permissions**:

| Permission | Access | Why |
|---|---|---|
| Actions | Read and write | this repo dispatches `release.yml` in `spotlane-server` ([Create a workflow dispatch event](https://docs.github.com/en/rest/actions/workflows#create-a-workflow-dispatch-event)) |
| Contents | Read and write | release-please pushes the release branch and creates the draft release in `spotlane`; the server workflow uploads to and publishes it, and creates the `vX.Y.Z` tag in `spotlane-server` |
| Issues | Read and write | release-please manages labels on the release PR |
| Pull requests | Read and write | release-please opens and updates the release PR; PRs opened by an app token trigger CI, unlike `GITHUB_TOKEN` |
| Metadata | Read-only | mandatory for every app |

Install it on `spotlane/spotlane` and `spotlane/spotlane-server` only ("Only select
repositories").

## One-time setup

1. Create the GitHub App above and generate a private key.
2. Install it on `spotlane/spotlane` and `spotlane/spotlane-server`.
3. Add `RELEASE_APP_CLIENT_ID` and `RELEASE_APP_PRIVATE_KEY` as Actions secrets in both repositories.
4. After the first server release pushes `ghcr.io/spotlane/spotlane-server` and
   `ghcr.io/spotlane/spotlane-image-builder`, open each package's settings in the organization
   and change its visibility to **Public** (a package is private when first published).

## Reproducing a build

```bash
git checkout vX.Y.Z
make dist VERSION=vX.Y.Z
cat dist/checksums.txt
```

The archives match the release when built with the Go version from `go.mod` on Linux (GNU tar,
gzip). `checksums.txt` in a local build covers only the archives; the release one also lists
the SBOM.

## Verifying a release

Install [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) v3.

CLI archives and SBOM:

```bash
cosign verify-blob checksums.txt \
  --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/spotlane/spotlane/\.github/workflows/release-please\.yml@refs/heads/main$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --ignore-missing -c checksums.txt
```

Server images (both the multi-arch and the `-aws` image, by digest):

```bash
cosign verify ghcr.io/spotlane/spotlane-server@sha256:<digest> \
  --certificate-identity-regexp '^https://github\.com/spotlane/spotlane-server/\.github/workflows/release\.yml@refs/heads/main$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
cosign verify-attestation ghcr.io/spotlane/spotlane-server@sha256:<digest> \
  --type spdxjson \
  --certificate-identity-regexp '^https://github\.com/spotlane/spotlane-server/\.github/workflows/release\.yml@refs/heads/main$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Installers: the digests in `spotlane-aws-*.yaml`, `spotlane-gcp-*.tar.gz` (`variables.tf`) and
`spotlane-azure-*` must be the ones verified above, and the installer checksums must verify:

```bash
cosign verify-blob installers-checksums.txt \
  --bundle installers-checksums.txt.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/spotlane/spotlane-server/\.github/workflows/release\.yml@refs/heads/main$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum -c installers-checksums.txt
```
