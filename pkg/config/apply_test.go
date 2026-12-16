package config

import (
	"strings"
	"testing"

	"github.com/spotlane/spotlane/pkg/labels"
)

const applyYAML = `
version: 1
defaults: {spot: required}
images:
  base-arm: {arch: arm64, os: linux, refs: {aws: ami-1}}
runners:
  plain: {cpu: 4}
  closed: {cpu: 4, private: true, spot: disabled, noRetry: true, gpu: 1}
  bad: {cpu: 4, extras: [ramdisk], disk: "80:st1"}
`

func applied(t *testing.T, label string) *labels.Inspection {
	t.Helper()
	cfg, err := Load(strings.NewReader(applyYAML))
	if err != nil {
		t.Fatal(err)
	}
	in, err := labels.Inspect([]string{label})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Apply(in, []string{"house-image"})
	return in
}

func TestApplyPrecedence(t *testing.T) {
	for label, want := range map[string]labels.SpotMode{
		"spotlane=1":                              labels.SpotRequired,
		"spotlane=1/spot=preferred":               labels.SpotPreferred,
		"spotlane=1/runner=plain":                 labels.SpotRequired,
		"spotlane=1/runner=closed":                labels.SpotDisabled,
		"spotlane=1/runner=closed/spot=preferred": labels.SpotPreferred,
	} {
		in := applied(t, label)
		if in.Err() != nil || in.Spec.Spot != want {
			t.Errorf("%s: spot %q, %v; want %q", label, in.Spec.Spot, in.Err(), want)
		}
	}
	in := applied(t, "spotlane=1/runner=closed/retry=true/gpu=0/private=false")
	if in.Spec.NoRetry || in.Spec.GPU != 0 || !in.Spec.Private || len(in.Warnings) != 1 || in.Err() != nil {
		t.Errorf("explicit settings: %+v, warnings %v, %v", in.Spec, in.Warnings, in.Err())
	}
}

func TestApplyImage(t *testing.T) {
	in := applied(t, "spotlane=1/image=windows25-full-x64")
	if in.Err() != nil || in.Spec.OS != "windows" || in.Spec.Arch != labels.ArchX64 {
		t.Errorf("windows image: %+v, %v", in.Spec, in.Err())
	}
	if in := applied(t, "spotlane=1/image=house-image"); in.Err() != nil {
		t.Errorf("server image: %v", in.Err())
	}
	for label, want := range map[string]string{
		"spotlane=1/image=base-arm/arch=x64":               "arch=x64 does not match image",
		"spotlane=1/image=base-arm/os=windows":             "os=windows does not match image",
		"spotlane=1/os=windows/arch=arm64":                 "x64 only",
		"spotlane=1/image=base-amr":                        `did you mean "base-arm"?`,
		"spotlane=1/image=windows25-full-x64/extras=tmpfs": "Linux only",
		"spotlane=1/runner=plian":                          `unknown runner "plian"; did you mean "plain"?`,
		"spotlane=1/runner=bad":                            `unknown extra "ramdisk"`,
		"spotlane=1/runner=plain/disk=80:gp3/cloud=azure":  "exists only on aws",
	} {
		if err := applied(t, label).Err(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", label, err, want)
		}
	}
}

func TestLint(t *testing.T) {
	cfg, err := Load(strings.NewReader(applyYAML))
	if err != nil {
		t.Fatal(err)
	}
	got, warns := cfg.Lint()
	if len(got) != 2 || len(warns) != 0 || !strings.Contains(got[0], `runner "bad"`) || !strings.Contains(strings.Join(got, "\n"), "st1") {
		t.Fatalf("lint: %q", got)
	}
}
