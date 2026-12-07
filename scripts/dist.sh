#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/.." && pwd)"
source "$here/reproducible.sh"

targets=(darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64)

usage() {
  echo "usage: $0 build VERSION OUTDIR | $0 checksums OUTDIR" >&2
  exit 2
}

build() {
  local version="$1" out="$2" epoch work target goos goarch name bin stage
  repro_require_version "$version"
  if [[ -e "$out" ]] && [[ -n "$(ls -A "$out")" ]]; then
    repro_die "$out is not empty"
  fi
  mkdir -p "$out"
  out="$(cd "$out" && pwd)"
  epoch="$(repro_epoch "$root")"
  work="$(mktemp -d "${TMPDIR:-/tmp}/spotlane-dist.XXXXXX")"
  trap 'rm -rf "$work"' RETURN
  for target in "${targets[@]}"; do
    goos="${target%/*}"
    goarch="${target#*/}"
    name="spotlane-$version-$goos-$goarch"
    bin=spotlane
    [[ "$goos" == windows ]] && bin=spotlane.exe
    stage="$work/$name"
    mkdir -p "$stage" "$out/build/$name"
    (cd "$root" && CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build -trimpath \
      -ldflags "-s -w -X main.version=$version" -o "$out/build/$name/$bin" ./cmd/spotlane)
    cp "$out/build/$name/$bin" "$root/LICENSE" "$root/README.md" "$stage/"
    if [[ "$goos" == windows ]]; then
      repro_zip "$stage" "$out/$name.zip" "$epoch"
    else
      repro_tgz "$stage" "$out/$name.tar.gz" "$epoch"
    fi
    echo "built $name"
  done
}

checksums() {
  local out="$1"
  [[ -d "$out" ]] || repro_die "$out does not exist"
  (
    cd "$out"
    export LC_ALL=C
    files=()
    for f in *; do
      case "$f" in
        *.tar.gz | *.zip | *.spdx.json) files+=("$f") ;;
      esac
    done
    ((${#files[@]})) || repro_die "no release files in $out"
    repro_sha256 "${files[@]}" > checksums.txt
  )
  echo "wrote $out/checksums.txt"
}

case "${1:-}" in
  build) [[ $# -eq 3 ]] || usage; build "$2" "$3" ;;
  checksums) [[ $# -eq 2 ]] || usage; checksums "$2" ;;
  *) usage ;;
esac
