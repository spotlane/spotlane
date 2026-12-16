package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/spotlane/spotlane/pkg/labels"
)

func (c *Config) Apply(in *labels.Inspection, serverImages []string) {
	spec, asked := in.Spec, *in.Spec
	_, known := c.Runners[spec.Runner]
	if spec.Runner != "" && !known {
		in.Reject("unknown runner %q%s", spec.Runner, labels.Suggest(spec.Runner, slices.Sorted(maps.Keys(c.Runners))))
	} else if err := c.Resolve(spec); err != nil {
		in.Reject("%s", strings.TrimPrefix(err.Error(), "config: "))
	}
	r := c.Runners[spec.Runner]
	c.keepExplicit(in, asked, r)
	if spec.Arch != "" {
		if a, err := labels.ParseArch(string(spec.Arch)); err != nil {
			in.Reject("runner %q: %v", spec.Runner, err)
		} else {
			spec.Arch = a
		}
	}
	c.applyPlatform(in, serverImages)
	in.Check()
}

func (c *Config) keepExplicit(in *labels.Inspection, asked labels.JobSpec, r Runner) {
	spec := in.Spec
	if in.Explicit["spot"] {
		spec.Spot = asked.Spot
	} else {
		spot := string(c.Defaults.Spot)
		if r.Spot != "" {
			spot = string(r.Spot)
		}
		if spot != "" {
			mode, err := labels.ParseSpot(spot)
			if err != nil {
				in.Reject("spotlane.yml: %v", err)
			} else {
				spec.Spot = mode
			}
		}
	}
	if in.Explicit["retry"] {
		spec.NoRetry = asked.NoRetry
	}
	if in.Explicit["gpu"] && asked.GPU == 0 {
		spec.GPU, spec.GPUModel = 0, asked.GPUModel
	}
	if in.Explicit["private"] && !asked.Private && r.Private {
		in.Warn("private=false has no effect: runner %q is private", spec.Runner)
	}
}

func (c *Config) applyPlatform(in *labels.Inspection, serverImages []string) {
	spec := in.Spec
	if _, ok := c.Images[spec.Image]; spec.Image != "" && !ok {
		names := slices.Concat(slices.Sorted(maps.Keys(c.Images)), builtinImages, serverImages)
		if !slices.Contains(names, spec.Image) {
			in.Reject("unknown image %q%s", spec.Image, labels.Suggest(spec.Image, names))
			return
		}
	}
	os, err := labels.ParseOS(spec.OS)
	if err != nil {
		return
	}
	spec.OS = os
	if spec.GPUModel != "" && spec.GPU == 0 && in.Explicit["gpu"] {
		return
	}
	if err := c.ResolvePlatform(spec); err != nil {
		in.Reject("%s", strings.TrimPrefix(err.Error(), "config: "))
	}
}

func (c *Config) Lint() (problems, warnings []string) {
	if c.Defaults.Spot != "" {
		if _, err := labels.ParseSpot(string(c.Defaults.Spot)); err != nil {
			problems = append(problems, "defaults.spot: "+err.Error())
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.Runners)) {
		in := &labels.Inspection{Spec: &labels.JobSpec{RunID: "0", Runner: name, Spot: labels.SpotPreferred}, Explicit: map[string]bool{}}
		d := *c
		d.Defaults.Spot = ""
		d.Apply(in, nil)
		for _, p := range in.Problems {
			problems = append(problems, fmt.Sprintf("runner %q: %s", name, p))
		}
		for _, w := range in.Warnings {
			warnings = append(warnings, fmt.Sprintf("runner %q: %s", name, w))
		}
	}
	return problems, warnings
}
