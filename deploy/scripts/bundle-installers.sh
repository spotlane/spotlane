#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "$here/../../scripts/reproducible.sh"
root="${SPOTLANE_ROOT:-$(cd "$here/../.." && pwd)}"

ref_re='ghcr\.io/spotlane/spotlane-server@sha256:[0-9a-f]{64}'

if [[ $# -ne 2 ]]; then
  echo "usage: $0 VERSION OUTDIR" >&2
  exit 2
fi
version="$1" out="$2"
repro_require_version "$version"

aws_default() {
  awk -v name="$1" '
    /^[^ #]/ { section = $0 }
    inblock && ($0 ~ /^[^ ]/ || $0 ~ /^  [^ ]/) { inblock = 0 }
    section ~ /^Parameters:/ && $0 ~ ("^  " name ":[ ]*$") { inblock = 1; next }
    inblock && /^    Default:/ { sub(/^    Default:[ ]*/, ""); gsub(/["'\'']/, ""); print }
  ' "$root/deploy/aws/template.yaml"
}

gcp_default() {
  awk -v name="$1" '
    $0 ~ ("^variable \"" name "\" \\{") { inblock = 1; next }
    inblock && /^\}/ { inblock = 0 }
    inblock && /^  default[ ]*=/ { sub(/^[^=]*=[ ]*/, ""); gsub(/"/, ""); print }
  ' "$root/deploy/gcp/variables.tf"
}

builder_re='ghcr\.io/spotlane/spotlane-image-builder@sha256:[0-9a-f]{64}'
aws_builder="$(aws_default RunnerImageBuilderSourceImage)"
gcp_builder="$(gcp_default runner_image_builder)"
bicep_builder="$(sed -n "s/^param runnerImageBuilder string = '\(.*\)'\$/\1/p" "$root/deploy/azure/main.bicep")"
arm_builder="$(jq -r '.parameters.runnerImageBuilder.defaultValue // empty' "$root/deploy/azure/azuredeploy.json")"
for pair in "aws:$aws_builder" "gcp:$gcp_builder" "azure-bicep:$bicep_builder" "azure-arm:$arm_builder"; do
  [[ "${pair#*:}" =~ ^${builder_re}$ ]] || repro_die "${pair%%:*} installer is not pinned to an image builder digest (run deploy/scripts/pin-release.sh first)"
done
[[ "$aws_builder" == "$gcp_builder" && "$aws_builder" == "$bicep_builder" && "$aws_builder" == "$arm_builder" ]] \
  || repro_die "installers are pinned to different image builders"

aws_ref="$(awk '
  /^[^ #]/ { section = $0 }
  inblock && ($0 ~ /^[^ ]/ || $0 ~ /^  [^ ]/) { inblock = 0 }
  section ~ /^Parameters:/ && /^  ServerSourceImage:[ ]*$/ { inblock = 1; next }
  inblock && /^    Default:/ { sub(/^    Default:[ ]*/, ""); gsub(/["'\'']/, ""); print }
' "$root/deploy/aws/template.yaml")"
gcp_ref="$(awk '
  /^variable "image" \{/ { inblock = 1; next }
  inblock && /^\}/ { inblock = 0 }
  inblock && /^  default[ ]*=/ { sub(/^[^=]*=[ ]*/, ""); gsub(/"/, ""); print }
' "$root/deploy/gcp/variables.tf")"
bicep_ref="$(sed -n "s/^param serverImage string = '\(.*\)'\$/\1/p" "$root/deploy/azure/main.bicep")"
arm_ref="$(jq -r '.parameters.serverImage.defaultValue // empty' "$root/deploy/azure/azuredeploy.json")"

for pair in "aws:$aws_ref" "gcp:$gcp_ref" "azure-bicep:$bicep_ref" "azure-arm:$arm_ref"; do
  [[ "${pair#*:}" =~ ^${ref_re}$ ]] || repro_die "${pair%%:*} installer is not pinned to an image digest (run deploy/scripts/pin-release.sh first)"
done
[[ "$gcp_ref" == "$bicep_ref" && "$gcp_ref" == "$arm_ref" ]] || repro_die "GCP and Azure installers are pinned to different images"
[[ "$aws_ref" != "$gcp_ref" ]] || repro_die "AWS installer must be pinned to the -aws image, not the multi-arch server image"

aws_out="spotlane-aws-$version.yaml"
gcp_out="spotlane-gcp-$version.tar.gz"
arm_out="spotlane-azure-$version.json"
azure_out="spotlane-azure-$version.tar.gz"
sums="installers-checksums.txt"

mkdir -p "$out"
out="$(cd "$out" && pwd)"
for f in "$aws_out" "$gcp_out" "$arm_out" "$azure_out"; do
  [[ ! -e "$out/$f" ]] || repro_die "$out/$f already exists"
done

epoch="$(repro_epoch "$root")"
work="$(mktemp -d "${TMPDIR:-/tmp}/spotlane-bundle.XXXXXX")"
trap 'rm -rf "$work"' EXIT

stage_module() {
  local src="$1" dst="$2" rel
  mkdir -p "$dst"
  (cd "$src" && find . -type f) | sed 's|^\./||' | LC_ALL=C sort | while IFS= read -r rel; do
    case "/$rel" in
      /.terraform.lock.hcl) ;;
      */.*) continue ;;
    esac
    case "$rel" in
      *.tfstate | *.tfstate.* | *.tfvars | *.pem | *.zip) continue ;;
    esac
    mkdir -p "$dst/$(dirname "$rel")"
    cp "$src/$rel" "$dst/$rel"
  done
}

cp "$root/deploy/aws/template.yaml" "$work/$aws_out"
cp "$root/deploy/azure/azuredeploy.json" "$work/$arm_out"

stage_module "$root/deploy/gcp" "$work/gcp/spotlane-gcp-$version"
repro_tgz "$work/gcp" "$work/$gcp_out" "$epoch"

stage_module "$root/deploy/azure" "$work/azure/spotlane-azure-$version"
repro_tgz "$work/azure" "$work/$azure_out" "$epoch"

for f in "$aws_out" "$gcp_out" "$arm_out" "$azure_out"; do
  chmod 0644 "$work/$f"
  cp "$work/$f" "$out/$f"
done
(cd "$out" && repro_sha256 "$aws_out" "$arm_out" "$azure_out" "$gcp_out" >> "$sums")
echo "wrote installer bundles for $version to $out"
