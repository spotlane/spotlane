package config

import (
	"maps"
	"slices"
	"strings"

	"github.com/spotlane/spotlane/pkg/labels"
)

type warnFunc func(format string, a ...any)

var runsOnHints = map[string]string{
	"_extends":    "copy the shared settings into this file",
	"ssh":         "Spotlane runners accept no SSH connections",
	"preinstall":  "put the script in the image or in a job step",
	"prerun":      "run the script as the first job step",
	"nested-virt": "Spotlane does not turn on nested virtualization",
	"tags":        "Spotlane does not add custom tags",
	"zone":        "Spotlane picks the zone; limit regions with the region label",
	"env":         "an install serves one environment",
}

func (r rest) warn(warnf warnFunc, kind, name string) {
	for _, k := range slices.Sorted(maps.Keys(r)) {
		hint := runsOnHints[k]
		if hint != "" {
			hint = "; " + hint
		}
		warnf("%s %q: key %q not translated%s", kind, name, k, hint)
	}
}

func (im runsOnImage) refs(name string, warnf warnFunc) map[string]string {
	if im.AMI != "" {
		return map[string]string{"aws": im.AMI}
	}
	warnf("image %q is looked up by AMI name %q of owner %q, which Spotlane does not do; set refs.aws to an AMI ID or an SSM parameter name before use", name, im.Name, im.Owner)
	return nil
}

func runsOnSpot(name, v string, warnf warnFunc) labels.SpotMode {
	switch v {
	case "only":
		return labels.SpotRequired
	case "pco", "lp", "co", "cop", "capacity-optimized-prioritized":
		v = "preferred"
		fallthrough
	case "price-capacity-optimized", "lowest-price", "capacity-optimized":
		warnf("runner %q spot: allocation strategies do not exist in Spotlane, which weighs price and interruption risk itself; using preferred", name)
	}
	mode, err := labels.ParseSpot(v)
	if err != nil {
		warnf("runner %q spot: %v; the default is used", name, err)
	}
	return mode
}

func runsOnDisk(name string, r runsOnRunner, warnf warnFunc) DiskSpec {
	vol := r.Volume
	if r.Disk != "" {
		switch {
		case vol != "":
			warnf("runner %q: disk %q ignored, volume is set", name, r.Disk)
		case r.Disk == "default" || r.Disk == "large":
			warnf("runner %q: disk %q not translated; set a size in GiB", name, r.Disk)
		default:
			vol = r.Disk
		}
	}
	if vol == "" {
		return DiskSpec{}
	}
	d, err := labels.ParseDisk(vol)
	if err != nil {
		warnf("runner %q volume %q not translated: %v", name, vol, err)
		return DiskSpec{}
	}
	return DiskSpec(d)
}

func runsOnExtras(name string, in []string, warnf warnFunc) []string {
	var out []string
	for _, e := range in {
		if slices.Contains(labels.Extras, e) {
			out = append(out, e)
			continue
		}
		warnf("runner %q: extra %q has no Spotlane equivalent and is dropped", name, e)
	}
	return out
}

func (r runsOnRunner) translate(name string, cr *Runner, warnf warnFunc) {
	if r.Sticky != "" {
		if _, err := labels.ParseSticky(r.Sticky); err != nil {
			warnf("runner %q sticky %q not translated: %v", name, r.Sticky, err)
		} else {
			cr.Sticky = r.Sticky
		}
	}
	switch strings.ToLower(r.Retry) {
	case "", "when-interrupted", "true":
	case "false":
		cr.NoRetry = true
	default:
		warnf("runner %q: retry %q not translated", name, r.Retry)
	}
	r.Extra.warn(warnf, "runner", name)
}
