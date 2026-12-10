#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "$here/../../scripts/reproducible.sh"
root="$(cd "$here/../.." && pwd)"
module="$root/deploy/gcp"

command -v terraform >/dev/null 2>&1 || repro_die "terraform not found"
command -v jq >/dev/null 2>&1 || repro_die "jq not found"

unset GOOGLE_APPLICATION_CREDENTIALS GOOGLE_CREDENTIALS GOOGLE_OAUTH_ACCESS_TOKEN
CLOUDSDK_CONFIG="$(mktemp -d "${TMPDIR:-/tmp}/spotlane-gcloud.XXXXXX")"
export CLOUDSDK_CONFIG
export CHECKPOINT_DISABLE=1

work="$(mktemp -d "${TMPDIR:-/tmp}/spotlane-check-gcp.XXXXXX")"
trap 'rm -rf "$work" "$CLOUDSDK_CONFIG"' EXIT

echo "== terraform fmt"
terraform -chdir="$module" fmt -check -recursive

echo "== terraform init"
terraform -chdir="$module" init -backend=false -input=false -lockfile=readonly >/dev/null

echo "== terraform validate"
terraform -chdir="$module" validate

if command -v tflint >/dev/null 2>&1; then
  echo "== tflint"
  tflint --chdir="$module" --init >/dev/null
  tflint --chdir="$module" --format compact
elif [[ -n "${CI:-}" ]]; then
  repro_die "tflint is required in CI"
else
  echo "== tflint not found, skipped"
fi

echo "== terraform test (main, unpinned)"
terraform -chdir="$module" test

for example in terraform.tfvars.example terraform.tfvars.locked-down.example; do
  echo "== terraform test ($example)"
  terraform -chdir="$module" test -test-directory=tests/examples -var-file="$example"
done

echo "== release bundle"
fake_root="$work/root"
mkdir -p "$fake_root/deploy"
for d in aws azure gcp; do
  (cd "$root/deploy" && tar --exclude .terraform -cf - "$d") | (cd "$fake_root/deploy" && tar -xf -)
done
server_ref="ghcr.io/spotlane/spotlane-server@sha256:$(printf 'a%.0s' {1..64})"
aws_ref="ghcr.io/spotlane/spotlane-server@sha256:$(printf 'b%.0s' {1..64})"
builder_ref="ghcr.io/spotlane/spotlane-image-builder@sha256:$(printf 'c%.0s' {1..64})"
SPOTLANE_ROOT="$fake_root" "$here/pin-release.sh" v0.0.0-check "$server_ref" "$aws_ref" "$builder_ref"
SPOTLANE_ROOT="$fake_root" SOURCE_DATE_EPOCH=1700000000 "$here/bundle-installers.sh" v0.0.0-check "$work/dist"

mkdir -p "$work/extract"
tar -xzf "$work/dist/spotlane-gcp-v0.0.0-check.tar.gz" -C "$work/extract"
bundle="$work/extract/spotlane-gcp-v0.0.0-check"
[[ -f "$bundle/.terraform.lock.hcl" ]] || repro_die "bundle has no .terraform.lock.hcl"
[[ ! -e "$bundle/.tflint.hcl" ]] || repro_die "bundle contains .tflint.hcl"
grep -qF "\"$server_ref\"" "$bundle/variables.tf" || repro_die "bundle variables.tf is not pinned to $server_ref"

echo "== terraform test (release bundle, pinned)"
terraform -chdir="$bundle" init -backend=false -input=false -lockfile=readonly >/dev/null
terraform -chdir="$bundle" validate
terraform -chdir="$bundle" test -test-directory=tests/pinned
terraform -chdir="$bundle" test

echo "gcp installer checks passed"
