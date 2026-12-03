package config

import (
	"os"
	"strings"
	"testing"

	"github.com/spotlane/spotlane/pkg/labels"
)

func TestImportRunsOnFixture(t *testing.T) {
	f, err := os.Open("testdata/runs-on.example.yml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	cfg, warns, err := ImportRunsOn(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Runners) != 7 || len(cfg.Pools) != 1 {
		t.Fatalf("runners=%d pools=%d", len(cfg.Runners), len(cfg.Pools))
	}
	w := cfg.Runners["windows-x64"]
	if w.CPU != (IntRange{8, 16}) || w.Disk != 120 || w.Family[0] != "m7i" {
		t.Errorf("windows runner: %+v", w)
	}
	if cfg.Runners["big-mem-arm"].Spot != labels.SpotPreferred || cfg.Runners["gpu-x64"].Spot != labels.SpotDisabled {
		t.Errorf("spot not mapped")
	}
	if got := cfg.Runners["build-x64"].Extras; len(got) != 2 || got[1] != "tmpfs" {
		t.Errorf("extras: %v", got)
	}
	if !hasWarn(warns, `AMI name "custom-ubuntu24-full-arm64`) {
		t.Errorf("expected arch/AMI mismatch warning, got %v", warns)
	}
	if !hasWarn(warns, `"some-vendor-image" is a RunsOn built-in`) {
		t.Errorf("expected unknown image warning, got %v", warns)
	}
}

func TestResolve(t *testing.T) {
	cfg, err := Load(strings.NewReader(`
version: 1
images:
  base-arm: {arch: arm64, refs: {aws: ami-1, gcp: ubuntu-2404-arm64}}
runners:
  big:
    cpu: [8, 16]
    image: base-arm
    spot: disabled
    clouds: [gcp]
`))
	if err != nil {
		t.Fatal(err)
	}
	spec, _ := labels.Parse("spotlane=1/runner=big/cpu=12")
	if err := cfg.Resolve(spec); err != nil {
		t.Fatal(err)
	}
	if spec.CPU != (labels.Range{Min: 12, Max: 12}) || spec.Arch != labels.ArchARM64 || spec.Spot != labels.SpotDisabled || spec.Clouds[0] != "gcp" {
		t.Fatalf("resolved: %+v", spec)
	}

	compat, _ := labels.Parse("runs-on=1/runner=2cpu-linux-x64")
	if err := cfg.Resolve(compat); err != nil {
		t.Fatalf("RunsOn built-in should resolve: %v", err)
	}
	unknown, _ := labels.Parse("spotlane=1/runner=nope")
	if err := cfg.Resolve(unknown); err == nil {
		t.Fatal("expected unknown runner error")
	}
}

func TestLoadRejectsBadConfig(t *testing.T) {
	for _, y := range []string{
		"version: 1\nrunners: {a: {cpu: [8, 2]}}",
		"version: 1\nrunners: {a: {image: missing}}",
		"version: 1\npools: {p: {runner: ghost}}",
		"version: 1\nbogus: true",
	} {
		if _, err := Load(strings.NewReader(y)); err == nil {
			t.Errorf("expected error for %q", y)
		}
	}
}

func hasWarn(ws []string, sub string) bool {
	for _, w := range ws {
		if strings.Contains(w, sub) {
			return true
		}
	}
	return false
}
