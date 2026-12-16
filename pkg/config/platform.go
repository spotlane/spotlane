package config

import (
	"fmt"
	"strings"

	"github.com/spotlane/spotlane/pkg/labels"
)

const (
	ImageUbuntuGPU = "ubuntu24-gpu-x64"
	ImageWindows   = "windows25-full-x64"
)

type imageTraits struct {
	os    string
	arch  labels.Arch
	noGPU bool
}

func builtinTraits(name string) (imageTraits, bool) {
	if !isBuiltinImage(name) {
		return imageTraits{}, false
	}
	t := imageTraits{os: labels.OSLinux, arch: labels.ArchX64, noGPU: name != ImageUbuntuGPU}
	if strings.HasPrefix(name, "windows") {
		t.os = labels.OSWindows
	}
	if strings.HasSuffix(name, "-arm64") {
		t.arch = labels.ArchARM64
	}
	return t, true
}

func (c *Config) imageTraits(name string) (imageTraits, error) {
	if im, ok := c.Images[name]; ok {
		os, err := labels.ParseOS(im.OS)
		if err != nil {
			return imageTraits{}, fmt.Errorf("config: image %q: %w", name, err)
		}
		arch := im.Arch
		if arch != "" {
			if arch, err = labels.ParseArch(string(arch)); err != nil {
				return imageTraits{}, fmt.Errorf("config: image %q: %w", name, err)
			}
		}
		return imageTraits{os: os, arch: arch}, nil
	}
	t, _ := builtinTraits(name)
	return t, nil
}

func (c *Config) ResolvePlatform(spec *labels.JobSpec) error {
	os, err := labels.ParseOS(spec.OS)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if spec.GPUModel != "" && spec.GPU == 0 {
		spec.GPU = 1
	}
	if spec.Image == "" {
		switch {
		case os == labels.OSWindows && spec.GPU > 0:
			return fmt.Errorf("config: there is no builtin Windows image with a GPU driver; set image= to one of your own")
		case os == labels.OSWindows:
			spec.Image = ImageWindows
		case spec.GPU > 0:
			spec.Image = ImageUbuntuGPU
		}
	}
	t, err := c.imageTraits(spec.Image)
	if err != nil {
		return err
	}
	if os != "" && t.os != "" && os != t.os {
		return fmt.Errorf("config: os=%s does not match image %q, which is %s", os, spec.Image, t.os)
	}
	if os == "" {
		os = t.os
	}
	if os == "" {
		os = labels.OSLinux
	}
	if spec.Arch == labels.ArchARM64 && os == labels.OSWindows {
		return fmt.Errorf("config: windows runners are x64 only, got arch=%s", spec.Arch)
	}
	if t.arch != "" && spec.Arch != "" && spec.Arch != t.arch {
		return fmt.Errorf("config: arch=%s does not match image %q, which is %s", spec.Arch, spec.Image, t.arch)
	}
	if spec.Arch == "" {
		spec.Arch = t.arch
	}
	if spec.Arch == "" && os == labels.OSWindows {
		spec.Arch = labels.ArchX64
	}
	if spec.GPU > 0 && t.noGPU {
		return fmt.Errorf("config: image %q has no GPU driver; use %s or an image of your own for gpu=%d", spec.Image, ImageUbuntuGPU, spec.GPU)
	}
	spec.OS = os
	return nil
}

func ImageOS(name string) string {
	t, _ := builtinTraits(name)
	return t.os
}
