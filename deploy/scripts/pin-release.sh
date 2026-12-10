#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "$here/../../scripts/reproducible.sh"
root="${SPOTLANE_ROOT:-$(cd "$here/../.." && pwd)}"

image_re='^ghcr\.io/spotlane/spotlane-server@sha256:[0-9a-f]{64}$'
builder_re='^ghcr\.io/spotlane/spotlane-image-builder@sha256:[0-9a-f]{64}$'

aws_file="deploy/aws/template.yaml"
gcp_file="deploy/gcp/variables.tf"
bicep_file="deploy/azure/main.bicep"
arm_file="deploy/azure/azuredeploy.json"

if [[ $# -ne 4 ]]; then
  echo "usage: $0 VERSION SERVER_IMAGE AWS_IMAGE BUILDER_IMAGE" >&2
  echo "  server images: ghcr.io/spotlane/spotlane-server@sha256:<64 hex>" >&2
  echo "  builder image: ghcr.io/spotlane/spotlane-image-builder@sha256:<64 hex>" >&2
  exit 2
fi
version="$1" server_image="$2" aws_image="$3" builder_image="$4"

repro_require_version "$version"
[[ "$server_image" =~ $image_re ]] || repro_die "SERVER_IMAGE '$server_image' must match $image_re"
[[ "$aws_image" =~ $image_re ]] || repro_die "AWS_IMAGE '$aws_image' must match $image_re"
[[ "$server_image" != "$aws_image" ]] || repro_die "SERVER_IMAGE and AWS_IMAGE must be different digests"
[[ "$builder_image" =~ $builder_re ]] || repro_die "BUILDER_IMAGE '$builder_image' must match $builder_re"
command -v jq >/dev/null 2>&1 || repro_die "jq not found"

for f in "$aws_file" "$gcp_file" "$bicep_file" "$arm_file"; do
  [[ -f "$root/$f" ]] || repro_die "pin point file $root/$f not found"
done

work="$(mktemp -d "${TMPDIR:-/tmp}/spotlane-pin.XXXXXX")"
trap 'rm -rf "$work"' EXIT

aws_block() {
  awk -v mode="$1" -v ref="${3:-}" -v name="$4" '
    /^[^ #]/ { section = $0 }
    inblock && ($0 ~ /^[^ ]/ || $0 ~ /^  [^ ]/) { inblock = 0 }
    section ~ /^Parameters:/ && $0 ~ ("^  " name ":[ ]*$") { n++; inblock = 1; if (mode != "show") print; next }
    mode == "show" { if (inblock) print; next }
    inblock && mode == "replace" && /^    Default:/ { print "    Default: " ref; next }
    inblock && mode == "insert" && /^    Type:/ { print; print "    Default: " ref; next }
    { print }
    END { if (n != 1) exit 3 }
  ' "$2"
}

pin_aws() {
  local ref="$1" src="$2" dst="$3" name="$4" block
  block="$(aws_block show "$src" "" "$name")" || repro_die "$aws_file: parameter $name must appear exactly once under Parameters"
  grep -q '^    Type:' <<<"$block" || repro_die "$aws_file: $name has no Type"
  if grep -q '^    Default:' <<<"$block"; then
    if grep '^    Default:' <<<"$block" | grep -q '@sha256:'; then
      repro_die "$aws_file: $name is already pinned"
    fi
    aws_block replace "$src" "$ref" "$name" > "$dst"
  else
    aws_block insert "$src" "$ref" "$name" > "$dst"
  fi
}

gcp_block() {
  awk -v mode="$1" -v ref="${3:-}" -v name="$4" '
    $0 ~ ("^variable \"" name "\" \\{[ ]*$") { n++; inblock = 1; if (mode != "show") print; next }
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
  local ref="$1" src="$2" dst="$3" name="$4" block
  block="$(gcp_block show "$src" "" "$name")" || repro_die "$gcp_file: variable \"$name\" must appear exactly once"
  grep -q '^  type[ ]*=' <<<"$block" || repro_die "$gcp_file: variable \"$name\" has no type"
  if grep -q '^  default[ ]*=' <<<"$block"; then
    if grep '^  default[ ]*=' <<<"$block" | grep -q '@sha256:'; then
      repro_die "$gcp_file: variable \"$name\" is already pinned"
    fi
    gcp_block replace "$src" "$ref" "$name" > "$dst"
  else
    gcp_block insert "$src" "$ref" "$name" > "$dst"
  fi
}

pin_bicep() {
  local ref="$1" src="$2" dst="$3" name="$4" line re
  [[ "$(grep -c "^param $name string" "$src")" == 1 ]] || repro_die "$bicep_file: param $name must appear exactly once"
  line="$(grep "^param $name string" "$src")"
  [[ "$line" != *@sha256:* ]] || repro_die "$bicep_file: param $name is already pinned"
  re="^param $name string( = .*)?$"
  [[ "$line" =~ $re ]] || repro_die "$bicep_file: unexpected declaration: $line"
  awk -v ref="$ref" -v name="$name" '$0 ~ ("^param " name " string( |$)") { print "param " name " string = '\''" ref "'\''"; next } { print }' "$src" > "$dst"
}

arm_block() {
  awk -v mode="$1" -v ref="${3:-}" -v name="$4" '
    /^  "parameters": \{$/ { inparams = 1 }
    inparams && /^  \},?$/ { inparams = 0 }
    inblock && /^    \},?$/ { inblock = 0 }
    inparams && $0 ~ ("^    \"" name "\": \\{$") { n++; inblock = 1; if (mode != "show") print; next }
    mode == "show" { if (inblock) print; next }
    inblock && mode == "replace" && /^      "defaultValue": / { print "      \"defaultValue\": \"" ref "\","; next }
    inblock && mode == "insert" && /^      "type": "string",$/ { print; print "      \"defaultValue\": \"" ref "\","; next }
    { print }
    END { if (n != 1) exit 3 }
  ' "$2"
}

pin_arm() {
  local ref="$1" src="$2" dst="$3" name="$4" block
  jq -e --arg n "$name" '.parameters[$n].type == "string"' "$src" >/dev/null || repro_die "$arm_file: parameters.$name is missing or not a string"
  block="$(arm_block show "$src" "" "$name")" || repro_die "$arm_file: parameters.$name must appear exactly once"
  grep -q '^      "type": "string",$' <<<"$block" || repro_die "$arm_file: parameters.$name has an unexpected layout"
  if grep -q '^      "defaultValue": ' <<<"$block"; then
    if grep '^      "defaultValue": ' <<<"$block" | grep -q '@sha256:'; then
      repro_die "$arm_file: parameters.$name is already pinned"
    fi
    arm_block replace "$src" "$ref" "$name" > "$dst"
  else
    arm_block insert "$src" "$ref" "$name" > "$dst"
  fi
  diff <(jq -S --arg n "$name" --arg ref "$ref" '.parameters[$n].defaultValue = $ref' "$src") <(jq -S . "$dst") >/dev/null \
    || repro_die "$arm_file: rewrite changed more than parameters.$name.defaultValue"
}

check_one_change() {
  local file="$1" src="$2" dst="$3" ref="$4" changed
  changed="$(diff "$src" "$dst" | grep -c '^[<>]' || true)"
  [[ "$changed" == 1 || "$changed" == 2 ]] || repro_die "$file: expected a one-line change, got $changed changed lines"
  [[ "$(grep -c -F "$ref" "$dst")" == 1 ]] || repro_die "$file: pinned reference not found exactly once"
}

stage() {
  local fn="$1" file="$2" ref="$3" name="$4" cur out
  cur="$work/$(echo "$file" | tr / _)"
  [[ -f "$cur" ]] || cp "$root/$file" "$cur"
  out="$cur.next"
  "$fn" "$ref" "$cur" "$out" "$name"
  if [[ -n "$(tail -c 1 "$cur")" ]]; then
    printf '%s' "$(cat "$out")" > "$out.trimmed"
    mv "$out.trimmed" "$out"
  fi
  check_one_change "$file" "$cur" "$out" "$ref"
  mv "$out" "$cur"
}

stage pin_aws "$aws_file" "$aws_image" ServerSourceImage
stage pin_aws "$aws_file" "$builder_image" RunnerImageBuilderSourceImage
stage pin_gcp "$gcp_file" "$server_image" image
stage pin_gcp "$gcp_file" "$builder_image" runner_image_builder
stage pin_bicep "$bicep_file" "$server_image" serverImage
stage pin_bicep "$bicep_file" "$builder_image" runnerImageBuilder
stage pin_arm "$arm_file" "$server_image" serverImage
stage pin_arm "$arm_file" "$builder_image" runnerImageBuilder

for file in "$aws_file" "$gcp_file" "$bicep_file" "$arm_file"; do
  cat "$work/$(echo "$file" | tr / _)" > "$root/$file"
  echo "pinned $file"
done
echo "pinned installers to $version"
