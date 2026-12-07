#!/usr/bin/env bash

repro_die() {
  echo "error: $*" >&2
  exit 1
}

repro_require_version() {
  [[ "$1" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || repro_die "invalid version '$1' (want vMAJOR.MINOR.PATCH[-PRERELEASE])"
}

repro_epoch() {
  if [[ -n "${SOURCE_DATE_EPOCH:-}" ]]; then
    [[ "$SOURCE_DATE_EPOCH" =~ ^[0-9]+$ ]] || repro_die "SOURCE_DATE_EPOCH must be an integer"
    echo "$SOURCE_DATE_EPOCH"
    return
  fi
  git -C "${1:-.}" log -1 --format=%ct 2>/dev/null || repro_die "set SOURCE_DATE_EPOCH (not in a git checkout)"
}

repro_touch_stamp() {
  if date -u -d "@$1" +%Y%m%d%H%M.%S >/dev/null 2>&1; then
    date -u -d "@$1" +%Y%m%d%H%M.%S
  else
    date -u -r "$1" +%Y%m%d%H%M.%S
  fi
}

repro_sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$@"
  else
    shasum -a 256 "$@"
  fi
}

repro_normalize() {
  local dir="$1" epoch="$2" stamp
  stamp="$(repro_touch_stamp "$epoch")"
  find "$dir" -type d -exec chmod 0755 {} +
  find "$dir" -type f -perm -u+x -exec chmod 0755 {} +
  find "$dir" -type f ! -perm -u+x -exec chmod 0644 {} +
  find "$dir" -exec env TZ=UTC touch -h -t "$stamp" {} +
}

repro_list() {
  (cd "$1" && find . -mindepth 1 | sed 's|^\./||' | LC_ALL=C sort)
}

repro_tgz() {
  local dir="$1" out="$2" epoch="$3"
  local -a owner
  repro_normalize "$dir" "$epoch"
  if tar --version 2>/dev/null | grep -q 'GNU tar'; then
    owner=(--owner=0 --group=0 --numeric-owner)
  else
    owner=(--uid 0 --gid 0 --uname root --gname root)
  fi
  repro_list "$dir" | tar -c -f - -C "$dir" --format=ustar "${owner[@]}" --no-recursion -T - | gzip -n -9 > "$out"
}

repro_zip() {
  local dir="$1" out="$2" epoch="$3" abs
  command -v zip >/dev/null 2>&1 || repro_die "zip not found"
  repro_normalize "$dir" "$epoch"
  abs="$(cd "$(dirname "$out")" && pwd)/$(basename "$out")"
  repro_list "$dir" | (cd "$dir" && TZ=UTC zip -X -D -q -@ "$abs")
}
