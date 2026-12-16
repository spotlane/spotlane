package config

import (
	"strings"
	"testing"

	"github.com/spotlane/spotlane/pkg/labels"
)

func TestImportRunsOnWarnsForEverythingLost(t *testing.T) {
	cfg, warns, err := ImportRunsOn(strings.NewReader(`
_extends: .github-private
images:
  by-name: {platform: linux, arch: x64, name: "acme-*"}
  empty: {platform: linux}
  tagged: {ami: ami-0123456789abcdef0, arch: x64, preinstall: "echo hi"}
runners:
  full:
    image: ubuntu24-full-x64
    cpu: [2, 4]
    ram: 8
    family: [m7i]
    volume: 100gb:gp3:500mbps:6000iops
    sticky: build-cache:30gb
    retry: "false"
    private: true
    spot: only
    ssh: true
    nested-virt: true
    tags: ["team:ci"]
    zone: us-east-1a
    extras: [s3-cache, efs, ecr-cache]
  odd:
    image: ubuntu24-full-x64
    cpu: 2
    disk: large
    spot: pco
    retry: sometimes
    sticky: "::"
  wrong-disk:
    image: ubuntu24-full-x64
    cpu: 2
    volume: 100gb:st1
pools:
  p:
    runner: odd
    env: staging
    schedule:
      - {name: default, hot: 1}
  with-disk:
    runner: full
    schedule:
      - {name: default, hot: 1}
`))
	if err != nil {
		t.Fatal(err)
	}
	f := cfg.Runners["full"]
	want := DiskSpec(labels.Disk{SizeGiB: 100, Type: "gp3", ThroughputMBs: 500, IOPS: 6000})
	if f.Disk != want || f.Sticky != "build-cache:30gb" || !f.NoRetry || !f.Private || f.Spot != labels.SpotRequired || len(f.Extras) != 1 || f.Extras[0] != labels.ExtraCache {
		t.Errorf("full: %+v", f)
	}
	if o := cfg.Runners["odd"]; o.Spot != labels.SpotPreferred || o.Sticky != "" || o.NoRetry || !o.Disk.IsZero() {
		t.Errorf("odd: %+v", o)
	}
	if cfg.Images["tagged"].Refs["aws"] != "ami-0123456789abcdef0" || len(cfg.Images["by-name"].Refs) != 0 || len(cfg.Pools) != 1 || cfg.Pools["p"].Schedule[0].Hot != 1 {
		t.Errorf("images %+v pools %+v", cfg.Images, cfg.Pools)
	}
	for _, w := range []string{
		`"_extends"`, `image "by-name" is looked up by AMI name "acme-*"`, `image "empty" is looked up`, `image "tagged": key "preinstall"`,
		`"ssh"`, `"nested-virt"`, `"tags"`, `"zone"`, `extra "efs"`, `extra "ecr-cache"`,
		`disk "large"`, `allocation strategies`, `retry "sometimes"`, `sticky "::"`,
		`disk type st1`, `pool "p": env "staging"`, `pool "with-disk" dropped: it uses runner "full" with a sticky disk`,
	} {
		if !hasWarn(warns, w) {
			t.Errorf("no warning with %q", w)
		}
	}
	if t.Failed() {
		t.Log(strings.Join(warns, "\n"))
	}
}
