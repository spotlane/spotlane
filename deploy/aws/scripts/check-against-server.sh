#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
server="${SPOTLANE_SERVER_DIR:-$here/../../../spotlane-server}"
golden="$here/testdata/create-table-input.json"
work="$(mktemp -d "${TMPDIR:-/tmp}/spotlane-table.XXXXXX")"
trap 'rm -rf "$work"' EXIT

if [[ ! -f "$server/internal/platform/aws/table.go" ]]; then
  echo "spotlane-server not found at $server (set SPOTLANE_SERVER_DIR)" >&2
  exit 2
fi
server="$(cd "$server" && pwd)"

cat > "$work/dump_test.go" <<'GO'
package aws

import (
	"encoding/json"
	"os"
	"testing"
)

func prune(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, x := range t {
			if p := prune(x); p != nil {
				out[k] = p
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	case []any:
		if len(t) == 0 {
			return nil
		}
		out := make([]any, 0, len(t))
		for _, x := range t {
			out = append(out, prune(x))
		}
		return out
	case string:
		if t == "" {
			return nil
		}
	case bool:
		if !t {
			return nil
		}
	}
	return v
}

func pruned(t *testing.T, in any) map[string]any {
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return prune(v).(map[string]any)
}

func TestDumpCreateTableInput(t *testing.T) {
	m := pruned(t, CreateTableInput("TABLE"))
	delete(m, "TableName")
	m["TimeToLiveSpecification"] = pruned(t, TimeToLiveInput("TABLE"))["TimeToLiveSpecification"]
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("SPOTLANE_TABLE_OUT"), append(out, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}
GO

cat > "$work/config_test.go" <<'GO'
package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRenderedInstallerConfigs(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(os.Getenv("SPOTLANE_RENDER_DIR"), "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no rendered configs: %v", err)
	}
	for _, f := range files {
		r, err := os.Open(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(r); err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
		}
		r.Close()
	}
}
GO

printf '{"Replace":{"%s":"%s","%s":"%s"}}\n' \
  "$server/internal/platform/aws/zz_dump_table_test.go" "$work/dump_test.go" \
  "$server/internal/app/zz_installer_config_test.go" "$work/config_test.go" > "$work/overlay.json"

export GOCACHE="${GOCACHE:-$work/gocache}"
mkdir -p "$work/render"
(cd "$here/../.." && SPOTLANE_RENDER_DIR="$work/render" go test -count=1 -run '^TestServerConfigRenders$' ./deploy/aws/ >/dev/null)

(cd "$server" && GOFLAGS=-mod=readonly GOPROXY=off SPOTLANE_TABLE_OUT="$work/actual.json" \
  go test -count=1 -overlay "$work/overlay.json" -run '^TestDumpCreateTableInput$' ./internal/platform/aws/ >/dev/null)
(cd "$server" && GOFLAGS=-mod=readonly GOPROXY=off SPOTLANE_RENDER_DIR="$work/render" \
  go test -count=1 -overlay "$work/overlay.json" -run '^TestRenderedInstallerConfigs$' ./internal/app/)

if [[ "${1:-}" == "-update" ]]; then
  cp "$work/actual.json" "$golden"
  echo "updated $golden"
fi

if ! diff -u "$golden" "$work/actual.json"; then
  echo "testdata/create-table-input.json is stale: rerun with -update, then go test ./deploy/aws/" >&2
  exit 1
fi
(cd "$here/../.." && go test -count=1 ./deploy/aws/)
