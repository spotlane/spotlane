package labels

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

var Keys = []string{
	"runner", "size", "cpu", "ram", "arch", "os", "gpu", "gpu-model", "disk", "volume", "sticky", "pool", "retry",
	"family", "image", "cloud", "region", "spot", "private", "extras",
}

var (
	Extras = []string{ExtraCache, ExtraCacheAlias, ExtraTmpfs}
	Clouds = []string{"aws", "gcp", "azure"}
	OSes   = []string{OSLinux, OSWindows}
)

var valueHints = map[string]string{
	"cpu":    "want a number, a range such as 2-8, or a minimum such as 4+",
	"ram":    "want GiB as a number, a range such as 8-32, or a minimum such as 16+",
	"arch":   "want x64 or arm64",
	"gpu":    "want a number of GPUs",
	"disk":   "want a size such as 100 or size:type:<n>mbps:<n>iops",
	"volume": "want a size such as 100 or size:type:<n>mbps:<n>iops",
	"sticky": "want a size such as 50 or name:50",
	"retry":  "want when-interrupted or false",
	"spot":   "want true, false, preferred or required",
}

type Inspection struct {
	Spec     *JobSpec
	Explicit map[string]bool
	Problems []string
	Warnings []string
}

func (i *Inspection) Reject(format string, a ...any) {
	i.Problems = append(i.Problems, fmt.Sprintf(format, a...))
}

func (i *Inspection) Warn(format string, a ...any) {
	i.Warnings = append(i.Warnings, fmt.Sprintf(format, a...))
}

func (i *Inspection) Err() error {
	if len(i.Problems) == 0 {
		return nil
	}
	return errors.New("labels: " + strings.Join(i.Problems, "; "))
}

func Inspect(jobLabels []string) (*Inspection, error) {
	var ours, loose []string
	for _, l := range jobLabels {
		if strings.HasPrefix(l, "spotlane=") {
			ours = append(ours, l)
		} else if k, _, ok := strings.Cut(l, "="); ok && slices.Contains(Keys, k) {
			loose = append(loose, l)
		}
	}
	if len(ours) == 0 {
		return nil, ErrNotSpotlane
	}
	in := inspectLabel(ours[0])
	if err := CheckPool(ours[0]); errors.Is(err, ErrPoolConflict) {
		in.Reject("%s", strings.TrimPrefix(err.Error(), "labels: "))
	}
	if len(ours) > 1 {
		in.Reject("the job has %d spotlane= labels; put every setting in one", len(ours))
	}
	for _, l := range loose {
		in.Warn("label %q is separate from the spotlane= label and has no effect; write it as /%s", l, l)
	}
	return in, nil
}

func inspectLabel(label string) *Inspection {
	in := &Inspection{Spec: &JobSpec{Spot: SpotPreferred}, Explicit: map[string]bool{}}
	segs := strings.Split(strings.TrimSpace(label), "/")
	_, in.Spec.RunID, _ = strings.Cut(segs[0], "=")
	if in.Spec.RunID == "" {
		in.Reject("spotlane= has no run id; use spotlane=${{ github.run_id }}/...")
	}
	for _, seg := range segs[1:] {
		if seg == "" {
			continue
		}
		k, v, ok := strings.Cut(seg, "=")
		switch {
		case !ok:
			in.Reject("%q is not key=value%s", seg, suggest(seg, Keys))
			continue
		case !slices.Contains(Keys, k):
			_ = in.Spec.set(k, v)
			in.Reject("unknown key %q%s", k, suggest(k, Keys))
			continue
		case v == "":
			in.Reject("%s= has no value", k)
			continue
		}
		name := k
		if name == "volume" {
			name = "disk"
		}
		if in.Explicit[name] {
			in.Reject("%s is set more than once", name)
			continue
		}
		in.Explicit[name] = true
		in.set(k, v)
	}
	return in
}

func (i *Inspection) set(k, v string) {
	if err := i.Spec.set(k, v); err != nil {
		hint := valueHints[k]
		if hint == "" {
			hint = err.Error()
		}
		i.Reject("%s=%s is not valid: %s", k, v, hint)
		return
	}
	switch k {
	case "size":
		if v != "auto" {
			i.Reject("size=%s is not valid: the only size is auto; use cpu and ram", v)
		}
	case "private":
		if v != "true" && v != "false" {
			i.Reject("private=%s is not valid: want true or false", v)
		}
	case "cpu", "ram":
		if r := map[string]Range{"cpu": i.Spec.CPU, "ram": i.Spec.RAMGiB}[k]; r.Min < 1 {
			i.Reject("%s=%s is not valid: the minimum is 1", k, v)
		}
	}
}

func (i *Inspection) Check() {
	s := i.Spec
	if s.OS != "" {
		s.OS = strings.ToLower(s.OS)
		if !slices.Contains(OSes, s.OS) {
			i.Reject("os=%s is not supported%s", s.OS, suggest(s.OS, OSes))
		}
	}
	for _, c := range s.Clouds {
		if !slices.Contains(Clouds, c) {
			i.Reject("unknown cloud %q%s", c, suggest(c, Clouds))
		}
	}
	for _, e := range s.Extras {
		if !slices.Contains(Extras, e) {
			i.Reject("unknown extra %q%s", e, suggest(e, Extras))
		}
	}
	if s.AutoSize {
		if s.CPU == (Range{}) && s.RAMGiB == (Range{}) {
			i.Warn("size=auto has no effect and no cpu or ram is set, so the cheapest machine of any size is used; set cpu and ram")
		} else {
			i.Warn("size=auto has no effect; the cheapest machine within cpu and ram is used")
		}
	}
	if s.GPU < 0 {
		i.Reject("gpu=%d is not valid: want a number of GPUs", s.GPU)
	}
	if s.GPU <= 0 && s.GPUModel != "" {
		i.Reject("gpu-model=%s needs gpu=<count>", s.GPUModel)
	}
	if s.OS == OSWindows && s.Sticky != nil {
		i.Reject("sticky is available on Linux only")
	}
	if slices.Contains(s.Extras, ExtraTmpfs) {
		if s.OS == OSWindows {
			i.Reject("extras=tmpfs is available on Linux only")
		}
		if s.Sticky != nil {
			i.Reject("extras=tmpfs and sticky cannot be combined: both hold the work and Docker directories")
		}
	}
	i.Problems = append(i.Problems, s.Disk().problems(s.Clouds)...)
	if s.Sticky != nil {
		for _, p := range s.Sticky.problems(s.Clouds) {
			i.Reject("sticky %s", p)
		}
	}
}

var keyAliases = map[string]string{
	"memory": "ram", "mem": "ram", "vcpu": "cpu", "vcpus": "cpu", "cores": "cpu", "instance-type": "family",
	"machine": "family", "ami": "image", "storage": "disk", "zone": "region", "spotmode": "spot",
}

func suggest(v string, valid []string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if a := keyAliases[v]; a != "" && slices.Contains(valid, a) {
		return fmt.Sprintf("; did you mean %q?", a)
	}
	best, dist := "", len(v)/3+2
	for _, k := range valid {
		d := distance(v, k)
		if strings.HasPrefix(v, k) || (len(v) > 1 && strings.HasPrefix(k, v)) {
			d = min(d, 1)
		}
		if d < dist {
			best, dist = k, d
		}
	}
	if best == "" {
		return "; valid: " + strings.Join(valid, ", ")
	}
	return fmt.Sprintf("; did you mean %q?", best)
}

func Suggest(v string, valid []string) string { return suggest(v, valid) }

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
