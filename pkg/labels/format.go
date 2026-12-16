package labels

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

func (s *JobSpec) Label() string {
	var b strings.Builder
	b.WriteString("spotlane=")
	b.WriteString(s.RunID)
	add := func(k, v string) {
		if v == "" {
			return
		}
		b.WriteByte('/')
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(v)
	}
	add("runner", s.Runner)
	if s.AutoSize {
		add("size", "auto")
	}
	add("cpu", s.CPU.String())
	add("ram", s.RAMGiB.String())
	add("arch", string(s.Arch))
	add("os", s.OS)
	if s.GPU > 0 {
		add("gpu", strconv.Itoa(s.GPU))
	}
	add("gpu-model", s.GPUModel)
	add("disk", s.Disk().String())
	add("sticky", s.Sticky.String())
	add("family", strings.Join(s.Families, ","))
	add("image", s.Image)
	add("cloud", strings.Join(s.Clouds, ","))
	add("region", strings.Join(s.Regions, ","))
	add("spot", string(s.Spot))
	if s.Private {
		add("private", "true")
	}
	add("extras", strings.Join(s.Extras, ","))
	add("pool", s.Pool)
	if s.NoRetry {
		add("retry", "false")
	}
	for _, k := range slices.Sorted(maps.Keys(s.Unknown)) {
		add(k, s.Unknown[k])
	}
	return b.String()
}

func (s *JobSpec) Disk() Disk {
	return Disk{SizeGiB: s.DiskGiB, Type: s.DiskType, ThroughputMBs: s.DiskThroughputMBs, IOPS: s.DiskIOPS}
}

func (r Range) String() string {
	switch {
	case r.Min <= 0 && r.Max <= 0:
		return ""
	case r.Max <= 0:
		return strconv.Itoa(r.Min) + "+"
	case r.Min == r.Max:
		return strconv.Itoa(r.Min)
	}
	return strconv.Itoa(max(r.Min, 0)) + "-" + strconv.Itoa(r.Max)
}
