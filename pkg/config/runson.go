package config

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/spotlane/spotlane/pkg/labels"
)

type runsOnFile struct {
	Admins  []string                `yaml:"admins"`
	Images  map[string]runsOnImage  `yaml:"images"`
	Runners map[string]runsOnRunner `yaml:"runners"`
	Pools   map[string]runsOnPool   `yaml:"pools"`
	Extra   map[string]yaml.Node    `yaml:",inline"`
}

type runsOnImage struct {
	Platform string `yaml:"platform"`
	Arch     string `yaml:"arch"`
	Owner    string `yaml:"owner"`
	Name     string `yaml:"name"`
	AMI      string `yaml:"ami"`
}

type runsOnRunner struct {
	Image   string     `yaml:"image"`
	CPU     yaml.Node  `yaml:"cpu"`
	RAM     yaml.Node  `yaml:"ram"`
	Family  stringList `yaml:"family"`
	Spot    yaml.Node  `yaml:"spot"`
	Volume  string     `yaml:"volume"`
	Disk    string     `yaml:"disk"`
	Extras  stringList `yaml:"extras"`
	Private bool       `yaml:"private"`
}

type runsOnPool struct {
	Runner   string         `yaml:"runner"`
	Schedule []PoolSchedule `yaml:"schedule"`
}

type stringList []string

func (s *stringList) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*s = strings.FieldsFunc(n.Value, func(r rune) bool { return r == ',' || r == '+' })
		return nil
	}
	var vs []string
	err := n.Decode(&vs)
	*s = vs
	return err
}

func ImportRunsOn(rd io.Reader) (*Config, []string, error) {
	var src runsOnFile
	if err := yaml.NewDecoder(rd).Decode(&src); err != nil {
		return nil, nil, fmt.Errorf("runs-on.yml: %w", err)
	}
	var warns []string
	warnf := func(f string, a ...any) { warns = append(warns, fmt.Sprintf(f, a...)) }

	out := &Config{
		Version: 1,
		Admins:  src.Admins,
		Clouds:  map[string]CloudConfig{"aws": {}},
		Images:  map[string]Image{},
		Runners: map[string]Runner{},
		Pools:   map[string]Pool{},
	}

	for name, im := range src.Images {
		arch, err := parseArchLoose(im.Arch)
		if err != nil {
			warnf("image %q: %v", name, err)
		}
		if hint := archHint(im.Name); hint != "" && arch != "" && hint != arch {
			warnf("image %q: arch is %q but AMI name %q suggests %q", name, arch, im.Name, hint)
		}
		ref := im.AMI
		if ref == "" {
			ref = im.Owner + "/" + im.Name
		}
		out.Images[name] = Image{Arch: arch, OS: im.Platform, Refs: map[string]string{"aws": ref}}
	}

	for name, r := range src.Runners {
		cr := Runner{Image: r.Image, Family: r.Family, Extras: r.Extras, Private: r.Private, Clouds: []string{"aws"}}
		var err error
		if cr.CPU, err = nodeRange(r.CPU); err != nil {
			warnf("runner %q cpu: %v", name, err)
		}
		if cr.RAM, err = nodeRange(r.RAM); err != nil {
			warnf("runner %q ram: %v", name, err)
		}
		if !r.Spot.IsZero() {
			mode, err := labels.ParseSpot(r.Spot.Value)
			if err != nil {
				warnf("runner %q spot: %v", name, err)
			}
			cr.Spot = mode
		}
		vol := r.Volume
		if vol == "" {
			vol = r.Disk
		}
		if vol != "" {
			size, _, _ := strings.Cut(vol, ":")
			cr.Disk, err = strconv.Atoi(strings.TrimSuffix(strings.ToLower(size), "gb"))
			if err != nil {
				warnf("runner %q volume %q: %v", name, vol, err)
			}
		}
		if cr.Image != "" {
			if _, ok := out.Images[cr.Image]; !ok && !isBuiltinImage(cr.Image) {
				warnf("runner %q: image %q is a RunsOn built-in without a Spotlane equivalent; set an image before use", name, cr.Image)
				cr.Image = ""
			}
		}
		if cr.CPU.IsZero() && len(cr.Family) == 0 {
			warnf("runner %q has no cpu or family; consider autoSize", name)
		}
		out.Runners[name] = cr
	}

	for name, p := range src.Pools {
		out.Pools[name] = Pool{Runner: p.Runner, Schedule: p.Schedule}
	}

	keys := make([]string, 0, len(src.Extra))
	for k := range src.Extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		warnf("top-level key %q not translated", k)
	}
	sort.Strings(warns)
	return out, warns, out.Validate()
}

func nodeRange(n yaml.Node) (IntRange, error) {
	if n.IsZero() {
		return IntRange{}, nil
	}
	var r IntRange
	err := r.UnmarshalYAML(&n)
	return r, err
}

func parseArchLoose(v string) (labels.Arch, error) {
	if v == "" {
		return "", nil
	}
	return labels.ParseArch(v)
}

func archHint(name string) labels.Arch {
	switch {
	case strings.Contains(name, "arm64"), strings.Contains(name, "aarch64"):
		return labels.ArchARM64
	case strings.Contains(name, "amd64"), strings.Contains(name, "x64"), strings.Contains(name, "x86_64"):
		return labels.ArchX64
	}
	return ""
}
