package config

import (
	"strings"
	"testing"

	"github.com/spotlane/spotlane/pkg/labels"
)

func TestResolvePlatform(t *testing.T) {
	c := &Config{Images: map[string]Image{
		"acme-win":   {OS: "windows", Arch: labels.ArchX64},
		"acme-arm":   {Arch: labels.ArchARM64},
		"acme-plain": {},
		"acme-mac":   {OS: "macos"},
	}}
	for _, tc := range []struct {
		name  string
		in    labels.JobSpec
		image string
		os    string
		arch  labels.Arch
		gpu   int
		err   string
	}{
		{name: "plain", os: "linux"},
		{name: "gpu default image", in: labels.JobSpec{GPU: 1}, image: ImageUbuntuGPU, os: "linux", arch: labels.ArchX64, gpu: 1},
		{name: "gpu model implies one gpu", in: labels.JobSpec{GPUModel: "t4"}, image: ImageUbuntuGPU, os: "linux", arch: labels.ArchX64, gpu: 1},
		{name: "gpu own image", in: labels.JobSpec{GPU: 2, Image: "acme-plain"}, image: "acme-plain", os: "linux", gpu: 2},
		{name: "gpu arm64", in: labels.JobSpec{GPU: 1, Arch: labels.ArchARM64}, err: "arch=arm64 does not match image"},
		{name: "gpu on an image without driver", in: labels.JobSpec{GPU: 1, Image: "ubuntu24-full-x64"}, err: "no GPU driver"},
		{name: "windows default image", in: labels.JobSpec{OS: "Windows"}, image: ImageWindows, os: "windows", arch: labels.ArchX64},
		{name: "windows from image", in: labels.JobSpec{Image: ImageWindows}, image: ImageWindows, os: "windows", arch: labels.ArchX64},
		{name: "windows from own image", in: labels.JobSpec{Image: "acme-win"}, image: "acme-win", os: "windows", arch: labels.ArchX64},
		{name: "windows own image without os", in: labels.JobSpec{OS: "windows", Image: "acme-plain"}, image: "acme-plain", os: "windows", arch: labels.ArchX64},
		{name: "windows arm64", in: labels.JobSpec{OS: "windows", Arch: labels.ArchARM64}, err: "x64 only"},
		{name: "windows gpu", in: labels.JobSpec{OS: "windows", GPU: 1}, err: "no builtin Windows image"},
		{name: "os and image disagree", in: labels.JobSpec{OS: "linux", Image: ImageWindows}, err: "does not match image"},
		{name: "arch from image", in: labels.JobSpec{Image: "acme-arm"}, image: "acme-arm", os: "linux", arch: labels.ArchARM64},
		{name: "arm64 builtin", in: labels.JobSpec{Image: "ubuntu22-full-arm64"}, image: "ubuntu22-full-arm64", os: "linux", arch: labels.ArchARM64},
		{name: "unknown os", in: labels.JobSpec{OS: "macos"}, err: "unknown os"},
		{name: "unknown image os", in: labels.JobSpec{Image: "acme-mac"}, err: "unknown os"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := tc.in
			err := c.ResolvePlatform(&s)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("err = %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if s.Image != tc.image || s.OS != tc.os || s.Arch != tc.arch || s.GPU != tc.gpu {
				t.Errorf("got image=%q os=%q arch=%q gpu=%d", s.Image, s.OS, s.Arch, s.GPU)
			}
		})
	}
}

func TestImageOS(t *testing.T) {
	for name, want := range map[string]string{ImageWindows: "windows", ImageUbuntuGPU: "linux", "acme": ""} {
		if got := ImageOS(name); got != want {
			t.Errorf("ImageOS(%q) = %q, want %q", name, got, want)
		}
	}
}
