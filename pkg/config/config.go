package config

import (
	"fmt"
	"io"
	"slices"

	"gopkg.in/yaml.v3"

	"github.com/spotlane/spotlane/pkg/labels"
)

type Config struct {
	Version  int                    `yaml:"version" json:"version"`
	Admins   []string               `yaml:"admins,omitempty" json:"admins,omitempty"`
	Defaults Defaults               `yaml:"defaults,omitempty" json:"defaults"`
	Clouds   map[string]CloudConfig `yaml:"clouds,omitempty" json:"clouds,omitempty"`
	Images   map[string]Image       `yaml:"images,omitempty" json:"images,omitempty"`
	Runners  map[string]Runner      `yaml:"runners,omitempty" json:"runners,omitempty"`
	Pools    map[string]Pool        `yaml:"pools,omitempty" json:"pools,omitempty"`
	Alerts   Alerts                 `yaml:"alerts,omitempty" json:"alerts,omitzero"`
}

type Defaults struct {
	Spot labels.SpotMode `yaml:"spot,omitempty" json:"spot,omitempty"`

	TimeValuePerHour float64 `yaml:"timeValuePerHour,omitempty" json:"timeValuePerHour,omitempty"`
}

type CloudConfig struct {
	Regions []string `yaml:"regions" json:"regions"`

	Discount float64 `yaml:"discount,omitempty" json:"discount,omitempty"`
}

type Image struct {
	Arch labels.Arch `yaml:"arch,omitempty" json:"arch,omitempty"`
	OS   string      `yaml:"os,omitempty" json:"os,omitempty"`

	Refs map[string]string `yaml:"refs,omitempty" json:"refs,omitempty"`
}

type Runner struct {
	CPU      IntRange        `yaml:"cpu,omitempty" json:"cpu,omitempty"`
	RAM      IntRange        `yaml:"ram,omitempty" json:"ram,omitempty"`
	Arch     labels.Arch     `yaml:"arch,omitempty" json:"arch,omitempty"`
	GPU      int             `yaml:"gpu,omitempty" json:"gpu,omitempty"`
	GPUModel string          `yaml:"gpuModel,omitempty" json:"gpuModel,omitempty"`
	Family   []string        `yaml:"family,omitempty" json:"family,omitempty"`
	Image    string          `yaml:"image,omitempty" json:"image,omitempty"`
	Disk     DiskSpec        `yaml:"disk,omitempty" json:"disk,omitzero"`
	Sticky   string          `yaml:"sticky,omitempty" json:"sticky,omitempty"`
	NoRetry  bool            `yaml:"noRetry,omitempty" json:"noRetry,omitempty"`
	Spot     labels.SpotMode `yaml:"spot,omitempty" json:"spot,omitempty"`
	Clouds   []string        `yaml:"clouds,omitempty" json:"clouds,omitempty"`
	Private  bool            `yaml:"private,omitempty" json:"private,omitempty"`
	Extras   []string        `yaml:"extras,omitempty" json:"extras,omitempty"`

	AutoSize bool `yaml:"autoSize,omitempty" json:"autoSize,omitempty"`
}

type Pool struct {
	Runner   string         `yaml:"runner" json:"runner"`
	Timezone string         `yaml:"timezone,omitempty" json:"timezone,omitempty"`
	Schedule []PoolSchedule `yaml:"schedule,omitempty" json:"schedule,omitempty"`

	Predictive bool `yaml:"predictive,omitempty" json:"predictive,omitempty"`
}

type PoolSchedule struct {
	Name    string `yaml:"name" json:"name"`
	Cron    string `yaml:"cron,omitempty" json:"cron,omitempty"`
	Hot     int    `yaml:"hot" json:"hot"`
	Stopped int    `yaml:"stopped" json:"stopped"`
}

type IntRange labels.Range

func (r *IntRange) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		var v int
		if err := n.Decode(&v); err != nil {
			return err
		}
		*r = IntRange{Min: v, Max: v}
	case yaml.SequenceNode:
		var vs []int
		if err := n.Decode(&vs); err != nil {
			return err
		}
		if len(vs) == 0 || len(vs) > 2 {
			return fmt.Errorf("line %d: range must have 1 or 2 values", n.Line)
		}
		*r = IntRange{Min: vs[0], Max: vs[len(vs)-1]}
		if r.Max < r.Min {
			return fmt.Errorf("line %d: range max < min", n.Line)
		}
	default:
		return fmt.Errorf("line %d: expected int or [min, max]", n.Line)
	}
	return nil
}

func (r IntRange) MarshalYAML() (any, error) {
	if r.Min == r.Max {
		return r.Min, nil
	}
	return []int{r.Min, r.Max}, nil
}

func (r IntRange) IsZero() bool { return r.Min == 0 && r.Max == 0 }

func Load(rd io.Reader) (*Config, error) {
	var c Config
	dec := yaml.NewDecoder(rd)
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &c, c.Validate()
}

func (c *Config) Validate() error {
	for name, r := range c.Runners {
		if r.Image != "" {
			if _, ok := c.Images[r.Image]; !ok && !isBuiltinImage(r.Image) {
				return fmt.Errorf("config: runner %q uses unknown image %q", name, r.Image)
			}
		}
		if r.Sticky != "" {
			if _, err := labels.ParseSticky(r.Sticky); err != nil {
				return fmt.Errorf("config: runner %q sticky: %w", name, err)
			}
		}
		for _, cl := range r.Clouds {
			if !slices.Contains([]string{"aws", "gcp", "azure"}, cl) {
				return fmt.Errorf("config: runner %q: unknown cloud %q", name, cl)
			}
		}
	}
	for name, p := range c.Pools {
		if err := c.validatePool(name, p); err != nil {
			return fmt.Errorf("config: pool %q %w", name, err)
		}
	}
	if err := c.Alerts.validate(); err != nil {
		return fmt.Errorf("config: alerts: %w", err)
	}
	return nil
}

var builtinImages = []string{
	"ubuntu24-full-x64", "ubuntu24-full-arm64", "ubuntu24-gpu-x64",
	"ubuntu22-full-x64", "ubuntu22-full-arm64", "windows25-full-x64",

	"ubuntu24-full-amd64", "ubuntu22-full-amd64",
}

func isBuiltinImage(name string) bool { return slices.Contains(builtinImages, name) }

func (c *Config) Resolve(spec *labels.JobSpec) error {
	if err := c.resolvePool(spec); err != nil {
		return err
	}
	if spec.Runner == "" {
		return nil
	}
	r, ok := c.Runners[spec.Runner]
	if !ok {
		return fmt.Errorf("config: unknown runner %q", spec.Runner)
	}
	if spec.CPU == (labels.Range{}) {
		spec.CPU = labels.Range(r.CPU)
	}
	if spec.RAMGiB == (labels.Range{}) {
		spec.RAMGiB = labels.Range(r.RAM)
	}
	if spec.Arch == "" {
		spec.Arch = r.Arch
		if spec.Arch == "" && r.Image != "" {
			spec.Arch = c.Images[r.Image].Arch
		}
	}
	setIfZero(&spec.GPU, r.GPU)
	setIfZero(&spec.GPUModel, r.GPUModel)
	if spec.DiskGiB == 0 {
		spec.DiskGiB, spec.DiskType, spec.DiskThroughputMBs, spec.DiskIOPS = r.Disk.SizeGiB, r.Disk.Type, r.Disk.ThroughputMBs, r.Disk.IOPS
	}
	if spec.Sticky == nil && r.Sticky != "" {
		st, err := labels.ParseSticky(r.Sticky)
		if err != nil {
			return fmt.Errorf("config: runner %q sticky: %w", spec.Runner, err)
		}
		spec.Sticky = st
	}
	spec.NoRetry = spec.NoRetry || r.NoRetry
	setIfZero(&spec.Image, r.Image)
	if len(spec.Families) == 0 {
		spec.Families = r.Family
	}
	if len(spec.Clouds) == 0 {
		spec.Clouds = r.Clouds
	}
	if len(spec.Extras) == 0 {
		spec.Extras = r.Extras
	}
	if r.Spot != "" && spec.Spot == labels.SpotPreferred {
		spec.Spot = r.Spot
	}
	spec.Private = spec.Private || r.Private
	spec.AutoSize = spec.AutoSize || r.AutoSize
	return nil
}

func setIfZero[T comparable](dst *T, v T) {
	var zero T
	if *dst == zero {
		*dst = v
	}
}
