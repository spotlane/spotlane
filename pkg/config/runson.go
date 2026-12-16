package config

import (
	"fmt"
	"io"
	"sort"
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

type rest map[string]yaml.Node

type runsOnImage struct {
	Platform string `yaml:"platform"`
	Arch     string `yaml:"arch"`
	Owner    string `yaml:"owner"`
	Name     string `yaml:"name"`
	AMI      string `yaml:"ami"`
	Extra    rest   `yaml:",inline"`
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
	Sticky  string     `yaml:"sticky"`
	Retry   string     `yaml:"retry"`
	Extra   rest       `yaml:",inline"`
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
		im.Extra.warn(warnf, "image", name)
		out.Images[name] = Image{Arch: arch, OS: im.Platform, Refs: im.refs(name, warnf)}
	}

	for name, r := range src.Runners {
		cr := Runner{Image: r.Image, Family: r.Family, Private: r.Private, Clouds: []string{"aws"}}
		var err error
		if cr.CPU, err = nodeRange(r.CPU); err != nil {
			warnf("runner %q cpu: %v", name, err)
		}
		if cr.RAM, err = nodeRange(r.RAM); err != nil {
			warnf("runner %q ram: %v", name, err)
		}
		if !r.Spot.IsZero() {
			cr.Spot = runsOnSpot(name, r.Spot.Value, warnf)
		}
		cr.Disk = runsOnDisk(name, r, warnf)
		cr.Extras = runsOnExtras(name, r.Extras, warnf)
		r.translate(name, &cr, warnf)
		if cr.Image != "" {
			if _, ok := out.Images[cr.Image]; !ok && !isBuiltinImage(cr.Image) {
				warnf("runner %q: image %q is a RunsOn built-in without a Spotlane equivalent; set an image before use", name, cr.Image)
				cr.Image = ""
			}
		}
		if cr.CPU.IsZero() && len(cr.Family) == 0 {
			warnf("runner %q has no cpu or family; any size matches, so set cpu and ram", name)
		}
		out.Runners[name] = cr
	}

	for name, p := range src.Pools {
		pool := importPool(out, name, p, warnf)
		if err := out.validatePool(name, pool); err != nil {
			warnf("pool %q dropped: it %v", name, err)
			continue
		}
		out.Pools[name] = pool
	}

	keys := make([]string, 0, len(src.Extra))
	for k := range src.Extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		warnf("top-level key %q not translated", k)
	}
	problems, notes := out.Lint()
	warns = append(append(warns, problems...), notes...)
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
