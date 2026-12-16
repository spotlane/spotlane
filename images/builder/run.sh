#!/usr/bin/env bash
set -euo pipefail

root="${SPOTLANE_IMAGES_ROOT:-/opt/spotlane/images}"
bindir="${SPOTLANE_BIN_DIR:-/opt/spotlane/bin}"
work="${SPOTLANE_WORK_DIR:-$(mktemp -d "${TMPDIR:-/tmp}/spotlane-images.XXXXXX")}"
cloud="${SPOTLANE_CLOUD:-}"
images="${SPOTLANE_IMAGES:-ubuntu24-full-x64 ubuntu24-full-arm64}"
keep="${SPOTLANE_KEEP:-3}"
release="${SPOTLANE_VERSION:-dev}"
aws_prefix="${SPOTLANE_AWS_PARAMETER_PREFIX:-/spotlane/images}"
builder_tag="spotlane-builder"
builder_value="installer"

log() { printf '%s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*" >&2; }

prefix() {
  local line
  while IFS= read -r line || [ -n "$line" ]; do
    printf '[%s] %s\n' "$1" "$line"
  done
}

die() { log "error: $*"; exit 1; }

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  else
    shasum -a 256 "$1" | cut -d' ' -f1
  fi
}

source_for() {
  local family=ubuntu
  [[ "$2" != windows* ]] || family=windows
  case "$1" in
    aws) echo "amazon-ebs.$family" ;;
    gcp) echo "googlecompute.$family" ;;
    azure) echo "azure-arm.$family" ;;
  esac
}

drop_newest() {
  awk -v k="$1" '{ line[NR] = $0 } END { for (i = 1; i <= NR - k; i++) print line[i] }'
}

label_value() {
  printf '%s' "$1" | tr '[:upper:]' '[:lower:]' | tr -c 'a-z0-9_\n-' '-' | cut -c1-63
}

validate() {
  case "$cloud" in
    aws | gcp | azure) ;;
    *) die "SPOTLANE_CLOUD must be aws, gcp or azure, got '$cloud'" ;;
  esac
  [[ "$keep" =~ ^[1-9][0-9]*$ ]] || die "SPOTLANE_KEEP must be a positive integer, got '$keep'"
  [[ "$aws_prefix" =~ ^(/[A-Za-z0-9_.-]+)+$ ]] || die "SPOTLANE_AWS_PARAMETER_PREFIX '$aws_prefix' is not a parameter path"
  local img count=0
  for img in $images; do
    [[ "$img" =~ ^(ubuntu[0-9]{2}-full-(x64|arm64)|ubuntu24-gpu-x64|windows25-full-x64)$ ]] || die "unsupported image '$img'"
    [[ -f "$root/vars/$img.pkrvars.hcl" ]] || die "no var file for image '$img'"
    count=$((count + 1))
  done
  ((count > 0)) || die "SPOTLANE_IMAGES is empty"
}

binary_for() {
  local arch="${1##*-}" goarch
  goarch="$arch"
  [[ "$arch" == x64 ]] && goarch=amd64
  local bin="$bindir/spotlane-linux-$goarch"
  [[ "$1" != windows* ]] || bin="$bindir/spotlane-windows-$goarch.exe"
  [[ -f "$bin" ]] || die "missing $bin"
  echo "$bin"
}

build_one() {
  local img="$1" bin sum
  bin="$(binary_for "$img")"
  sum="$(sha256 "$bin")"
  packer build \
    -color=false \
    -only="spotlane.$(source_for "$cloud" "$img")" \
    -var-file="$root/vars/$img.pkrvars.hcl" \
    -var "spotlane_binary=$bin" \
    -var "spotlane_sha256=$sum" \
    -var "manifest_path=$work/$img.json" \
    -var "tags={\"$builder_tag\":\"$builder_value\",\"spotlane-release\":\"$(label_value "$release")\"}" \
    "$root/packer"
}

build_all() {
  local img pid failed=0
  local -a pids=() names=()
  for img in $images; do
    log "building $img on $cloud"
    (build_one "$img" 2>&1 | prefix "$img") &
    pids+=("$!")
    names+=("$img")
  done
  for i in "${!pids[@]}"; do
    pid="${pids[$i]}"
    if wait "$pid"; then
      log "built ${names[$i]}"
    else
      log "build of ${names[$i]} failed"
      failed=1
    fi
  done
  return "$failed"
}

artifact() {
  jq -er '.builds | sort_by(.build_time) | last | .artifact_id' "$work/$1.json"
}

aws_amis() {
  local id part
  id="$(artifact "$1")"
  for part in ${id//,/ }; do
    [[ "$part" =~ ^[a-z]{2}(-[a-z]+)+-[0-9]+:ami-[0-9a-f]+$ ]] || die "unexpected artifact part '$part' for $1"
    echo "${part%%:*} ${part#*:}"
  done
}

publish_aws() {
  local img="$1" region ami
  while read -r region ami; do
    aws ssm put-parameter --region "$region" --name "$aws_prefix/$img" --type String \
      --data-type aws:ec2:image --value "$ami" --overwrite >/dev/null
    log "published $aws_prefix/$img = $ami in $region"
  done < <(aws_amis "$img")
}

prune_aws() {
  local img="$1" region current ami snaps s _
  while read -r region _; do
    current="$(aws ssm get-parameter --region "$region" --name "$aws_prefix/$img" --query Parameter.Value --output text)"
    aws ec2 describe-images --region "$region" --owners self \
      --filters "Name=tag:spotlane-image,Values=$img" "Name=tag:$builder_tag,Values=$builder_value" \
      --query 'sort_by(Images,&CreationDate)[].ImageId' --output text | tr '\t' '\n' | sed '/^$/d' \
      | drop_newest "$keep" | while read -r ami; do
        [[ "$ami" == "$current" ]] && continue
        snaps="$(aws ec2 describe-images --region "$region" --image-ids "$ami" \
          --query 'Images[0].BlockDeviceMappings[].Ebs.SnapshotId' --output text)"
        aws ec2 deregister-image --region "$region" --image-id "$ami"
        for s in $snaps; do
          [[ "$s" == None ]] || aws ec2 delete-snapshot --region "$region" --snapshot-id "$s"
        done
        log "pruned $ami in $region"
      done
  done < <(aws_amis "$img")
}

gcp_token() {
  curl -fsS -H 'Metadata-Flavor: Google' \
    'http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token' | jq -er .access_token
}

prune_gcp() {
  local img="$1" project="${PKR_VAR_gcp_project_id:-}" token api name
  [[ -n "$project" ]] || die "PKR_VAR_gcp_project_id is required"
  token="$(gcp_token)"
  api="https://compute.googleapis.com/compute/v1/projects/$project/global/images"
  curl -fsS -G -H "Authorization: Bearer $token" "$api" \
    --data-urlencode "filter=(labels.spotlane-image = \"$img\") AND (labels.$builder_tag = \"$builder_value\")" \
    --data-urlencode 'maxResults=500' \
    | jq -r '.items // [] | sort_by(.creationTimestamp) | .[].name' | drop_newest "$keep" \
    | while read -r name; do
      curl -fsS -X DELETE -H "Authorization: Bearer $token" "$api/$name" >/dev/null
      log "pruned $name"
    done
}

azure_token() {
  local resource='https://management.azure.com/'
  if [[ -n "${IDENTITY_ENDPOINT:-}" && -n "${IDENTITY_HEADER:-}" ]]; then
    curl -fsS -G -H "X-IDENTITY-HEADER: $IDENTITY_HEADER" "$IDENTITY_ENDPOINT" \
      --data-urlencode 'api-version=2019-08-01' --data-urlencode "resource=$resource" \
      --data-urlencode "client_id=${AZURE_CLIENT_ID:-}" | jq -er .access_token
  else
    curl -fsS -G -H 'Metadata: true' 'http://169.254.169.254/metadata/identity/oauth2/token' \
      --data-urlencode 'api-version=2018-02-01' --data-urlencode "resource=$resource" \
      --data-urlencode "client_id=${AZURE_CLIENT_ID:-}" | jq -er .access_token
  fi
}

prune_azure() {
  local img="$1" sub="${PKR_VAR_azure_subscription_id:-}" rg="${PKR_VAR_azure_gallery_resource_group:-}"
  local gallery="${PKR_VAR_azure_gallery_name:-}" token api id
  [[ -n "$sub" && -n "$rg" && -n "$gallery" ]] || die "PKR_VAR_azure_subscription_id, PKR_VAR_azure_gallery_resource_group and PKR_VAR_azure_gallery_name are required"
  token="$(azure_token)"
  api="https://management.azure.com/subscriptions/$sub/resourceGroups/$rg/providers/Microsoft.Compute/galleries/$gallery/images/$img/versions"
  curl -fsS -G -H "Authorization: Bearer $token" "$api" --data-urlencode 'api-version=2023-07-03' \
    | jq -r '.value // [] | sort_by(.properties.publishingProfile.publishedDate) | .[].id' | drop_newest "$keep" \
    | while read -r id; do
      curl -fsS -X DELETE -H "Authorization: Bearer $token" \
        "https://management.azure.com$id?api-version=2023-07-03" >/dev/null
      log "pruned $id"
    done
}

azure_login() {
  [[ "$cloud" == azure && -n "${IDENTITY_ENDPOINT:-}" ]] || return 0
  [[ -z "${PKR_VAR_azure_client_secret:-}" ]] || return 0
  local args=(login --identity --allow-no-subscriptions --output none)
  [[ -z "${AZURE_CLIENT_ID:-}" ]] || args+=(--client-id "$AZURE_CLIENT_ID")
  az "${args[@]}"
  export PKR_VAR_azure_client_id=""
  log "signed in to Azure CLI with the managed identity"
}

main() {
  validate
  mkdir -p "$work"
  azure_login
  log "spotlane $release: building [$images] on $cloud, keeping $keep per image"
  local status=0 img
  build_all || status=1
  for img in $images; do
    [[ -s "$work/$img.json" ]] || continue
    if [[ "$cloud" == aws ]]; then
      publish_aws "$img" || status=1
    fi
    "prune_$cloud" "$img" || { log "pruning $img failed"; status=1; }
  done
  return "$status"
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  main "$@"
fi
