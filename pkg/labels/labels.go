package labels

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

type Arch string

const (
	ArchX64   Arch = "x64"
	ArchARM64 Arch = "arm64"
)

type SpotMode string

const (
	SpotPreferred SpotMode = "preferred"
	SpotRequired  SpotMode = "required"
	SpotDisabled  SpotMode = "disabled"
)

type Range struct {
	Min int `json:"min"`
	Max int `json:"max,omitempty"`
}

const (
	ExtraCache      = "s3-cache"
	ExtraCacheAlias = "cache"
	ExtraTmpfs      = "tmpfs"
)

type Disk struct {
	SizeGiB       int    `json:"sizeGiB,omitempty"`
	Type          string `json:"type,omitempty"`
	ThroughputMBs int    `json:"throughputMBs,omitempty"`
	IOPS          int    `json:"iops,omitempty"`
}

type Sticky struct {
	Name string `json:"name,omitempty"`
	Disk
}

type JobSpec struct {
	RunID    string `json:"runId"`
	Runner   string `json:"runner,omitempty"`
	AutoSize bool   `json:"autoSize,omitempty"`

	CPU      Range  `json:"cpu"`
	RAMGiB   Range  `json:"ramGiB"`
	Arch     Arch   `json:"arch,omitempty"`
	OS       string `json:"os,omitempty"`
	GPU      int    `json:"gpu,omitempty"`
	GPUModel string `json:"gpuModel,omitempty"`

	DiskGiB           int     `json:"diskGiB,omitempty"`
	DiskType          string  `json:"diskType,omitempty"`
	DiskThroughputMBs int     `json:"diskThroughputMBs,omitempty"`
	DiskIOPS          int     `json:"diskIops,omitempty"`
	Sticky            *Sticky `json:"sticky,omitempty"`

	Families []string `json:"families,omitempty"`
	Image    string   `json:"image,omitempty"`

	Clouds  []string `json:"clouds,omitempty"`
	Regions []string `json:"regions,omitempty"`
	Spot    SpotMode `json:"spot,omitempty"`
	Private bool     `json:"private,omitempty"`
	Extras  []string `json:"extras,omitempty"`
	Pool    string   `json:"pool,omitempty"`
	NoRetry bool     `json:"noRetry,omitempty"`

	Unknown map[string]string `json:"unknown,omitempty"`
}

var ErrNotSpotlane = errors.New("labels: no spotlane label")

func Find(jobLabels []string) (*JobSpec, error) {
	for _, l := range jobLabels {
		if strings.HasPrefix(l, "spotlane=") {
			if err := CheckPool(l); err != nil {
				return nil, err
			}
			return Parse(l)
		}
	}
	return nil, ErrNotSpotlane
}

func Parse(label string) (*JobSpec, error) {
	segs := strings.Split(strings.TrimSpace(label), "/")
	head, runID, ok := strings.Cut(segs[0], "=")
	if !ok || head != "spotlane" {
		return nil, ErrNotSpotlane
	}
	if runID == "" {
		return nil, fmt.Errorf("labels: %q has empty run id", label)
	}

	spec := &JobSpec{RunID: runID, Spot: SpotPreferred}
	for _, seg := range segs[1:] {
		if seg == "" {
			continue
		}
		k, v, ok := strings.Cut(seg, "=")
		if !ok {
			return nil, fmt.Errorf("labels: segment %q is not key=value", seg)
		}
		if err := spec.set(k, v); err != nil {
			return nil, fmt.Errorf("labels: %s: %w", k, err)
		}
	}
	return spec, nil
}

func (s *JobSpec) set(k, v string) error {
	var err error
	switch k {
	case "runner":
		s.Runner = v
	case "size":
		s.AutoSize = v == "auto"
	case "cpu":
		s.CPU, err = parseRange(v)
	case "ram":
		s.RAMGiB, err = parseRange(v)
	case "arch":
		s.Arch, err = ParseArch(v)
	case "os":
		s.OS = v
	case "gpu":
		s.GPU, err = strconv.Atoi(v)
	case "gpu-model":
		s.GPUModel = v
	case "disk", "volume":
		var d Disk
		d, err = ParseDisk(v)
		s.DiskGiB, s.DiskType, s.DiskThroughputMBs, s.DiskIOPS = d.SizeGiB, d.Type, d.ThroughputMBs, d.IOPS
	case "sticky":
		s.Sticky, err = ParseSticky(v)
	case "pool":
		s.Pool = v
	case "retry":
		switch v {
		case "when-interrupted", "true":
			s.NoRetry = false
		case "false":
			s.NoRetry = true
		default:
			err = fmt.Errorf("unknown retry mode %q", v)
		}
	case "family":
		s.Families = splitList(v)
	case "image":
		s.Image = v
	case "cloud":
		s.Clouds = splitList(v)
	case "region":
		s.Regions = splitList(v)
	case "spot":
		s.Spot, err = ParseSpot(v)
	case "private":
		s.Private = v == "true"
	case "extras":
		s.Extras = splitList(v)
	default:
		if s.Unknown == nil {
			s.Unknown = map[string]string{}
		}
		s.Unknown[k] = v
	}
	return err
}

func parseRange(v string) (Range, error) {
	lo, hi, isRange := strings.Cut(v, "+")
	if isRange && hi == "" {
		n, err := strconv.Atoi(lo)
		return Range{Min: n}, err
	}
	if !isRange {
		lo, hi, isRange = strings.Cut(v, "-")
	}
	min, err := strconv.Atoi(lo)
	if err != nil {
		return Range{}, err
	}
	if !isRange {
		return Range{Min: min, Max: min}, nil
	}
	max, err := strconv.Atoi(hi)
	if err != nil {
		return Range{}, err
	}
	if max < min {
		return Range{}, fmt.Errorf("max %d < min %d", max, min)
	}
	return Range{Min: min, Max: max}, nil
}

func ParseArch(v string) (Arch, error) {
	switch strings.ToLower(v) {
	case "x64", "amd64", "x86_64":
		return ArchX64, nil
	case "arm64", "aarch64":
		return ArchARM64, nil
	}
	return "", fmt.Errorf("unknown arch %q", v)
}

func ParseSpot(v string) (SpotMode, error) {
	switch v {
	case "true", "preferred", "price-capacity-optimized", "lowest-price", "capacity-optimized":
		return SpotPreferred, nil
	case "required":
		return SpotRequired, nil
	case "false", "disabled":
		return SpotDisabled, nil
	}
	return "", fmt.Errorf("unknown spot mode %q", v)
}

func splitList(v string) []string {
	parts := strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '+' })
	return parts
}
