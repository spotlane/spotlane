#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "$here/../../scripts/reproducible.sh"
root="${SPOTLANE_ROOT:-$(cd "$here/../.." && pwd)}"

image_re='^ghcr\.io/spotlane/spotlane-server@sha256:[0-9a-f]{64}$'

aws_file="deploy/aws/template.yaml"
gcp_file="deploy/gcp/variables.tf"
bicep_file="deploy/azure/main.bicep"
arm_file="deploy/azure/azuredeploy.json"

if [[ $# -ne 3 ]]; then
  echo "usage: $0 VERSION SERVER_IMAGE AWS_IMAGE" >&2
  echo "  images: ghcr.io/spotlane/spotlane-server@sha256:<64 hex>" >&2
  exit 2
fi
version="$1" server_image="$2" aws_image="$3"

repro_require_version "$version"
[[ "$server_image" =~ $image_re ]] || repro_die "SERVER_IMAGE '$server_image' must match $image_re"
[[ "$aws_image" =~ $image_re ]] || repro_die "AWS_IMAGE '$aws_image' must match $image_re"
[[ "$server_image" != "$aws_image" ]] || repro_die "SERVER_IMAGE and AWS_IMAGE must be different digests"
command -v jq >/dev/null 2>&1 || repro_die "jq not found"

for f in "$aws_file" "$gcp_file" "$bicep_file" "$arm_file"; do
  [[ -f "$root/$f" ]] || repro_die "pin point file $root/$f not found"
done

work="$(mktemp -d "${TMPDIR:-/tmp}/spotlane-pin.XXXXXX")"
trap 'rm -rf "$work"' EXIT

aws_block() {
  awk -v mode="$1" -v ref="${3:-}" '
    /^[^ #]/ { section = $0 }
    inblock && ($0 ~ /^[^ ]/ || $0 ~ /^  [^ ]/) { inblock = 0 }
    section ~ /^Parameters:/ && /^  ServerSourceImage:[ ]*$/ { n++; inblock = 1; if (mode != "show") print; next }
    mode == "show" { if (inblock) print; next }
    inblock && mode == "replace" && /^    Default:/ { print "    Default: " ref; next }
    inblock && mode == "insert" && /^    Type:/ { print; print "    Default: " ref; next }
    { print }
    END { if (n != 1) exit 3 }
  ' "$2"
}

pin_aws() {
  local ref="$1" src="$2" dst="$3" block
  block="$(aws_block show "$src")" || repro_die "$aws_file: parameter ServerSourceImage must appear exactly once under Parameters"
  grep -q '^    Type:' <<<"$block" || repro_die "$aws_file: ServerSourceImage has no Type"
  if grep -q '^    Default:' <<<"$block"; then
    if grep '^    Default:' <<<"$block" | grep -q '@sha256:'; then
      repro_die "$aws_file: ServerSourceImage is already pinned"
    fi
    aws_block replace "$src" "$ref" > "$dst"
  else
    aws_block insert "$src" "$ref" > "$dst"
  fi
}

gcp_block() {
  awk -v mode="$1" -v ref="${3:-}" '
    /^variable "image" \{[ ]*$/ { n++; inblock = 1; if (mode != "show") print; next }
    inblock && /^\}/ { inblock = 0 }
    mode == "show" { if (inblock) print; next }
    inblock && mode == "replace" && /^  default[ ]*=/ { sub(/=.*/, "= \"" ref "\""); print; next }
    inblock && mode == "insert" && /^  type[ ]*=/ {
      print
      width = index($0, "=") - 3
      printf "  %-" width "s= \"%s\"\n", "default", ref
      next
    }
    { print }
    END { if (n != 1) exit 3 }
  ' "$2"
}

pin_gcp() {
  local ref="$1" src="$2" dst="$3" block
  block="$(gcp_block show "$src")" || repro_die "$gcp_file: variable \"image\" must appear exactly once"
  grep -q '^  type[ ]*=' <<<"$block" || repro_die "$gcp_file: variable \"image\" has no type"
  if grep -q '^  default[ ]*=' <<<"$block"; then
    if grep '^  default[ ]*=' <<<"$block" | grep -q '@sha256:'; then
      repro_die "$gcp_file: variable \"image\" is already pinned"
    fi
    gcp_block replace "$src" "$ref" > "$dst"
  else
    gcp_block insert "$src" "$ref" > "$dst"
  fi
}

pin_bicep() {
  local ref="$1" src="$2" dst="$3" line
  [[ "$(grep -c '^param serverImage string' "$src")" == 1 ]] || repro_die "$bicep_file: param serverImage must appear exactly once"
  line="$(grep '^param serverImage string' "$src")"
  [[ "$line" != *@sha256:* ]] || repro_die "$bicep_file: param serverImage is already pinned"
  [[ "$line" =~ ^param\ serverImage\ string(\ =\ .*)?$ ]] || repro_die "$bicep_file: unexpected declaration: $line"
  awk -v ref="$ref" '/^param serverImage string/ { print "param serverImage string = '\''" ref "'\''"; next } { print }' "$src" > "$dst"
}

arm_block() {
  awk -v mode="$1" -v ref="${3:-}" '
    /^  "parameters": \{$/ { inparams = 1 }
    inparams && /^  \},?$/ { inparams = 0 }
    inblock && /^    \},?$/ { inblock = 0 }
    inparams && /^    "serverImage": \{$/ { n++; inblock = 1; if (mode != "show") print; next }
    mode == "show" { if (inblock) print; next }
    inblock && mode == "replace" && /^      "defaultValue": / { print "      \"defaultValue\": \"" ref "\","; next }
    inblock && mode == "insert" && /^      "type": "string",$/ { print; print "      \"defaultValue\": \"" ref "\","; next }
    { print }
    END { if (n != 1) exit 3 }
  ' "$2"
}

pin_arm() {
  local ref="$1" src="$2" dst="$3" block
  jq -e '.parameters.serverImage.type == "string"' "$src" >/dev/null || repro_die "$arm_file: parameters.serverImage is missing or not a string"
  block="$(arm_block show "$src")" || repro_die "$arm_file: parameters.serverImage must appear exactly once"
  grep -q '^      "type": "string",$' <<<"$block" || repro_die "$arm_file: parameters.serverImage has an unexpected layout"
  if grep -q '^      "defaultValue": ' <<<"$block"; then
    if grep '^      "defaultValue": ' <<<"$block" | grep -q '@sha256:'; then
      repro_die "$arm_file: parameters.serverImage is already pinned"
    fi
    arm_block replace "$src" "$ref" > "$dst"
  else
    arm_block insert "$src" "$ref" > "$dst"
  fi
  diff <(jq -S --arg ref "$ref" '.parameters.serverImage.defaultValue = $ref' "$src") <(jq -S . "$dst") >/dev/null \
    || repro_die "$arm_file: rewrite changed more than parameters.serverImage.defaultValue"
}

check_one_change() {
  local file="$1" src="$2" dst="$3" ref="$4" changed
  changed="$(diff "$src" "$dst" | grep -c '^[<>]' || true)"
  [[ "$changed" == 1 || "$changed" == 2 ]] || repro_die "$file: expected a one-line change, got $changed changed lines"
  [[ "$(grep -c -F "$ref" "$dst")" == 1 ]] || repro_die "$file: pinned reference not found exactly once"
}

stage() {
  local fn="$1" file="$2" ref="$3" out
  out="$work/$(echo "$file" | tr / _)"
  "$fn" "$ref" "$root/$file" "$out"
  if [[ -n "$(tail -c 1 "$root/$file")" ]]; then
    printf '%s' "$(cat "$out")" > "$out.trimmed"
    mv "$out.trimmed" "$out"
  fi
  check_one_change "$file" "$root/$file" "$out" "$ref"
}

stage pin_aws "$aws_file" "$aws_image"
stage pin_gcp "$gcp_file" "$server_image"
stage pin_bicep "$bicep_file" "$server_image"
stage pin_arm "$arm_file" "$server_image"

for file in "$aws_file" "$gcp_file" "$bicep_file" "$arm_file"; do
  cat "$work/$(echo "$file" | tr / _)" > "$root/$file"
  echo "pinned $file"
done
echo "pinned installers to $version"
